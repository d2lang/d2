// Package sequencediagram implements the opt-in sequence-diagram layout.
// It deliberately keeps participant placement, the source-ordered timeline,
// activation extents, and frame geometry as separate passes.
package sequencediagram

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
	"github.com/d2lang/d2/internal/sequencetiming"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	defaultReflowLimit   = 3
	padding              = 24.
	framePadding         = 10.
	defaultHorizontalGap = 16.
	defaultLaneStep      = 122.
	defaultVerticalGap   = 12.
	defaultRowStep       = 46.
	spanWidth            = 10.
	spanPadding          = 10.
	minSpanHeight        = 32.
)

type item struct {
	frame        *d2graph.Object
	object       *d2graph.Object
	edge         *d2graph.Edge
	afterGap     *d2graph.Scalar
	pos          sourcePosition
	above, below float64
	drop         float64 // Vertical distance from dispatch to receipt, including self-call returns.
	waitRadius   float64 // Half the rule width for a wait on a single lifeline.
	waitOffset   float64 // Center of a docked wait relative to its activation.
	lostMinimum  float64 // Shortest legible run for a message ending in flight.
	loopLeft     bool    // Inward self-call in a width-constrained layout.
	betweenTurns bool
	tightReply   bool
	centerLabel  bool // The endpoint labels share the caption side on a short row.
	turnFrom     *item
	captionBelow bool // Automatic placement below a turn or the final part of a pipeline.
	key          *d2ast.Key
	previous     *item // Prior delivery on the same endpoints, still in flight at dispatch.
	overtaking   bool  // This message belongs to a run with out-of-order arrivals.
	drawing      *flightDrawing
	beforeSlide  *captionDock
	flightPeers  []*item // Other messages on the route within caption range.
	spanMinimums []spanMinimum
	repeats      []*d2graph.Object
	captionGap   float64
	inlineShift  float64 // Page-relative shift around a neighboring arrowhead.
	captionShift float64 // Distance along the wire from the midpoint of a horizontal message.
	fixedGap     bool
	y            float64
}

// A minimum activation height constrains the bottom of its last row relative
// to the first row, whose absolute position is known only during placement.
type spanMinimum struct {
	first  *item
	height float64
}

type sourcePosition []uint64

func (a sourcePosition) less(b sourcePosition) bool {
	return slices.Compare(a, b) < 0
}

type laneConstraint struct {
	from, to int
	distance float64
}

type actorGroup struct {
	node        *d2graph.Object
	first, last int     // Inclusive lane range in declaration order.
	left, right float64 // Distance from the outer lane centers to the group edges.
}

type sharedNote struct {
	page        *d2graph.Object
	left, right int
	width       float64 // Minimum measured width, before stretching to the headers.
}

type rowRange struct {
	start, end int // Half-open interval in the collected timeline.
}

type diagram struct {
	laneStep                                          float64
	relaxGuards, expandedGuards                       bool
	sharedNotes                                       map[*d2graph.Object]*sharedNote
	laneGaps                                          []laneConstraint
	captionHeight, captionTop                         map[*d2graph.Object]float64
	spanShift, nestedShift                            map[*d2graph.Object]float64
	graph                                             *d2graph.Graph
	lifetimes                                         map[*d2graph.Object]lifetime
	headerBottom                                      float64
	actors, lanes, spans, events, groups, checkpoints []*d2graph.Object
	actorGroups                                       []actorGroup
	owner                                             map[*d2graph.Object]*d2graph.Object
	rank                                              map[*d2graph.Object]int
	depth                                             map[*d2graph.Object]int
	spanStart, spanEnd                                map[*d2graph.Object]int
	spanIndex                                         verticalIndex
	timeline                                          []*item
	frameRows                                         map[*d2graph.Object]rowRange
	duringFlight                                      []flightPair
	hasOvertakes                                      bool
	crowdedWrap                                       *item
	labelConflict                                     *d2ast.Key
	reflowLimit                                       int
	emptySpans                                        map[*d2graph.Object]float64
	frameTop, frameBottom                             map[*d2graph.Object]float64
	frameTitleGap                                     map[*d2graph.Object]float64
	hgap, vgap                                        float64
}

// Layout places a single sequence diagram after graph text dimensions have been
// measured. The caller is responsible for extracting nested sequence diagrams.
func Layout(ctx context.Context, g *d2graph.Graph) error {
	return layoutStep(ctx, g, defaultLaneStep, nil)
}

func layoutStep(ctx context.Context, g *d2graph.Graph, step float64, trial *widthTrial) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d := &diagram{
		graph: g, laneStep: step, reflowLimit: defaultReflowLimit,
		owner: make(map[*d2graph.Object]*d2graph.Object),
		rank:  make(map[*d2graph.Object]int), depth: make(map[*d2graph.Object]int),
		emptySpans: make(map[*d2graph.Object]float64),
		frameTop:   make(map[*d2graph.Object]float64), frameBottom: make(map[*d2graph.Object]float64),
	}
	var shared *[]laneConstraint
	if trial != nil {
		shared = &trial.shared
		d.relaxGuards = trial.relaxGuards
		trial.diagram = d
	}
	if shared != nil && len(*shared) > 0 {
		d.laneGaps = slices.Clip(*shared)
		shared = nil // This is a width trial. Only the natural layout records bounds.
	}
	d.hgap = gap(g.Root.HorizontalGap, gap(g.Root.GridGap, defaultHorizontalGap))
	d.vgap = gap(g.Root.VerticalGap, gap(g.Root.GridGap, defaultVerticalGap))
	if err := d.collect(g.Root, nil, 0); err != nil {
		return err
	}
	for i, a := range d.lanes {
		d.rank[a] = i
	}
	if err := d.buildTimeline(ctx, trial); err != nil {
		return err
	}
	// Activation bounds are known only after routing. Clearing one caption
	// can move the midpoint of an overlapping activation. Recheck the
	// result, but bound the work even for contradictory placement hints.
	for pass := 0; ; pass++ {
		previousGaps := len(d.laneGaps)
		clear(d.spanShift)
		left, right := d.placeActors(nil)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.placeTimeline(); err != nil {
			return err
		}
		d.placeSpans()
		// Notes can shift the lanes, but vertical extents are stable
		// until the next routing pass. Include any badges and callouts.
		if len(d.spans) >= 32 {
			d.spanIndex = indexIntervals(len(d.spans), func(i int) (float64, float64) {
				b := objectBounds(d.spans[i])
				return b.minY, b.maxY
			})
		}
		d.placeNotes(left, right)
		d.placeSharedNotes()
		d.placeBoundaries()
		d.routeEndpoints()
		adjusted, err := d.clearFlights(ctx, pass)
		if err != nil {
			return err
		}
		if pass == d.reflowLimit {
			d.clearSlantedCaptions(false)
			break
		}
		// Measure the frame before checking pinned text and neighboring
		// lifelines. Only the final placement emits branch dividers.
		short := d.clearShortCaptions()
		if !adjusted {
			adjusted = d.clearSlantedCaptions(true)
		}
		d.placeMessageGroups(false)
		adjusted = d.clearMiddleTitles() || adjusted || short
		if !d.clearSpanCaptions() && !adjusted && len(d.laneGaps) == previousGaps {
			break
		}
	}
	if trial != nil && d.crowdedWrap != nil {
		return timelineError(d.crowdedWrap.key, "wrapped caption does not fit between timed messages")
	}
	if err := d.checkLostRows(shared); err != nil {
		return err
	}
	d.placeCheckpoints()
	d.placeMessageGroups(true)
	d.finishActors()
	d.placeActorGroups(false)
	d.fitRoot()
	if trial == nil {
		d.warnConstraints(ctx)
	}
	return ctx.Err()
}

func gap(s *d2graph.Scalar, fallback float64) float64 {
	n := signedGap(s, fallback)
	if n < 0 {
		return fallback
	}
	return n
}

func signedGap(s *d2graph.Scalar, fallback float64) float64 {
	if s == nil {
		return fallback
	}
	n, err := strconv.ParseFloat(s.Value, 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return fallback
	}
	return n
}
func setPosition(p **string, v label.Position) {
	if *p == nil {
		s := v.String()
		*p = &s
	}
}

func (d *diagram) collect(parent, actor *d2graph.Object, depth int) error {
	for _, o := range parent.SequenceChildren() {
		if o.Box == nil {
			o.Box = geo.NewBox(geo.NewPoint(0, 0), 100, 60)
		}
		if o.TopLeft == nil {
			o.TopLeft = geo.NewPoint(0, 0)
		}
		if o.IsSequenceDiagram() {
			return fmt.Errorf("actors in sequence diagrams cannot themselves be sequence diagrams: %s", o.AbsID())
		}
		if o.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup || o.IsSequenceDiagramBranch() {
			d.groups = append(d.groups, o)
			setGroupTitle(o, label.InsideTopLeft)
			if err := d.collect(o, actor, depth); err != nil {
				return err
			}
			continue
		}
		switch o.Shape.Value {
		case d2target.ShapeSequenceDiagramCheckpoint:
			d.checkpoints = append(d.checkpoints, o)
		case d2target.ShapeSequenceDiagramActorGroup:
			first := len(d.lanes)
			if len(o.ChildrenArray) == 0 {
				// A group with no actors still occupies its own header column.
				d.lanes = append(d.lanes, o)
			}
			setGroupTitle(o, label.InsideTopCenter)
			if err := d.collect(o, nil, 0); err != nil {
				return err
			}
			// Collect inside out so a parent sees its children's full widths.
			d.actorGroups = append(d.actorGroups, actorGroup{node: o, first: first, last: len(d.lanes) - 1})
		default:
			if actor == nil {
				d.actors = append(d.actors, o)
				d.lanes = append(d.lanes, o)
				d.owner[o] = o
				d.actorAppearance(o)
				if err := d.collect(o, o, 0); err != nil {
					return err
				}
			} else {
				d.owner[o] = actor
				if o.SequenceBoundary {
					d.registerBoundary(o)
					continue
				}
				if o.Shape.Value == "" {
					d.spans = append(d.spans, o)
					d.depth[o] = depth
					if o.Label.Value != "" {
						setPosition(&o.LabelPosition, label.OutsideRightMiddle)
					}
					if o.HasIcon() && o.IconPosition == nil {
						// Keep the icon inside the bar unless the author
						// explicitly chose a width with no usable interior.
						top, bottom := label.InsideTopCenter, label.InsideBottomCenter
						if o.WidthAttr != nil && activationWidth(o) <= 2*label.PADDING {
							top, bottom = label.OutsideTopCenter, label.OutsideBottomCenter
						}
						if o.LabelPosition != nil {
							switch label.FromString(*o.LabelPosition) {
							case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight,
								label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight,
								label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
								top = bottom
							}
						}
						setPosition(&o.IconPosition, top)
					}
					// Keep a labeled inner bar on the visible edge of a
					// wide parent. Otherwise both caption sides can be
					// hidden inside the parent, leaving no free track.
					if depth > 0 {
						shift := d.nestedShift[o.Parent]
						if o.Label.Value != "" && label.FromString(*o.LabelPosition).IsOutside() {
							shift += max(0, (activationWidth(o.Parent)-spanWidth)/2)
						}
						if shift != 0 {
							if d.nestedShift == nil {
								d.nestedShift = make(map[*d2graph.Object]float64)
							}
							d.nestedShift[o] = shift
						}
					}
					if err := d.collect(o, actor, depth+1); err != nil {
						return err
					}
				} else {
					if o.Shape.Value == d2target.ShapeSequenceDiagramActor {
						// A repeat has its own identity and source position, but the actor's
						// appearance. Its children and references still belong to this object.
						order, declaration, afterGap := o.SequenceOrder, o.SequenceDeclarationIndex, o.VerticalGap
						o.Attributes = actor.Attributes
						o.SequenceOrder, o.SequenceDeclarationIndex = order, declaration
						o.VerticalGap = afterGap
						o.Shape.Value = d2target.ShapeSequenceDiagramActor
						o.Box = geo.NewBox(geo.NewPoint(0, 0), actor.Width, actor.Height)
						o.LabelPosition = actor.LabelPosition
						o.IconPosition = actor.IconPosition
						o.SequenceCallout = actor.SequenceCallout
						o.Class = actor.Class
						o.SQLTable = actor.SQLTable
						o.ContentAspectRatio = actor.ContentAspectRatio
					} else {
						d.actorAppearance(o)
					}
					d.events = append(d.events, o)
					if err := d.collect(o, actor, depth); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func (d *diagram) actorAppearance(o *d2graph.Object) {
	if o.HasIcon() {
		// Place the automatic half of a label/icon pair clear of its
		// pinned counterpart. Page notes keep both inside the fold.
		text, icon := label.OutsideTopCenter, label.InsideMiddleCenter
		if o.IsSequenceDiagramNote() && o.HasLabel() && o.IconPosition == nil && o.LabelPosition == nil {
			text, icon = label.InsideBottomCenter, label.InsideTopCenter
		}
		if o.IconPosition != nil {
			p := label.FromString(*o.IconPosition)
			// A side icon may sit next to an explicitly narrow shape.
			// Keep an oversized automatic name above it instead of
			// centering the text through the icon.
			if p.IsOutside() && !o.HasOutsideBottomLabel() && float64(o.LabelDimensions.Width) <= o.Width {
				text = label.InsideMiddleCenter
			} else if onHeaderTop(p) {
				text = label.OutsideBottomCenter
			}
		}
		if o.LabelPosition != nil {
			p := label.FromString(*o.LabelPosition)
			if p.IsBorder() && onHeaderTop(p) {
				icon = label.OutsideBottomCenter
			} else if !p.IsOutside() {
				icon = label.OutsideTopCenter
			}
		}
		setPosition(&o.LabelPosition, text)
		setPosition(&o.IconPosition, icon)
	} else if o.HasOutsideBottomLabel() {
		setPosition(&o.LabelPosition, label.OutsideBottomCenter)
	} else {
		setPosition(&o.LabelPosition, label.InsideMiddleCenter)
	}
	if o.HasLabel() && o.LabelPosition != nil && badgeWidth(o) > 0 {
		// Keep the authored right edge free. On a page the fold
		// pushes right-corner badges inward over centered titles too.
		p := label.FromString(*o.LabelPosition)
		switch o.Shape.Value {
		case "", d2target.ShapeRectangle, d2target.ShapeSquare, d2target.ShapePage:
			o.SequenceAppendixLeft = d2target.SequenceFrameBadgesLeft(p) || p == label.InsideMiddleRight ||
				p == label.OutsideRightMiddle || p == label.BorderRightMiddle ||
				o.Shape.Value == d2target.ShapePage && (p == label.InsideTopCenter || p == label.BorderTopCenter || p == label.OutsideTopCenter)
		}
	}
}

func onHeaderTop(p label.Position) bool {
	switch p {
	case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight,
		label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
		return true
	}
	return false
}

func (d *diagram) buildTimeline(ctx context.Context, trial *widthTrial) error {
	var edges []*d2graph.Edge
	var maxCaption float64
	for _, e := range d.graph.Edges {
		if !d2sequence.IsLifelineEnd(e.Dst) {
			edges = append(edges, e)
			maxCaption = max(maxCaption, replyClearance(e))
		}
	}
	// A checkpoint repeats only participants alive at its position in the
	// timeline. Measure and draw that same set, even after a layout reflow.
	var absent map[*d2graph.Object]bool
	if len(d.checkpoints) > 0 && len(d.lifetimes) > 0 {
		absent = make(map[*d2graph.Object]bool, len(d.lifetimes))
		for actor, life := range d.lifetimes {
			absent[actor] = life.create != nil
		}
	}
	var arrivals []pendingArrival
	events := append(d.events[:len(d.events):len(d.events)], d.checkpoints...)
	timeline := d2graph.SequenceTimeline(edges, events, d.spans, d.groups)
	// A variable-height loop can change whether a later item lands
	// before, at, or after a pending delivery.
	for _, e := range edges {
		if e.VerticalGap == nil || d.owner[e.Src] != d.owner[e.Dst] || !sequencetiming.VariableLoop(e) {
			continue
		}
		var conflict error
		if err := sequencetiming.Check(ctx, timeline, d.rank, selfDrop, func(key *d2ast.Key, msg string) {
			if conflict == nil {
				conflict = timelineError(key, msg)
			}
		}); err != nil {
			return err
		}
		if conflict != nil {
			return conflict
		}
		break
	}
	for i, entry := range timeline {
		if i%64 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if o := entry.Object; o != nil && o.SequenceNoteContinuation {
			if len(d.timeline) == 0 || !d.timeline[len(d.timeline)-1].object.IsSequenceDiagramNote() {
				return fmt.Errorf("missing first page for shared note %s", o.AbsID())
			}
			d.extendNote(d.timeline[len(d.timeline)-1], o)
			continue
		}
		it := &item{key: entry.Key, edge: entry.Edge, object: entry.Object, pos: entry.Order, frame: entry.Frame, afterGap: entry.Gap}
		if n := len(d.timeline); n > 0 {
			arrivals = advanceArrivals(arrivals, d.timeline[n-1], it, maxCaption)
		}
		d.timeline = append(d.timeline, it)
		if o := entry.Object; o != nil {
			if len(arrivals) > 0 && o.IsSequenceDiagramEvent() {
				d.connectEvent(it, arrivals)
			}
			switch {
			case o.IsSequenceDiagramGroup() || o.IsSequenceDiagramBranch():
				// Empty frames have their own timeline slot, with no
				// first or last message to reserve room for the title.
				space := frameInsets(o)
				it.above = space.before
				it.below = max(40, space.top+space.middle+space.bottom) + space.after
			case o.IsSequenceDiagramCheckpoint():
				for _, actor := range d.actors {
					if absent[actor] {
						continue
					}
					it.repeats = append(it.repeats, actor)
					_, above, below := headerBounds(actor)
					it.above = max(it.above, above)
					it.below = max(it.below, below)
				}
			case o.Shape.Value == d2target.ShapeSequenceDiagramActor:
				o.SequenceAppendixLeft = d.owner[o].SequenceAppendixLeft
				_, it.above, it.below = headerBounds(o)
			case o.IsSequenceDiagramSpan():
				it.above, it.below = spanPadding, spanPadding
			default:
				b := objectBounds(o)
				it.above, it.below = o.Center().Y-b.minY, b.maxY-o.Center().Y
			}
			continue
		}
		e := entry.Edge
		h := float64(e.LabelDimensions.Height) / 2
		self := d.owner[e.Src] == d.owner[e.Dst]
		if e.IsSequenceSeparator() {
			if self {
				it.waitRadius = messageLabelRun(e, false, 0, 0) / 2
			}
			if size := messageIconSize(e); size > 0 && e.Attributes.LabelPosition == nil && e.Label.Value != "" {
				if self {
					// The icon paints on the left. Center the pair on the lifeline.
					it.captionShift = (size + d2target.CONNECTION_ICON_LABEL_GAP) / 2
				}
				h = max(h, size/2)
			}
		} else if self {
			it.drop = selfDrop(e)
			// Time always runs downwards. Only the bend can use the free
			// space before the final actor, never a lifetime boundary.
			if trial != nil && len(d.lanes) > 1 && d.rank[d.owner[e.Src]] == len(d.lanes)-1 &&
				!e.Src.SequenceBoundary && !e.Dst.SequenceBoundary && messageLabelPosition(e).IsOutside() {
				trial.hasLoop = true
				it.loopLeft = trial.inward
			}
			// A self-deletion happens on the return leg, whose height
			// depends on measured labels. A job must arrive before the cross.
			if _, end := e.SequenceEndpoints(); end.SequenceLifetimeEvent() == "delete" {
				for _, pending := range arrivals {
					_, receiver := pending.part.edge.SequenceEndpoints()
					if d.owner[receiver] == d.owner[end] && pending.remaining >= it.drop {
						when := "as an incoming message arrives"
						if diff := pending.remaining - it.drop; diff > 0 {
							when = fmt.Sprintf("%g px before an incoming message arrives", diff)
						}
						return timelineError(entry.Key, fmt.Sprintf("%s is deleted %s. Move deletion after receipt or mark the message as lost", end.Parent.AbsID(), when))
					}
				}
			}
		} else if e.SrcArrow != e.DstArrow {
			it.drop = gap(e.HeightAttr, 0)
			d.connectFlights(it, arrivals)
		}
		it.above, it.below = h, it.drop+h
		if position := it.labelPosition(); position.IsOutside() && (e.Label.Value != "" || e.SequenceNumber > 0) {
			extent := max(float64(e.LabelDimensions.Height), messageIconSize(e)) + label.PADDING + e.StrokeWidth()/2
			if bottomMessageLabel(position) {
				it.above, it.below = 0, it.drop+extent
			} else {
				it.above, it.below = extent, it.drop
			}
		}
		if it.frame != nil {
			// Measure the frame's inset from the painted arrowhead. A
			// descending reply can otherwise graze the closing rule.
			src, dst := e.Arrowheads()
			_, sh := src.Dimensions(e.StrokeWidth())
			_, dh := dst.Dimensions(e.StrokeWidth())
			it.below = max(it.below, it.drop+max(sh, dh)/2)
		}
		if standaloneIcon(e) || (hasEndpointLabels(e) && (!self || it.waitRadius > 0)) {
			// Endpoint captions and standalone icons follow the route, including
			// its direction. Measure them before choosing the row's height.
			var c d2target.Connection
			d2exporter.ExportConnectionForLayout(&c, e, nil)
			if self {
				c.Route = it.messageRoute(0, 0, true)
			} else {
				reversed := d.rank[d.owner[e.Src]] > d.rank[d.owner[e.Dst]]
				run := messageLabelRun(e, reversed, 0, 0)
				pos := it.labelPosition()
				if reversed {
					run = -run
					pos = pos.Mirrored()
				}
				c.Route = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(run, 0)}
				c.LabelPosition = pos.String()
			}
			b := attachmentBounds(&c)
			if !self && it.drop > 0 {
				// The wire's slope changes when lanes widen. Both endpoint
				// captions fit within the horizontal extents at either end.
				b.maxY += it.drop
			}
			it.above, it.below = math.Max(it.above, -b.minY), math.Max(it.below, b.maxY)
		}
		if sender, end := e.SequenceEndpoints(); end.SequenceBoundary {
			it.reserveBoundary(end, d.rank[d.owner[sender]] > d.rank[end.Parent])
			if absent != nil {
				absent[end.Parent] = end.SequenceLifetimeEvent() == "delete"
			}
		}
	}
	if d.hasOvertakes {
		if err := d.collectFlightPeers(ctx, arrivals[:0], maxCaption); err != nil {
			return err
		}
	}
	d.indexFrames()
	d.reserveSpanExtents()
	d.reserveRunTop()
	return nil
}

func (d *diagram) reserveRunTop() {
	// A fixed gap links the next row to this one. Reserve the top of
	// the entire run before placing its first item, including a taller
	// event declared second on a shared row.
	for i := len(d.timeline) - 1; i > 0; i-- {
		prev, cur := d.timeline[i-1], d.timeline[i]
		if prev.afterGap != nil && prev.frame == cur.frame {
			prev.above = max(prev.above, cur.above-signedGap(prev.afterGap, 0)-prev.drop)
		}
	}
}

// All declarations occupy one timeline slot. Keep the last explicit gap,
// even when it was specified on the first page.
func (d *diagram) extendNote(it *item, o *d2graph.Object) {
	if o.VerticalGap != nil {
		it.afterGap = o.VerticalGap
	}
	if d.sharedNotes == nil {
		d.sharedNotes = make(map[*d2graph.Object]*sharedNote)
	}
	n := d.sharedNotes[it.object]
	if n == nil {
		lane := d.rank[d.owner[it.object]]
		n = &sharedNote{it.object, lane, lane, it.object.Width}
		d.sharedNotes[it.object] = n
	}
	lane := d.rank[d.owner[o]]
	n.left, n.right = min(n.left, lane), max(n.right, lane)
	d.sharedNotes[o] = n
}

// Account for activation borders and labels before scheduling. Growing a
// nested activation after routing must not move it into a participant header.
func (d *diagram) reserveSpanExtents() {
	if len(d.spans) == 0 {
		return
	}
	first, last := make(map[*d2graph.Object]int, len(d.spans)), make(map[*d2graph.Object]int, len(d.spans))
	d.spanStart, d.spanEnd = first, last
	// Each endpoint contributes to its enclosing activations. Events and
	// empty bars contribute their own row even without a message.
	mark := func(o *d2graph.Object, i int) {
		for actor := d.owner[o]; o != nil && o != actor; o = o.Parent {
			if _, span := d.depth[o]; !span {
				continue
			}
			if _, seen := first[o]; !seen {
				first[o] = i
			}
			last[o] = i
		}
	}
	for i, it := range d.timeline {
		if it.edge != nil {
			mark(it.edge.Src, i)
			mark(it.edge.Dst, i)
		} else {
			mark(it.object, i)
		}
	}
	above, below := make([]float64, len(d.timeline)), make([]float64, len(d.timeline))
	for _, s := range d.spans {
		start, ok := first[s]
		if !ok {
			continue
		}
		end := last[s]
		if e := d.timeline[start].edge; e != nil && badgeWidth(s) > 0 {
			// An activation's first attachment occupies the side facing
			// the other participant or the bend of a self-call.
			peer := d.owner[e.Src]
			if peer == d.owner[s] {
				peer = d.owner[e.Dst]
			}
			s.SequenceAppendixLeft = !d.timeline[start].loopLeft && d.rank[peer] >= d.rank[d.owner[s]]
		}
		top, bottom := 0., 0.
		for p := s; p != nil && p != d.owner[s]; p = p.Parent {
			if _, span := d.depth[p]; !span {
				continue
			}
			t, b := activationInsets(p, true)
			if first[p] == start {
				if badgeWidth(p) > 0 {
					// The badge is centered on the bar's actual top,
					// including space for an inside title or icon.
					inside, _ := activationInsets(p, false)
					t = max(t, inside+d2target.AppendixIconRadius)
				}
				top += t
			}
			if last[p] == end {
				bottom += b
			}
		}
		// Only the receiving activation starts or ends at the lower point.
		// A loop may use both ends of the same activation.
		endOffset := d.spanOffset(d.timeline[end], s)
		if s.HeightAttr != nil {
			it := d.timeline[start]
			// Leave space below a fixed-height span for enclosing borders.
			height := gap(s.HeightAttr, 0) + d.spanOffset(it, s) - spanPadding + bottom
			d.timeline[end].spanMinimums = append(d.timeline[end].spanMinimums, spanMinimum{it, height})
		}
		// A one-point activation grows downward to its minimum height.
		// Keep that extra length inside the closing rule, in addition to
		// any enclosing bars. A loop starting in the span already reserves
		// its full return leg below the initial attachment.
		if it := d.timeline[end]; start == end && it.frame != nil && it.edge != nil {
			e := it.edge
			sender, _ := e.SequenceEndpoints()
			if it.drop == 0 || d.owner[e.Src] != d.owner[e.Dst] || !sender.IsDescendantOf(s) {
				_, inset := s.Spacing()
				bottom += max(0, minSpanHeight-2*spanPadding-inset.Top-inset.Bottom)
			}
		}
		above[start] = math.Max(above[start], top)
		below[end] = math.Max(below[end], endOffset+bottom)
		// Source order still bounds the span's contents. Its bottom,
		// however, follows the last receipt, even if it was sent first.
		if it := d.timeline[end]; it.overtaking {
			_, to := it.edge.SequenceEndpoints()
			if to.IsDescendantOf(s) {
				for _, other := range it.flightPeers {
					other.below = max(other.below, other.drop+bottom)
				}
			}
		}
	}
	for i, it := range d.timeline {
		if it.edge != nil {
			// The message label and the end of its activation both extend
			// from the wire. Count their union, including a self-call's return.
			it.above = math.Max(it.above, above[i])
			it.below = math.Max(it.below, below[i])
		} else {
			// An event has a body, and an enclosing activation extends past it.
			it.above += above[i]
			it.below += below[i]
		}
	}
}

func (d *diagram) spanOffset(it *item, span *d2graph.Object) float64 {
	if it.drop == 0 {
		return 0
	}
	_, receiver := it.edge.SequenceEndpoints()
	if d.owner[receiver] == d.owner[span] {
		return it.drop
	}
	return 0
}

// Keep an automatic title clear of an independently positioned top icon.
func setGroupTitle(g *d2graph.Object, pos label.Position) {
	if g.IconPosition != nil && g.HasLabel() {
		switch label.FromString(*g.IconPosition) {
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight,
			label.InsideMiddleLeft, label.InsideMiddleCenter, label.InsideMiddleRight,
			label.BorderLeftMiddle, label.BorderRightMiddle:
			pos = label.OutsideTopCenter
		case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight, label.BorderLeftTop, label.BorderRightTop:
			pos = label.InsideBottomCenter
		}
	}
	setPosition(&g.LabelPosition, pos)
}

// Measure the title the same way when fitting a frame and when
// positioning its guards. An unpinned icon shares the caption row.
func groupTitleSize(g *d2graph.Object) (w, h float64) {
	w, h = float64(g.LabelDimensions.Width), float64(g.LabelDimensions.Height)
	if g.HasIcon() && g.IconPosition == nil {
		if g.HasLabel() {
			w += d2target.SequenceTitleIconWidth
		} else {
			w = d2target.SequenceTitleIconSize
		}
		h = max(h, d2target.SequenceTitleIconSize)
	}
	if g.IsSequenceDiagramBranch() && badgeWidth(g) > 0 {
		h = max(h, 2*(d2target.AppendixIconRadius-label.PADDING))
	}
	return w, h
}

// A branch shares its row with its icon and any link or tooltip badges.
func guardWidth(g *d2graph.Object) float64 {
	w, _ := groupTitleSize(g)
	return w + badgeWidth(g)
}

// One radius of the badge strip protrudes beyond the corner. The
// remainder occupies the top edge, even when it carries a title tab.
func frameBadgeInset(g *d2graph.Object) float64 {
	if g.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup && g.Shape.Value != d2target.ShapeSequenceDiagramActorGroup {
		return 0
	}
	return max(0, badgeWidth(g)-label.PADDING-d2target.AppendixIconRadius)
}

// Neighboring lanes and enclosing frames both need the exposed half
// of the corner badge in the margin.
func reserveFrameBadge(g *d2graph.Object, margin *geo.Spacing) {
	margin.Top = max(margin.Top, d2target.AppendixIconRadius)
	if g.LabelPosition != nil && d2target.SequenceFrameBadgesLeft(label.FromString(*g.LabelPosition)) {
		margin.Left = max(margin.Left, d2target.AppendixIconRadius)
	} else {
		margin.Right = max(margin.Right, d2target.AppendixIconRadius)
	}
}

// A side title uses space between lanes, not width inside the group.
func groupTitleRun(g *d2graph.Object) (float64, geo.Spacing) {
	title, _ := groupTitleSize(g)
	margin, _ := g.Spacing()
	p := label.FromString(*g.LabelPosition)
	p.ReserveBorderHalf(&margin, title, 0)
	if g.IconPosition != nil {
		label.FromString(*g.IconPosition).ReserveBorderHalf(&margin, d2target.MAX_ICON_SIZE, 0)
	}
	switch p {
	case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom:
		margin.Left = max(margin.Left, title+2*label.PADDING)
		title = 0
	case label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
		margin.Right = max(margin.Right, title+2*label.PADDING)
		title = 0
	}
	if inset := frameBadgeInset(g); inset > 0 {
		reserveFrameBadge(g, &margin)
		// An automatic message-group title can use a tab when the
		// centered version would hit a badge. Measure that minimum on
		// every pass, even after trying the centered version.
		if g.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && g.Attributes.LabelPosition == nil && g.IconPosition == nil {
			p = label.InsideTopLeft
		}
		switch p {
		case label.InsideTopLeft, label.OutsideTopLeft, label.BorderTopLeft, label.InsideTopRight, label.OutsideTopRight, label.BorderTopRight:
			title += inset
		case label.InsideTopCenter, label.OutsideTopCenter, label.BorderTopCenter:
			title += 2 * inset
		}
	}
	return title, margin
}

func (d *diagram) actorGroupDepth(a *d2graph.Object) float64 {
	v := 0.
	for p := a.Parent; p != nil && p != d.graph.Root; p = p.Parent {
		if p.Shape.Value == d2target.ShapeSequenceDiagramActorGroup {
			space := frameInsets(p)
			v += space.top + space.before
		}
	}
	return v
}

func (d *diagram) placeActors(noteOffsets map[*d2graph.Object]float64) (left, right []float64) {
	n := len(d.lanes)
	if n == 0 {
		return nil, nil
	}
	left, right = make([]float64, n), make([]float64, n)
	// Center the shape and its outside label as a unit. A group title
	// consumes space above the row only over its own participants.
	var above, below, groupDepth float64
	for i, a := range d.lanes {
		body, rise, fall := headerBounds(a)
		left[i], right[i] = a.Center().X-body.minX, body.maxX-a.Center().X
		depth := d.actorGroupDepth(a)
		groupDepth = max(groupDepth, depth)
		if d.lifetimes[a].create == nil {
			above = max(above, depth+rise)
			below = max(below, fall)
		}
	}
	for _, o := range d.events {
		if note := d.sharedNotes[o]; note != nil {
			if note.page == o {
				m, _ := o.Spacing()
				left[note.left] = max(left[note.left], d.lanes[note.left].Width/2+m.Left)
				right[note.right] = max(right[note.right], d.lanes[note.right].Width/2+m.Right)
			}
			continue
		}
		i := d.rank[d.owner[o]]
		body := objectBounds(o)
		// A displaced note belongs to its original lane. Reserve space
		// relative to that lane, not the note's new center.
		center := o.Center().X - noteOffsets[o]
		left[i] = max(left[i], center-body.minX)
		right[i] = max(right[i], body.maxX-center)
	}
	for _, s := range d.spans {
		i := d.rank[d.owner[s]]
		offset := d.spanOffsetX(s)
		halfWidth := activationWidth(s) / 2
		w := spanWidth + float64(d.depth[s])*spanWidth/2
		left[i] = max(left[i], w, halfWidth-offset)
		right[i] = max(right[i], w, halfWidth+offset)
		if width := badgeWidth(s); width > 0 {
			if s.SequenceAppendixLeft {
				left[i] = max(left[i], halfWidth-offset+width)
			} else {
				right[i] = max(right[i], halfWidth+offset+width)
			}
		}
		if s.Label.Value != "" {
			// Reserve the side where the caption actually paints. A right-hand
			// caption must not also separate the actor from its left neighbor.
			box := geo.NewBox(geo.NewPoint(offset-halfWidth, 0), 2*halfWidth, 0)
			width := float64(s.LabelDimensions.Width)
			at := label.FromString(*s.LabelPosition).GetPointOnBox(box, label.PADDING, width, float64(s.LabelDimensions.Height))
			left[i] = max(left[i], -at.X)
			right[i] = max(right[i], at.X+width)
		}
	}
	for _, it := range d.timeline {
		if it.edge == nil {
			continue
		}
		e := it.edge
		if d.owner[e.Src] == d.owner[e.Dst] {
			i := d.rank[d.owner[e.Src]]
			if radius := it.waitRadius; radius > 0 {
				x := 0.
				if it.waitOffset != 0 && len(d.spanShift) != 0 {
					x = d.spanOffsetX(e.Src) + it.waitOffset
				}
				left[i], right[i] = max(left[i], radius-x), max(right[i], radius+x)
				continue
			}
			offset := 0.
			for _, o := range []*d2graph.Object{e.Src, e.Dst} {
				if _, ok := d.depth[o]; ok {
					x := d.spanOffsetX(o)
					if it.loopLeft {
						x = -x
					}
					offset = max(offset, x+activationWidth(o)/2)
				}
			}
			if it.loopLeft {
				left[i] = max(left[i], offset+selfExtent(e))
			} else {
				right[i] = max(right[i], offset+selfExtent(e))
			}
		}
	}
	// A title spans the whole group. Only the two outside edges need
	// padding, and internal messages may already provide the required run.
	incoming := make([][]laneConstraint, n)
	// Repeated sends between the same actors impose one lower bound.
	// Combine consecutive bounds without indexing all pairs of actors.
	constrain := func(c laneConstraint) {
		edges := incoming[c.to]
		if n := len(edges); n > 0 && edges[n-1].from == c.from {
			edges[n-1].distance = max(edges[n-1].distance, c.distance)
			return
		}
		incoming[c.to] = append(edges, c)
	}
	for i := range d.actorGroups {
		g := &d.actorGroups[i]
		lo, hi := g.first, g.last
		if len(g.node.ChildrenArray) == 0 {
			continue // The empty group already has its own header column.
		}
		title, margin := groupTitleRun(g.node)
		missing := title - left[lo] - right[hi]
		if missing > 0 {
			if lo == hi {
				// There is no internal gap to widen. Center the title over
				// the contents, which may extend farther on one side.
				left[lo] += missing / 2
				right[hi] += missing / 2
			} else {
				constrain(laneConstraint{lo, hi, missing})
			}
		}
		left[lo] += framePadding
		right[hi] += framePadding
		g.left, g.right = left[lo], right[hi]
		left[lo] += margin.Left
		right[hi] += margin.Right
	}
	for _, c := range d.laneGaps {
		constrain(c)
	}
	for _, it := range d.timeline {
		if note := d.sharedNotes[it.object]; note != nil {
			lo, hi := note.left, note.right
			want := note.width - (d.lanes[lo].Width+d.lanes[hi].Width)/2
			constrain(laneConstraint{lo, hi, want})
		}
		if it.edge == nil {
			continue
		}
		e := it.edge
		lo, hi := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if lo > hi {
			lo, hi = hi, lo
		}
		if lo == hi {
			continue
		}
		// Messages attach to activation boundaries. A wire to a far bar
		// can cross a nearer sibling, but the caption must clear both.
		want, minimumRun := 0., 0.
		var inset [2]float64
		wideParent := false
		for i, endpoint := range []*d2graph.Object{e.Src, e.Dst} {
			if endpoint.SequenceBoundary {
				fromLeft := d.rank[d.owner[endpoint]] == hi
				want += endpoint.Width/2 + boundaryMargin(endpoint, fromLeft)
				inset[i], minimumRun = creationClearance(endpoint, fromLeft, it.drop)
				continue
			}
			actor := d.owner[endpoint]
			dir := 1.
			if d.rank[actor] == hi {
				dir = -1
			}
			offset := 0.
			depth, span := d.depth[endpoint]
			if span {
				offset = activationWidth(endpoint)/2 + dir*d.spanOffsetX(endpoint)
				want += offset
			}
			// A nested bar can expose much less wire than its endpoint
			// suggests. Protect titles pinned inside a wider parent.
			if depth > 0 && e.LabelDimensions.Width > 0 {
				for p := endpoint.Parent; p != nil && p != actor; p = p.Parent {
					if p.Label.Value == "" || p.Attributes.LabelPosition == nil {
						continue
					}
					edge := activationWidth(p)/2 + dir*d.spanOffsetX(p)
					inset[i] = max(inset[i], edge-offset+2*label.PADDING-padding)
				}
				wideParent = wideParent || inset[i] > 0
			}
			if len(d.spanShift) == 0 {
				continue
			}
			for _, other := range d.spansIn(it.y-it.above, it.y+it.below) {
				if _, shifted := d.spanShift[other]; !shifted || d.owner[other] != actor || other.TopLeft.Y >= it.y+it.below || other.TopLeft.Y+other.Height <= it.y-it.above {
					continue
				}
				edge := other.Width/2 + dir*d.spanOffsetX(other)
				inset[i] = max(inset[i], edge-offset+2*label.PADDING-padding)
			}
		}
		it.captionShift = 0
		if wideParent && e.Attributes.LabelPosition == nil && !e.IsSequenceSeparator() && it.drop == 0 && !hasEndpointLabels(e) && !e.HasIcon() {
			// Center a free caption on the remaining run. Fixed positions
			// need their normal fractions of the entire wire instead.
			it.captionShift = (inset[0] - inset[1]) / 2
			want += inset[0] + inset[1]
			inset = [2]float64{}
		}
		run := messageLabelRun(e, d.rank[d.owner[e.Src]] == hi, inset[0], inset[1])
		if e.IsLostSequenceMessage() {
			// Keep the caption on the visible leg, with clear space beyond
			// the cross. A large requested width must not push lanes apart.
			it.lostMinimum = run
			run += lostMessageGap(e)
		}
		want += max(minimumRun, run)
		constrain(laneConstraint{lo, hi, want})
	}
	automatic := d.graph.Root.HorizontalGap == nil && d.graph.Root.GridGap == nil
	step := 0.
	if automatic {
		step = d.laneStep
	}
	centers := laneCenters(left, right, incoming, d.hgap, step, automatic)
	titleHeight := 0.
	if d.graph.Root.HasLabel() {
		titleHeight = float64(d.graph.Root.LabelDimensions.Height) + padding
	}
	d.headerBottom = titleHeight + max(above+below, groupDepth)
	for i, a := range d.lanes {
		placeHeader(a, centers[i], d.headerBottom-below)
		a.ZIndex = 3
	}
	return left, right
}

func messageIconSize(e *d2graph.Edge) float64 {
	if !e.HasIcon() {
		return 0
	}
	var c d2target.Connection
	e.ExportIcon(&c)
	if !c.HasStaticIcon() {
		return 0
	}
	return float64(c.IconSize())
}

// Off-center anchors are a quarter of the way in from the chosen side.
func messageLabelFraction(e *d2graph.Edge) float64 {
	if near := e.Attributes.LabelPosition; near != nil {
		switch d2ast.LabelPositionsMapping[near.Value] {
		case label.InsideMiddleLeft, label.OutsideTopLeft, label.OutsideBottomLeft:
			return label.LEFT_LABEL_POSITION
		case label.InsideMiddleRight, label.OutsideTopRight, label.OutsideBottomRight:
			return label.RIGHT_LABEL_POSITION
		}
	}
	return label.CENTER_LABEL_POSITION
}

// Reserve enough run for the near half of the label to clear its participant.
func messageLabelRun(e *d2graph.Edge, reversed bool, left, right float64) float64 {
	margin := padding
	if e.IsLostSequenceMessage() {
		// Some of the ordinary endpoint padding belongs beyond the cross.
		margin = lostMessageGap(e)
	}
	mainWidth := float64(e.LabelDimensions.Width)
	fraction := messageLabelFraction(e)
	var endpointRun float64
	src, dst := left, right
	if e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" {
		src = max(src, float64(e.SrcArrowhead.LabelDimensions.Width))
	}
	if e.DstArrowhead != nil && e.DstArrowhead.Label.Value != "" {
		dst = max(dst, float64(e.DstArrowhead.LabelDimensions.Width))
	}
	if src > left || dst > right {
		if e.Attributes.LabelPosition != nil || e.SequenceEndpointSide != "" || e.IsSequenceSeparator() || gap(e.HeightAttr, 0) > 0 {
			left, right = src, dst
		} else {
			// Default captions sit above the wire and endpoint labels
			// below it. On a loop each endpoint gets its own leg.
			endpointRun = src + dst + 2*margin
			if e.Src.SequenceDiagramActor() == e.Dst.SequenceDiagramActor() {
				endpointRun = max(src, dst) + 2*margin
			}
		}
	}
	if reversed {
		left, right = right, left
	}
	if e.Label.Value == "" && e.SequenceNumber == 0 {
		// Standalone icons occupy the wire even when numbering is off.
		return max(endpointRun, left+right+2*margin+messageIconSize(e))
	}
	// A fixed icon stays on the page-left side even for a reply.
	if size := messageIconSize(e); size > 0 {
		run := size + d2target.CONNECTION_ICON_LABEL_GAP
		loop := !e.IsSequenceSeparator() && e.Src.SequenceDiagramActor() == e.Dst.SequenceDiagramActor()
		if e.Attributes.LabelPosition == nil || loop && messageLabelPosition(e).IsOutside() {
			// Automatic captions and outside loop captions center the
			// whole run. An explicit text anchor needs room on its left.
			mainWidth += run
		} else {
			left += run
		}
	}
	return max(endpointRun, (left+mainWidth/2+margin)/fraction, (right+mainWidth/2+margin)/(1-fraction))
}

func selfDrop(e *d2graph.Edge) float64 {
	// The timeline already reserves outside captions above or below the loop.
	drop := float64(d2graph.MinSequenceSelfDrop)
	if !messageLabelPosition(e).IsOutside() {
		drop = max(drop, max(float64(e.LabelDimensions.Height), messageIconSize(e))+12)
	}
	if !hasEndpointLabels(e) {
		return drop
	}
	// Both endpoint captions sit inside the loop. Keep the same clearance
	// from each leg even if only one endpoint has a caption.
	var c d2target.Connection
	d2exporter.ExportConnectionForLayout(&c, e, nil)
	need := 2 * c.ArrowheadLabelGap()
	for _, t := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
		if t != nil {
			need += float64(t.LabelHeight) + t.LabelStrokeWidth/2
		}
	}
	if c.SrcLabel != nil && c.DstLabel != nil {
		need += label.PADDING
	}
	return max(drop, need)
}

func selfTravel(e *d2graph.Edge) float64 {
	if hasEndpointLabels(e) || e.Attributes.LabelPosition == nil || messageLabelPosition(e).IsOutside() {
		return max(60, messageLabelRun(e, false, 0, 0))
	}
	// On the vertical leg the caption is centered at the bend, with its
	// icon on the left. Quarter points fall on either horizontal leg.
	need := float64(e.LabelDimensions.Width)/2 + padding
	if size := messageIconSize(e); size > 0 {
		need += size + d2target.CONNECTION_ICON_LABEL_GAP
	}
	if messageLabelPosition(e) != label.InsideMiddleCenter {
		need *= 2
	}
	return max(60, need)
}

// Outside captions already fit on the horizontal leg. An inline caption
// or an icon on the bend can extend into the next lane or activation.
func selfExtent(e *d2graph.Edge) float64 {
	run := selfTravel(e)
	if standaloneIcon(e) {
		return run + messageIconSize(e) + label.PADDING + e.StrokeWidth()/2
	}
	if !messageLabelPosition(e).IsOutside() {
		return run + float64(e.LabelDimensions.Width)/2 + spanWidth
	}
	return run
}

// The compiler requires a frame's items to be consecutive. Index them
// once after shared pages have been folded into their first row. Empty
// frames have a row in the parent but no contents of their own.
func (d *diagram) indexFrames() {
	if len(d.groups) == 0 {
		return
	}
	d.frameRows = make(map[*d2graph.Object]rowRange, len(d.groups))
	for i, it := range d.timeline {
		for g := it.frame; g != nil && g != d.graph.Root; g = g.Parent {
			rows, ok := d.frameRows[g]
			if !ok {
				rows.start = i
			}
			rows.end = i + 1
			d.frameRows[g] = rows
		}
	}
}

// Top and bottom lie inside the frame. Before and after separate outside
// titles from adjacent rows. A title on the border consumes both.
type frameSpace struct {
	before, top, middle, bottom, after float64
	left, right                        float64
}

func (s *frameSpace) reserve(pos label.Position, w, h float64, ownRow bool) {
	// An edge frame can put a caption beside all its contents. An actor
	// group can have messages crossing either side, so it needs a row.
	if !ownRow {
		switch pos {
		case label.OutsideLeftMiddle, label.OutsideRightMiddle:
			return
		case label.InsideMiddleLeft, label.InsideMiddleRight, label.BorderLeftMiddle, label.BorderRightMiddle:
			if pos.IsBorder() {
				w /= 2
			}
			if pos == label.InsideMiddleLeft || pos == label.BorderLeftMiddle {
				s.left = max(s.left, w)
			} else {
				s.right = max(s.right, w)
			}
			return
		}
	}
	h += label.PADDING * 2
	switch pos {
	case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight,
		label.BorderLeftTop, label.BorderRightTop, label.OutsideLeftTop, label.OutsideRightTop:
		s.top = max(s.top, h)
	case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight,
		label.BorderLeftBottom, label.BorderRightBottom, label.OutsideLeftBottom, label.OutsideRightBottom:
		s.bottom = max(s.bottom, h)
	case label.InsideMiddleLeft, label.InsideMiddleCenter, label.InsideMiddleRight,
		label.BorderLeftMiddle, label.BorderRightMiddle, label.OutsideLeftMiddle, label.OutsideRightMiddle:
		s.middle = max(s.middle, h)
	case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
		s.after = max(s.after, h)
	case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
		s.before = max(s.before, h)
	case label.BorderBottomLeft, label.BorderBottomCenter, label.BorderBottomRight:
		s.bottom, s.after = max(s.bottom, h/2), max(s.after, h/2)
	case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight:
		s.top, s.before = max(s.top, h/2), max(s.before, h/2)
	}
}

func frameInsets(g *d2graph.Object) frameSpace {
	var s frameSpace
	// Automatic titles can switch from a tab to a border title on a later
	// pass. Always measure their original row to keep the timeline stable.
	pos := label.InsideTopCenter
	if (g.Attributes.LabelPosition != nil || g.IconPosition != nil) && g.HasLabel() {
		pos = label.FromString(*g.LabelPosition)
	}
	w, h := groupTitleSize(g)
	// Branch dividers span the full frame, so a middle title needs
	// a clear row even when pinned to the left or right edge.
	ownRow := g.Shape.Value == d2target.ShapeSequenceDiagramActorGroup || g.Sequence != nil && g.Sequence.Branched
	if g.HasIcon() && g.IconPosition != nil {
		// The frame is sized after routing, so use the same bound
		// as Object.Spacing for an independently pinned icon.
		s.reserve(label.FromString(*g.IconPosition), d2target.MAX_ICON_SIZE, d2target.MAX_ICON_SIZE, ownRow)
	}
	if h > 0 {
		s.reserve(pos, w, h, ownRow)
	}
	if frameBadgeInset(g) > 0 {
		s.before = max(s.before, d2target.AppendixIconRadius)
		s.top = max(s.top, d2target.AppendixIconRadius)
	}
	s.top += framePadding
	s.bottom += framePadding
	return s
}

func (d *diagram) placeTimeline() error {
	// A frame boundary ends a shared row and leaves room for its border.
	boundary := make([]bool, len(d.timeline)+1)
	opening, closing := make([][]*d2graph.Object, len(d.timeline)), make([][]*d2graph.Object, len(d.timeline))
	for _, g := range d.groups {
		if rows, ok := d.frameRows[g]; ok {
			start, end := rows.start, rows.end-1
			boundary[start], boundary[end+1] = true, true
			// Collection visits every parent before its descendants.
			opening[start] = append(opening[start], g)
			closing[end] = append(closing[end], g)
		}
	}
	for i, it := range d.timeline {
		if it.object != nil && isFrame(it.object) {
			boundary[i], boundary[i+1] = true, true
		}
	}
	// The first item in a shared row must clear the previous row even if a
	// later member is taller. Messages join the next item at their arrival.
	for i := len(d.timeline) - 2; i >= 0; i-- {
		it := d.timeline[i]
		if !boundary[i+1] && it.afterGap != nil && gap(it.afterGap, -1) == 0 {
			it.above = math.Max(it.above, d.timeline[i+1].above-it.drop)
		}
	}
	headerBottom := d.headerBottom
	for _, a := range d.lanes {
		if d.lifetimes[a].create != nil {
			continue
		}
		b := objectBounds(a)
		headerBottom = math.Max(headerBottom, b.maxY)
	}
	end, bottom, latest := headerBottom, headerBottom, headerBottom
	nextGap := d.vgap
	explicit := false
	var frameGap *d2graph.Scalar
	for i, it := range d.timeline {
		y := end + nextGap
		if frameGap != nil {
			y = bottom + gap(frameGap, d.vgap) + it.above
		} else if !explicit {
			// An explicit gap follows the preceding arrow's own tip. With
			// automatic spacing, wait until every outstanding message arrives.
			y = math.Max(latest+nextGap, bottom+d.vgap+it.above)
			if i > 0 && d.graph.Root.VerticalGap == nil && d.graph.Root.GridGap == nil {
				y = math.Max(y, latest+defaultRowStep)
			}
		} else if boundary[i] {
			// Rows may share time within a frame. Items outside it must
			// clear its closing border, including when its last gap is zero.
			y = math.Max(y, bottom+it.above+framePadding)
		}
		it.fixedGap = explicit || frameGap != nil
		y += it.captionGap
		for _, g := range opening[i] {
			space := frameInsets(g)
			y += space.before
			d.frameTop[g] = y - it.above
			// A frame's title and every guard occupy their own rows. All
			// branches can then use the same inset, independent of title width.
			y += space.top + d.frameTitleGap[g]
		}
		it.y = y
		if it.edge != nil {
			e := it.edge
			src, dst := d.owner[e.Src], d.owner[e.Dst]
			e.Route = it.messageRoute(src.Center().X, dst.Center().X, src == dst)
			end = y + it.drop
			e.IsCurve = false
			e.ZIndex = 5
		} else {
			o := it.object
			if isFrame(o) {
				d.frameTop[o] = y
				d.frameBottom[o] = y + it.below - frameInsets(o).after
			} else if _, isSpan := d.depth[o]; isSpan {
				d.emptySpans[o] = y
			} else if o.Shape.Value == d2target.ShapeSequenceDiagramActor {
				placeHeader(o, d.owner[o].Center().X, y)
				o.ZIndex = 6
			} else if !o.IsSequenceDiagramCheckpoint() {
				o.TopLeft = geo.NewPoint(d.owner[o].Center().X-o.Width/2, y-o.Height/2)
				o.ZIndex = 6
			}
			end = y
			if isFrame(o) {
				end += it.below
			}
		}
		latest = max(latest, end)
		bottom = math.Max(bottom, y+it.below)
		for _, span := range it.spanMinimums {
			bottom = math.Max(bottom, span.first.y+span.height)
		}
		frameGap = nil
		if it.object != nil && it.object.IsSequenceDiagramGroup() {
			frameGap = it.object.VerticalGap
		}
		for j := len(closing[i]) - 1; j >= 0; j-- {
			g := closing[i][j]
			space := frameInsets(g)
			bottom += space.bottom
			d.frameBottom[g] = bottom
			bottom += space.after
			if g.VerticalGap != nil {
				frameGap = g.VerticalGap
			}
		}
		explicit = it.afterGap != nil
		nextGap = signedGap(it.afterGap, d.vgap)
	}
	// An empty group still has a finite, visible frame at its textual position.
	for _, g := range d.groups {
		if _, placed := d.frameTop[g]; placed {
			continue
		}
		if _, ok := d.frameRows[g]; ok {
			continue
		}
		y := headerBottom + d.vgap
		p := g.SequenceOrder
		for _, it := range d.timeline {
			if it.pos.less(p) {
				y = math.Max(y, it.y+it.below+framePadding)
			}
		}
		d.frameTop[g] = y
		d.frameBottom[g] = y + math.Max(40, float64(g.LabelDimensions.Height)+framePadding*2)
	}
	return nil
}

// A left arrow is stored in written order, so its first point is the receiver.
func (it *item) reversed() bool {
	return it.edge.SrcArrow && !it.edge.DstArrow
}

func (it *item) loopBend(sx, dx float64) float64 {
	if it.loopLeft {
		return min(sx, dx) - selfTravel(it.edge)
	}
	return max(sx, dx) + selfTravel(it.edge)
}

func (it *item) messageRoute(sx, dx float64, self bool) []*geo.Point {
	sy, dy := it.y, it.y+it.drop
	if it.reversed() {
		sy, dy = dy, sy
	}
	if self {
		if radius := it.waitRadius; radius > 0 {
			// A local wait occupies its actor's row without a return leg.
			return []*geo.Point{geo.NewPoint(sx-radius, sy), geo.NewPoint(sx+radius, sy)}
		}
		x := it.loopBend(sx, dx)
		return []*geo.Point{geo.NewPoint(sx, sy), geo.NewPoint(x, sy), geo.NewPoint(x, dy), geo.NewPoint(dx, dy)}
	}
	return []*geo.Point{geo.NewPoint(sx, sy), geo.NewPoint(dx, dy)}
}

// Place children before their enclosing spans or groups, preserving the
// declaration order of siblings for track allocation and frame layout.
func insideOut(objects []*d2graph.Object) []*d2graph.Object {
	ordered := slices.Clone(objects)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Level() > ordered[j].Level() })
	return ordered
}

type spanWait struct {
	*item
	x float64 // Center of a nested activation relative to this track.
}

type spanExtent struct {
	left, right         float64
	fromLeft, fromRight float64 // Arrowhead widths on shared arrival rows.
	peer                *d2graph.Object
	waits               []spanWait
}

func (d *diagram) placeSpans() {
	spans := insideOut(d.spans)
	extents := make(map[*d2graph.Object]*spanExtent, len(spans))
	for _, s := range spans {
		bar := &spanExtent{}
		extents[s] = bar
		minY, maxY := math.Inf(1), math.Inf(-1)
		// Other activations can interleave here. Inspect only rows within
		// this bar's lifetime, retaining the endpoint ancestry check.
		for _, it := range d.timeline[d.spanStart[s] : d.spanEnd[s]+1] {
			if it.edge == nil {
				continue
			}
			e := it.edge
			ends := [2]*d2graph.Object{e.Src, e.Dst}
			for i, end := range ends {
				if !end.IsDescendantOf(s) {
					continue
				}
				peer := d.owner[ends[1-i]]
				if bar.peer == nil && peer != d.owner[s] {
					bar.peer = peer
				}
				// Endpoint labels stay docked to their own bar. Reserve the
				// inward side before placing another bar next to it.
				head := [2]*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead}[i]
				if e.Src == s && e.Dst == s && it.waitRadius > 0 {
					if i == 0 {
						it.waitOffset = 0
						bar.waits = append(bar.waits, spanWait{item: it})
					}
				} else if e.Src == s && e.Dst == s {
					if it.loopLeft {
						bar.left = max(bar.left, selfExtent(e))
					} else {
						bar.right = max(bar.right, selfExtent(e))
					}
				} else if end == s && head != nil && head.Label.Value != "" {
					width := float64(head.LabelDimensions.Width) + label.PADDING
					if it.loopLeft || d.rank[peer] < d.rank[d.owner[s]] {
						bar.left = max(bar.left, width)
					} else {
						bar.right = max(bar.right, width)
					}
				}
				y := e.Route[0].Y
				if i == 1 {
					y = e.Route[len(e.Route)-1].Y
				}
				minY = min(minY, y)
				maxY = max(maxY, y)
			}
		}
		for _, child := range s.ChildrenArray {
			if child.Box != nil && !isFrame(child) {
				b := objectBounds(child)
				minY = math.Min(minY, b.minY)
				maxY = math.Max(maxY, b.maxY)
			}
		}
		if y, ok := d.emptySpans[s]; ok {
			minY = math.Min(minY, y)
			maxY = math.Max(maxY, y)
		}
		if math.IsInf(minY, 1) {
			minY = d.owner[s].TopLeft.Y + d.owner[s].Height + d.vgap
			maxY = minY
		}
		top, bottom := activationInsets(s, false)
		minY -= top + d.captionTop[s]
		maxY += bottom
		h := max(minSpanHeight, maxY-minY, d.captionHeight[s])
		w := activationWidth(s)
		if s.HeightAttr != nil {
			h = math.Max(h, gap(s.HeightAttr, h))
		}
		if width := badgeWidth(s); width > 0 {
			if s.SequenceAppendixLeft {
				bar.left = max(bar.left, width)
			} else {
				bar.right = max(bar.right, width)
			}
		}
		bar.left += w / 2
		bar.right += w / 2
		s.Box = geo.NewBox(geo.NewPoint(d.owner[s].Center().X+d.spanOffsetX(s)-w/2, minY), w, h)
		s.ZIndex = d2target.SequenceActivationZIndex
	}
	d.splitSpans(spans, extents)
}

func (d *diagram) spanOffsetX(s *d2graph.Object) float64 {
	return float64(d.depth[s])*spanWidth/2 + d.nestedShift[s] + d.spanShift[s]
}

// On one row, arrivals from opposite sides can meet at different bars of
// the same actor. Favor the side facing the sender at the first pair of
// siblings where their paths diverge. A delayed receipt can appear before
// an earlier one in the timeline, so match by time as well as by parent.
func (d *diagram) sharedArrivals(extents map[*d2graph.Object]*spanExtent) {
	if len(extents) < 2 || len(d.lanes) < 3 {
		return
	}
	type arrivalKey struct {
		parent *d2graph.Object
		y      float64
	}
	type arrival struct {
		bar   *spanExtent
		width float64
		left  bool
	}
	last := make(map[arrivalKey]arrival)
	for _, it := range d.timeline {
		e := it.edge
		if e == nil || d.owner[e.Src] == d.owner[e.Dst] {
			continue
		}
		ends := [2]*d2graph.Object{e.Src, e.Dst}
		src, dst := e.Arrowheads()
		for i, end := range ends {
			head := [2]d2target.Arrowhead{src, dst}[i]
			if head == d2target.NoArrowhead || extents[end] == nil {
				continue
			}
			// Only interior actors can receive messages from both sides.
			lane := d.rank[d.owner[end]]
			if lane == 0 || lane == len(d.lanes)-1 {
				continue
			}
			width, _ := head.Dimensions(e.StrokeWidth())
			y := e.Route[i].Y
			left := d.rank[d.owner[ends[1-i]]] < lane
			for s := end; extents[s] != nil; s = s.Parent {
				a := arrival{extents[s], width, left}
				key := arrivalKey{s.Parent, y}
				b := last[key]
				last[key] = a
				if b.bar == nil || a.bar == b.bar || a.left == b.left {
					continue
				}
				if !a.left {
					a, b = b, a
				}
				a.bar.fromLeft = max(a.bar.fromLeft, a.width)
				b.bar.fromRight = max(b.bar.fromRight, b.width)
			}
		}
	}
}

// Separate siblings only while their actual painted intervals overlap.
// Work from the inside out so a nested stack moves as one unit.
func (d *diagram) splitSpans(spans []*d2graph.Object, extents map[*d2graph.Object]*spanExtent) {
	d.sharedArrivals(extents)
	var indexes map[*d2graph.Object]verticalIndex
	for _, s := range spans {
		bar := extents[s]
		var occupiedLeft, occupiedRight float64
		concurrent := false
		children := s.Parent.ChildrenArray
		if len(children) >= 32 {
			index := indexes[s.Parent]
			if index == nil {
				if indexes == nil {
					indexes = make(map[*d2graph.Object]verticalIndex)
				}
				index = indexIntervals(len(children), func(i int) (float64, float64) {
					o := children[i]
					if extents[o] == nil {
						return math.Inf(1), math.Inf(-1)
					}
					return o.TopLeft.Y, o.TopLeft.Y + o.Height
				})
				indexes[s.Parent] = index
			}
			first, end := index.window(s.TopLeft.Y, s.TopLeft.Y+s.Height)
			children = children[first:end]
		}
		for _, other := range children {
			sibling := extents[other]
			if sibling == nil || other == s || other.TopLeft.Y+other.Height <= s.TopLeft.Y || s.TopLeft.Y+s.Height <= other.TopLeft.Y {
				continue
			}
			concurrent = true
			for _, wait := range bar.waits {
				if wait.y+wait.below >= other.TopLeft.Y && wait.y-wait.above <= other.TopLeft.Y+other.Height {
					wait.waitOffset = wait.edge.Src.Width/2 + wait.waitRadius
				}
			}
			if dx, ok := d.spanShift[other]; ok {
				occupiedLeft = max(occupiedLeft, sibling.left-dx)
				occupiedRight = max(occupiedRight, sibling.right+dx)
			}
		}
		if s.Attributes.LabelPosition != nil {
			m, _ := s.Spacing()
			bar.left += m.Left
			bar.right += m.Right
		}
		if concurrent {
			if d.spanShift == nil {
				d.spanShift = make(map[*d2graph.Object]float64)
			}
			caption := 0.
			if s.Label.Value != "" && s.Attributes.LabelPosition == nil {
				caption = float64(s.LabelDimensions.Width) + label.PADDING
			}
			left, right := occupiedLeft+bar.right, occupiedRight+bar.left
			// Use the nearest track (then the first caller) unless a shared
			// arrival needs one side. If rows disagree, leave room on the
			// inside of each bar for the opposing arrowheads.
			useLeft := left < right || left == right && d.rank[bar.peer] < d.rank[d.owner[s]]
			if (bar.fromLeft > 0) != (bar.fromRight > 0) {
				useLeft = bar.fromLeft > 0
			}
			if useLeft {
				d.spanShift[s] = -left - spanWidth/2 - bar.fromRight
				bar.left += caption
			} else {
				d.spanShift[s] = right + spanWidth/2 + bar.fromLeft
				bar.right += caption
			}
			// Dock on the free side of this track, before inheriting the
			// parent's shift. Subsequent tracks must clear the entire rule.
			for _, wait := range bar.waits {
				if wait.waitOffset == 0 {
					continue
				}
				reach := wait.waitOffset + wait.waitRadius
				if useLeft {
					wait.waitOffset = -wait.waitOffset
					bar.left = max(bar.left, reach-wait.x)
				} else {
					bar.right = max(bar.right, reach+wait.x)
				}
			}
		}
		if parent := extents[s.Parent]; parent != nil {
			x := d.spanShift[s] + spanWidth/2 + d.nestedShift[s] - d.nestedShift[s.Parent]
			parent.left = max(parent.left, bar.left-x)
			parent.right = max(parent.right, bar.right+x)
			// A nested wait without a sibling of its own may still need
			// to clear a concurrent sibling of its enclosing activation.
			for _, wait := range bar.waits {
				if wait.waitOffset == 0 {
					wait.x += x
					parent.waits = append(parent.waits, wait)
				}
			}
		}
	}
	// The source list visits each parent before its children.
	for _, s := range d.spans {
		if dx := d.spanShift[s.Parent]; dx != 0 {
			d.spanShift[s] += dx
		}
		s.TopLeft.X += d.spanShift[s]
	}
}

func (d *diagram) spansIn(top, bottom float64) []*d2graph.Object {
	if d.spanIndex == nil {
		return d.spans
	}
	first, end := d.spanIndex.window(top, bottom)
	return d.spans[first:end]
}

// Notes stay on their lifeline unless their body would cover an activation.
func (d *diagram) placeNotes(roomLeft, roomRight []float64) {
	if len(d.events) == 0 && len(d.spanShift) == 0 {
		return
	}
	// Add the unused part of each gap to the adjacent lanes' measured
	// extents. Keep group padding and any outside titles off limits.
	for i := 1; i < len(d.lanes); i++ {
		spare := d.lanes[i].Center().X - d.lanes[i-1].Center().X - d.hgap - roomRight[i-1] - roomLeft[i]
		roomLeft[i] += spare
		roomRight[i-1] += spare
	}
	for _, g := range d.actorGroups {
		if len(g.node.ChildrenArray) != 0 {
			m, _ := g.node.Spacing()
			roomLeft[g.first] -= framePadding + m.Left
			roomRight[g.last] -= framePadding + m.Right
		}
	}
	offsets := make(map[*d2graph.Object]float64)
	for index, row := range d.timeline {
		note := row.object
		if note == nil || !note.IsSequenceDiagramNote() || d.sharedNotes[note] != nil {
			continue
		}
		body := objectBounds(note)
		actor := d.owner[note]
		left, right := math.Inf(1), math.Inf(-1)
		var leftmost, rightmost *d2graph.Object
		overlap := false
		for _, span := range d.spansIn(body.minY, body.maxY) {
			if d.owner[span] != actor {
				continue
			}
			bar := objectBounds(span)
			if bar.minY >= body.maxY || body.minY >= bar.maxY {
				continue
			}
			if bar.minX < body.maxX && body.minX < bar.maxX {
				overlap = true
			}
			if bar.minX < left {
				left, leftmost = bar.minX, span
			}
			if bar.maxX > right {
				right, rightmost = bar.maxX, span
			}
		}
		// A short explicit interval can put two pages on the same
		// side or send a wire through the note. Keep the time and
		// dock the page in the free space beside its lifeline.
		var avoidLeft, avoidRight bool
		for _, j := range []int{index - 1, index + 1} {
			if j < 0 || j >= len(d.timeline) || !d.timeline[max(index, j)].fixedGap {
				continue
			}
			other := d.timeline[j]
			if other.frame != row.frame || other.y-other.above >= body.maxY || other.y+other.below <= body.minY {
				continue
			}
			if e := other.edge; e != nil {
				src, dst := d.owner[e.Src], d.owner[e.Dst]
				if src != actor && dst != actor || src == dst {
					continue
				}
				avoidLeft = avoidLeft || d.rank[src] < d.rank[actor] || d.rank[dst] < d.rank[actor]
				avoidRight = avoidRight || d.rank[src] > d.rank[actor] || d.rank[dst] > d.rank[actor]
				if other.y >= body.minY && other.y <= body.maxY {
					overlap = true
					left, right = min(left, actor.Center().X), max(right, actor.Center().X)
				}
			} else if j < index && d.owner[other.object] == actor && other.object.IsSequenceDiagramNote() {
				b := objectBounds(other.object)
				if b.minY < body.maxY && body.minY < b.maxY {
					overlap = true
					left, right = min(left, b.minX), max(right, b.maxX)
				}
			}
		}
		if !overlap {
			continue
		}
		left -= framePadding
		right += framePadding
		i := d.rank[actor]
		// Prefer the right side on ties. A note inside a concurrent
		// activation belongs on the side nearest that particular bar.
		width := body.maxX - body.minX
		x := actor.Center().X
		useLeft := left-width >= x-roomLeft[i] && right+width > x+roomRight[i]
		if _, span := d.depth[note.Parent]; span && leftmost != rightmost {
			useLeft = note.Parent.Center().X < (leftmost.Center().X+rightmost.Center().X)/2
		}
		if avoidLeft != avoidRight {
			useLeft = avoidRight
		}
		dx := right - body.minX
		if useLeft {
			dx = left - body.maxX
		}
		offsets[note] = dx
		note.TopLeft.X += dx
	}
	if len(offsets) == 0 && len(d.spanShift) == 0 {
		return
	}
	// Displaced notes and sibling bars can need extra lane space. Move geometry
	// with each participant, retaining the scheduled rows and span heights.
	delta := make(map[*d2graph.Object]float64, len(d.actors))
	for _, actor := range d.actors {
		delta[actor] = actor.TopLeft.X
	}
	d.placeActors(offsets)
	for _, actor := range d.actors {
		delta[actor] = actor.TopLeft.X - delta[actor]
	}
	for obj, actor := range d.owner {
		if obj != actor {
			obj.TopLeft.X += delta[actor]
		}
	}
	for _, it := range d.timeline {
		if e := it.edge; e != nil {
			e.Route[0].X += delta[d.owner[e.Src]]
			e.Route[len(e.Route)-1].X += delta[d.owner[e.Dst]]
		}
	}
}

// Align the page with the outer headers after displaced notes and activation
// bars have settled. Each continuation interrupts its own participant's line.
func (d *diagram) placeSharedNotes() {
	for o, n := range d.sharedNotes {
		if o == n.page {
			left, right := d.lanes[n.left], d.lanes[n.right]
			o.TopLeft.X = left.TopLeft.X
			o.Width = right.TopLeft.X + right.Width - o.TopLeft.X
		} else {
			a := d.owner[o]
			o.Box = geo.NewBox(geo.NewPoint(a.TopLeft.X, n.page.TopLeft.Y), a.Width, n.page.Height)
		}
	}
}

// Reserve the same space at the ends of an activation when scheduling
// rows and when drawing the bar. Outside labels only need timeline space.
func activationInsets(s *d2graph.Object, outside bool) (top, bottom float64) {
	top, bottom = spanPadding, spanPadding
	reserve := func(pos label.Position, height float64) {
		if !outside && pos.IsOutside() {
			return
		}
		switch pos {
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight, label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
			top += height + 2*label.PADDING
		case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight, label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
			bottom += height + 2*label.PADDING
		}
	}
	var pos label.Position
	if s.Label.Value != "" && s.LabelPosition != nil {
		pos = label.FromString(*s.LabelPosition)
		reserve(pos, float64(s.LabelDimensions.Height))
	}
	if s.HasIcon() && s.IconPosition != nil {
		// The width bounds the icon size even before the height is known.
		w := activationWidth(s)
		reserve(label.FromString(*s.IconPosition), float64(d2target.GetIconSize(&geo.Box{Width: w, Height: w}, *s.IconPosition)))
		if top > spanPadding && (pos == label.InsideMiddleCenter || pos == label.InsideMiddleLeft || pos == label.InsideMiddleRight) {
			// Even a single attachment needs room for the centered name.
			bottom = max(bottom, top+float64(s.LabelDimensions.Height)-2*spanPadding)
		}
	}
	return top, bottom
}

func activationWidth(s *d2graph.Object) float64 {
	w := spanWidth
	if s.HasIcon() && s.IconPosition != nil && !label.FromString(*s.IconPosition).IsOutside() {
		w = d2target.SequenceTitleIconSize + 2*label.PADDING
	}
	if s.Label.Value != "" && s.LabelPosition != nil && !label.FromString(*s.LabelPosition).IsOutside() {
		w = math.Max(w, float64(s.LabelDimensions.Width)+label.PADDING*2)
	}
	if s.WidthAttr != nil {
		w = gap(s.WidthAttr, w)
	}
	return w
}

func (d *diagram) routeEndpoints() {
	for _, it := range d.timeline {
		if it.edge == nil {
			continue
		}
		e := it.edge
		e.SequenceReplyInset = 0
		// A slide belongs to the previous lane geometry. Start each
		// reflow with the dock and offset that cleared the actual turn.
		if saved := it.beforeSlide; saved != nil {
			e.SequenceLabelOffsetY, e.SequenceEndpointSide = saved.offset, saved.side
			it.beforeSlide = nil
		}
		if it.waitRadius > 0 {
			if it.waitOffset != 0 {
				x := e.Src.Center().X + it.waitOffset
				e.Route[0].X, e.Route[1].X = x-it.waitRadius, x+it.waitRadius
			}
			d.positionMessageLabel(it)
			continue
		}
		for i, o := range []*d2graph.Object{e.Src, e.Dst} {
			if o.SequenceBoundary {
				if i == 0 {
					d.attachBoundary(o, e.Route[0], e.Route[1])
				} else {
					n := len(e.Route)
					d.attachBoundary(o, e.Route[n-1], e.Route[n-2])
				}
				continue
			}
			if _, span := d.depth[o]; !span {
				continue
			}
			other := e.Dst
			point := e.Route[0]
			if i == 1 {
				other = e.Src
				point = e.Route[len(e.Route)-1]
			}
			right := !it.loopLeft && d.rank[d.owner[other]] >= d.rank[d.owner[o]]
			point.X = o.TopLeft.X
			if right {
				point.X += o.Width
			}
		}
		if d.owner[e.Src] == d.owner[e.Dst] {
			x := it.loopBend(e.Route[0].X, e.Route[len(e.Route)-1].X)
			e.Route[1].X = x
			e.Route[2].X = x
		} else if it.lostMinimum > 0 {
			from, to := e.Route[0], e.Route[1]
			if it.reversed() {
				from, to = to, from
			}
			to.X = from.X + math.Copysign(d.lostMessageWidth(it, from, to), to.X-from.X)
		}
		d.positionMessageLabel(it)
	}
}

func (it *item) labelPosition() label.Position {
	if it.betweenTurns && it.edge.Attributes.LabelPosition == nil {
		return label.InsideMiddleCenter
	}
	if it.captionBelow {
		return label.OutsideBottomCenter
	}
	return messageLabelPosition(it.edge)
}

func messageLabelPosition(e *d2graph.Edge) label.Position {
	if near := e.Attributes.LabelPosition; near != nil {
		return d2ast.LabelPositionsMapping[near.Value]
	}
	if e.IsSequenceSeparator() {
		return label.InsideMiddleCenter
	}
	return label.OutsideTopCenter
}

func (d *diagram) exportMessage(dst *d2target.Connection, e *d2graph.Edge) {
	d2exporter.ExportConnectionForLayout(dst, e, d.graph.Theme)
}

// D2 target positions follow the route direction. Sequence positions follow
// the page: a return message's "top" must still be above its arrow.
func (d *diagram) positionMessageLabel(it *item) {
	it.drawing = nil
	e := it.edge
	position := it.labelPosition()
	if it.overtaking && it.turnFrom == nil && !it.betweenTurns {
		e.SequenceLabelOffsetY = 0
	}
	if len(e.Route) == 2 && e.Attributes.LabelPosition == nil && it.waitRadius == 0 && it.captionShift == 0 {
		e.LabelPercentage = nil
		position = d.automaticMessagePosition(it, position)
	}
	if it.captionShift != 0 {
		fraction := label.CENTER_LABEL_POSITION + it.captionShift/math.Abs(e.Route[1].X-e.Route[0].X)
		e.LabelPercentage = &fraction
		position = label.UnlockedTop
		if it.captionBelow {
			position = label.UnlockedBottom
		} else if it.waitRadius > 0 {
			position = label.UnlockedMiddle
		}
	}
	if len(e.Route) == 4 && position.IsOutside() {
		// The midpoint of a self-message is on its vertical leg. Anchor an
		// outside caption along its top or bottom horizontal leg instead.
		fraction := label.CENTER_LABEL_POSITION
		switch position {
		case label.OutsideTopLeft, label.OutsideBottomLeft:
			fraction = label.LEFT_LABEL_POSITION
		case label.OutsideTopRight, label.OutsideBottomRight:
			fraction = label.RIGHT_LABEL_POSITION
		}
		length := geo.Route(e.Route).Length()
		if it.loopLeft {
			fraction = 1 - fraction // near positions are page-relative.
		}
		distance := fraction * math.Abs(e.Route[1].X-e.Route[0].X)
		upward := e.Route[0].Y > e.Route[3].Y
		if bottomMessageLabel(position) != upward {
			distance = length - fraction*math.Abs(e.Route[2].X-e.Route[3].X)
		}
		percentage := distance / length
		e.LabelPercentage = &percentage
		// The outside of both horizontal legs depends on the loop direction.
		position = label.UnlockedTop
		if upward != it.loopLeft {
			position = label.UnlockedBottom
		}
	} else if len(e.Route) == 2 && e.Route[0].X > e.Route[1].X {
		position = position.Mirrored()
	}
	resolved := position.String()
	e.LabelPosition = &resolved
}

func bottomMessageLabel(position label.Position) bool {
	return position == label.OutsideBottomLeft || position == label.OutsideBottomCenter || position == label.OutsideBottomRight
}

type bounds struct{ minX, minY, maxX, maxY float64 }

func emptyBounds() bounds { return bounds{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)} }
func (b *bounds) point(x, y float64) {
	b.minX = math.Min(b.minX, x)
	b.minY = math.Min(b.minY, y)
	b.maxX = math.Max(b.maxX, x)
	b.maxY = math.Max(b.maxY, y)
}
func (b *bounds) include(other bounds) {
	b.point(other.minX, other.minY)
	b.point(other.maxX, other.maxY)
}
func (b bounds) box() *geo.Box {
	return geo.NewBox(geo.NewPoint(b.minX, b.minY), b.maxX-b.minX, b.maxY-b.minY)
}

func (b bounds) halfHeight() float64 { return (b.maxY - b.minY) / 2 }

// Use the same visible center for opening headers, participant repeats,
// checkpoints and mirrors. Only the shape's center is anchored to the lane.
func placeHeader(o *d2graph.Object, laneX, rowY float64) {
	b := bodyBounds(o)
	o.TopLeft = geo.NewPoint(laneX-o.Width/2, rowY-b.halfHeight()+(o.TopLeft.Y-b.minY))
}

// A border icon covers half its size on each side of the outline.
// Use the same measured extent when routing creation arrows.
func objectMargin(o *d2graph.Object) geo.Spacing {
	margin, _ := o.SpacingOpt(2*label.PADDING, 2*label.PADDING, false)
	if o.HasIcon() && o.IconPosition != nil {
		if p := label.FromString(*o.IconPosition); p.IsBorder() {
			size := float64(d2target.GetIconSize(o.Box, *o.IconPosition))
			p.ReserveBorderHalf(&margin, size, size)
		}
	}
	if frameBadgeInset(o) > 0 {
		reserveFrameBadge(o, &margin)
	}
	return margin
}

// Links and tooltip badges protrude from the upper corner. Reserve
// them in the layout without moving the center of a participant's name
// or breaking its lifeline before it reaches the header.
func (b bounds) withCornerBadges(o *d2graph.Object) bounds {
	if badgeWidth(o) == 0 || o.SequenceDiagramActor() == nil || o.IsSequenceDiagramSpan() || o.SequenceNoteContinuation {
		return b
	}
	const r = d2target.AppendixIconRadius
	b.minY = min(b.minY, o.TopLeft.Y-r)
	if o.SequenceAppendixLeft {
		b.minX = min(b.minX, o.TopLeft.X-r)
	} else {
		b.maxX = max(b.maxX, o.TopLeft.X+o.Width+r)
	}
	return b
}

func headerBounds(o *d2graph.Object) (box bounds, above, below float64) {
	body := bodyBounds(o)
	box = body.withCornerBadges(o).withCallout(o)
	center := body.minY + body.halfHeight()
	return box, center - box.minY, box.maxY - center
}

func objectBounds(o *d2graph.Object) bounds {
	return bodyBounds(o).withCornerBadges(o).withCallout(o)
}

// A positioned tooltip is permanently visible. Reserve its rectangle
// separately so its offset does not shift the center of the header row.
func (b bounds) withCallout(o *d2graph.Object) bounds {
	if tip := o.SequenceCallout; tip != nil && o.TooltipPosition != nil {
		x, y := d2target.CalculateTooltipPosition(o.TopLeft.X, o.TopLeft.Y, o.Width, o.Height, tip.Width, tip.Height, o.TooltipPosition.Value)
		b.include(bounds{x, y, x + float64(tip.Width), y + float64(tip.Height)})
	}
	return b
}

func bodyBounds(o *d2graph.Object) bounds {
	b := bounds{o.TopLeft.X, o.TopLeft.Y, o.TopLeft.X + o.Width, o.TopLeft.Y + o.Height}
	if o.IsSequenceDiagramCheckpoint() || o.SequenceNoteContinuation {
		return b // These objects have no separately painted label or icon.
	}
	margin := objectMargin(o)
	b.minX -= margin.Left
	b.minY -= margin.Top
	b.maxX += margin.Right
	b.maxY += margin.Bottom
	if w := badgeWidth(o); w > 0 && o.IsSequenceDiagramSpan() {
		b.include(spanAppendixBounds(o, w, o.SequenceAppendixLeft))
	}
	if o.HasLabel() && o.LabelPosition != nil {
		pos := label.FromString(*o.LabelPosition)
		if o.Attributes.LabelPosition != nil && !pos.IsBorder() && !pos.IsOutside() && o.Shape.Value != "" && o.SequenceDiagramActor() != nil {
			// An inside corner is measured from the usable interior of
			// the shape. A repeat paints the original actor's geometry.
			base := o
			if o.Shape.Value == d2target.ShapeSequenceDiagramActor {
				base = o.SequenceDiagramActor()
			}
			pt := base.GetLabelTopLeft()
			x, y := pt.X+o.TopLeft.X-base.TopLeft.X, pt.Y+o.TopLeft.Y-base.TopLeft.Y
			b.include(bounds{x, y, x + float64(o.LabelDimensions.Width), y + float64(o.LabelDimensions.Height)})
		} else {
			b.include(captionBounds(o, pos))
		}
	}
	return b
}
func hasEndpointLabels(e *d2graph.Edge) bool {
	return e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" || e.DstArrowhead != nil && e.DstArrowhead.Label.Value != ""
}

func standaloneIcon(e *d2graph.Edge) bool {
	return e.Label.Value == "" && e.SequenceNumber == 0 && messageIconSize(e) > 0
}

func attachmentBounds(c *d2target.Connection) bounds {
	b := emptyBounds()
	if !c.HasLabel() && c.HasStaticIcon() {
		p := c.GetIconPosition()
		size := float64(c.IconSize())
		b.point(p.X, p.Y)
		b.point(p.X+size, p.Y+size)
	}
	for i, t := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
		if t == nil {
			continue
		}
		p := c.GetArrowheadLabelPosition(i == 1)
		b.point(p.X, p.Y)
		b.point(p.X+float64(t.LabelWidth), p.Y+float64(t.LabelHeight))
	}
	return b
}

func edgeBounds(e *d2graph.Edge) bounds {
	b := emptyBounds()
	for _, p := range e.Route {
		b.point(p.X, p.Y)
	}
	if (e.Label.Value != "" || e.SequenceNumber > 0) && e.LabelPosition != nil {
		c := d2target.Connection{
			SequenceRole:         "message",
			Route:                e.Route,
			StrokeWidth:          e.StrokeWidth(),
			LabelPosition:        *e.LabelPosition,
			LabelPercentage:      .5,
			SequenceLabelOffsetY: e.SequenceLabelOffsetY,
		}
		c.LabelWidth, c.LabelHeight = e.LabelDimensions.Width, e.LabelDimensions.Height
		if e.LabelPercentage != nil {
			c.LabelPercentage = *e.LabelPercentage
		}
		if size := messageIconSize(e); size > 0 {
			c.Label, c.SequenceNumber = e.Label.Value, e.SequenceNumber
			e.ExportIcon(&c)
			icon := c.GetIconPosition()
			b.point(icon.X, icon.Y)
			b.point(icon.X+size, icon.Y+size)
		}
		p := c.GetLabelTopLeft()
		b.point(p.X, p.Y)
		b.point(p.X+float64(e.LabelDimensions.Width), p.Y+float64(e.LabelDimensions.Height))
	}
	if hasEndpointLabels(e) || standaloneIcon(e) {
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, nil)
		b.include(attachmentBounds(&c))
	}
	return b
}

func (d *diagram) placeMessageGroups(dividers bool) {
	for _, g := range insideOut(d.groups) {
		if g.IsSequenceDiagramBranch() {
			continue // placeBranches positions guard captions in their shared frame.
		}
		b := emptyBounds()
		first, last := len(d.lanes), -1
		touch := func(o *d2graph.Object) {
			if actor := d.owner[o]; actor != nil {
				lane := d.rank[actor]
				first, last = min(first, lane), max(last, lane)
			}
		}
		rows := d.frameRows[g]
		for _, it := range d.timeline[rows.start:rows.end] {
			if it.edge != nil {
				touch(it.edge.Src)
				touch(it.edge.Dst)
				b.include(edgeBounds(it.edge))
			} else if it.object.IsSequenceDiagramCheckpoint() {
				// Copies are materialized only after the reflow passes.
				for _, actor := range it.repeats {
					touch(actor)
				}
				if dividers {
					b.include(objectBounds(it.object))
				}
			} else if !it.object.IsSequenceDiagramBranch() {
				touch(it.object)
				if n := d.sharedNotes[it.object]; n != nil {
					first, last = min(first, n.left), max(last, n.right)
				}
				b.include(objectBounds(it.object))
			}
		}
		// An empty branch only reserves time. A real nested frame contributes
		// its padded extent even when its messages live under a branch.
		for _, child := range g.ChildrenArray {
			if child.IsSequenceDiagramGroup() {
				b.include(objectBounds(child))
			} else if child.IsSequenceDiagramBranch() {
				for _, nested := range child.ChildrenArray {
					if nested.IsSequenceDiagramGroup() {
						b.include(objectBounds(nested))
					}
				}
			}
		}
		if last < 0 && math.IsInf(b.minX, 1) {
			first, last = 0, len(d.lanes)-1
		}
		for i := first; i <= last; i++ {
			actor := d.lanes[i]
			b.minX = math.Min(b.minX, actor.TopLeft.X)
			b.maxX = math.Max(b.maxX, actor.TopLeft.X+actor.Width)
		}
		if math.IsInf(b.minX, 1) {
			b.minX, b.maxX = 0, 0
		}
		b.minY = d.frameTop[g]
		b.maxY = math.Max(b.maxY+framePadding, d.frameBottom[g])
		for _, span := range d.spans {
			rank := d.rank[d.owner[span]]
			bar := objectBounds(span)
			if first <= rank && rank <= last && b.minY < bar.maxY && bar.minY < b.maxY {
				b.minX = math.Min(b.minX, bar.minX)
				b.maxX = math.Max(b.maxX, bar.maxX)
			}
		}
		space := frameInsets(g)
		b.minX -= framePadding + space.left
		b.maxX += framePadding + space.right
		width, margin := groupTitleRun(g)
		if g.Sequence != nil && g.Sequence.Branched {
			for _, branch := range g.ChildrenArray {
				width = max(width, guardWidth(branch))
			}
		}
		d.fitFrameWidth(&b, first, last, width+2*framePadding, margin, !dividers)
		g.Box = b.box()
		g.ZIndex = 2
		if g.Sequence != nil && g.Sequence.Branched {
			d.placeBranches(g, first, last, dividers)
		}
		d.positionFrameTitle(g)
	}
}

// Keep a long title or guard centered over its participants when possible.
// The frame may use empty space on either side, but must contain all of its
// contents and leave the next unrelated lifeline outside.
func (d *diagram) fitFrameWidth(b *bounds, first, last int, width float64, margin geo.Spacing, measure bool) {
	left, right := math.Inf(-1), math.Inf(1)
	if first <= last {
		if first > 0 {
			left = d.lanes[first-1].Center().X + framePadding + margin.Left
		}
		if last+1 < len(d.lanes) {
			right = d.lanes[last+1].Center().X - framePadding - margin.Right
		}
	}
	if extra := width - (b.maxX - b.minX); extra > 0 {
		x := b.minX - extra/2
		if right-left >= width {
			x = max(left, min(x, right-width))
		}
		b.minX = max(b.maxX-width, min(b.minX, x))
		b.maxX = b.minX + width
	}
	// If the frame cannot fit between both neighbors, reserve only the
	// missing space on the relevant side in the next lane solve.
	if measure && b.minX < left {
		distance := d.lanes[first].Center().X - b.minX + framePadding + margin.Left
		d.laneGaps = append(d.laneGaps, laneConstraint{first - 1, first, distance})
	}
	if measure && b.maxX > right {
		distance := b.maxX - d.lanes[last].Center().X + framePadding + margin.Right
		d.laneGaps = append(d.laneGaps, laneConstraint{last, last + 1, distance})
	}
}

// Center a plain title on the top rule. Keep the existing title row so the
// first message, branch guards and enclosing frames stay put. A title tab
// can cover an activation, but an unfilled title needs a clear run of rule.
func (d *diagram) positionFrameTitle(g *d2graph.Object) {
	if !g.HasLabel() || g.Attributes.LabelPosition != nil || g.IconPosition != nil || g.LabelFill != nil || g.Language != "" ||
		(g.Style.Fill != nil && g.Style.Fill.Value != "transparent") || g.Is3D() || g.IsMultiple() {
		return
	}
	double := d.graph.Theme != nil && d.graph.Theme.SpecialRules.OuterContainerDoubleBorder && g.Level() == 1 && len(g.ChildrenArray) > 0
	if g.Style.DoubleBorder != nil {
		double = g.Style.DoubleBorder.Value == "true"
	}
	if double {
		return
	}
	// Caption clearance can change the available width on successive passes.
	position := label.InsideTopLeft.String()
	g.LabelPosition = &position
	w, _ := groupTitleSize(g)
	h := float64(g.LabelDimensions.Height)
	radius := gap(g.Style.BorderRadius, d2target.SequenceFrameRadius)
	const pad = d2target.SequenceTitlePadding
	if w+2*(max(radius, frameBadgeInset(g))+pad+label.PADDING) > g.Width {
		return
	}
	x, y := g.Center().X, g.TopLeft.Y
	title := bounds{x - w/2 - pad, y, x + w/2 + pad, y + h}
	for _, span := range d.spans {
		r := span.StrokeWidth() / 2
		x, y := span.TopLeft.X, span.TopLeft.Y
		if title.overlaps(bounds{x - r, y - r, x + span.Width + r, y + span.Height + r}) {
			return
		}
		if span.Label.Value != "" && span.Attributes.LabelPosition != nil && title.overlaps(captionBounds(span, label.FromString(*span.LabelPosition))) {
			return
		}
	}
	position = label.BorderTopCenter.String()
	inset := math.Floor(h / 2)
	g.TopLeft.Y += inset
	g.Height -= inset
}

// Child frame extents have already contributed to the enclosing frame. Keep
// just the guard captions and draw separators across that frame's full width.
func (d *diagram) placeBranches(frame *d2graph.Object, first, last int, dividers bool) {
	branches := append([]*d2graph.Object(nil), frame.ChildrenArray...)
	sort.SliceStable(branches, func(i, j int) bool {
		return d.frameTop[branches[i]] < d.frameTop[branches[j]]
	})
	if len(branches) == 0 {
		return
	}
	var widest float64
	for _, branch := range branches {
		widest = math.Max(widest, guardWidth(branch))
	}
	left := d.guardLeft(frame, widest, first, last, !dividers)
	for i, branch := range branches {
		x, y := frame.TopLeft.X, d.frameTop[branch]
		if i > 0 && dividers {
			d.graph.Edges = append(d.graph.Edges, &d2graph.Edge{
				Src: frame, Dst: branch, ZIndex: 3,
				Route: []*geo.Point{geo.NewPoint(x, y), geo.NewPoint(x+frame.Width, y)},
				Attributes: d2graph.Attributes{Style: d2graph.Style{
					Stroke: frame.Style.Stroke, StrokeWidth: &d2graph.Scalar{Value: "1"}, StrokeDash: &d2graph.Scalar{Value: "4"},
				}},
			})
		}
		w, h := groupTitleSize(branch)
		branch.Box = geo.NewBox(geo.NewPoint(left-label.PADDING, y), w+2*label.PADDING, h+2*label.PADDING)
		branch.ZIndex = 3
	}
}

// Prefer the first gap between lifelines. Longer guards may span a dashed
// lifeline, but keep any solid activation behind a guard visible if possible.
func (d *diagram) guardLeft(frame *d2graph.Object, width float64, first, last int, measure bool) float64 {
	left := frame.TopLeft.X + framePadding
	right := frame.TopLeft.X + frame.Width - framePadding
	x := left
	for _, actor := range d.actors {
		center := actor.Center().X
		if center < frame.TopLeft.X || center > right {
			continue
		}
		if x != left {
			if x+width > center-framePadding {
				x = left
			}
			break
		}
		if left+width+label.PADDING <= center || center+framePadding+width > right {
			break
		}
		x = center + framePadding
	}
	if len(d.spans) == 0 || first > last {
		return x
	}
	// The guards share one left edge. For each participant find the
	// rightmost safe origin before its bars and the first one after them.
	// A short guard may pass a bar which ends before the longest guard.
	type interval struct{ before, after float64 }
	slots := make([]interval, last-first+1)
	for i := range slots {
		slots[i] = interval{right - width, left}
	}
	for _, bar := range d.spans {
		lane := d.rank[d.owner[bar]]
		if lane < first || lane > last || gap(bar.Style.Opacity, 1) == 0 {
			continue
		}
		slot := &slots[lane-first]
		for _, guard := range frame.ChildrenArray {
			y := d.frameTop[guard]
			w, h := groupTitleSize(guard)
			if y < bar.TopLeft.Y+bar.Height && y+h+2*label.PADDING > bar.TopLeft.Y {
				slot.before = min(slot.before, bar.TopLeft.X-framePadding-(w+badgeWidth(guard)))
				slot.after = max(slot.after, bar.TopLeft.X+bar.Width+framePadding)
			}
		}
	}
	clear := func(x float64) float64 {
		for _, slot := range slots {
			if x > slot.before && x < slot.after {
				x = slot.after
			}
		}
		return x
	}
	if candidate := clear(x); candidate+width <= right {
		return candidate
	}
	if x != left {
		if candidate := clear(left); candidate+width <= right {
			return candidate
		}
	}
	// Prefer continuous bars even when other messages wrap. Explicit
	// spacing or a width that cannot accommodate them takes precedence.
	if !measure || first == last || d.relaxGuards || d.graph.Root.HorizontalGap != nil || d.graph.Root.GridGap != nil {
		return left
	}
	// Evaluate each gap once. The suffix minimum protects every lane
	// to its right and the running maximum protects those to its left.
	for k := len(slots) - 2; k > 0; k-- {
		slots[k].before = min(slots[k].before, slots[k+1].before)
	}
	best, extra := first, math.Inf(1)
	x = left
	for k := 0; k < len(slots)-1; k++ {
		x = max(x, slots[k].after)
		if need := x - slots[k+1].before; need < extra {
			best, extra = first+k, need
		}
	}
	if extra > 0 {
		d.expandedGuards = true
		distance := d.lanes[best+1].Center().X - d.lanes[best].Center().X
		d.laneGaps = append(d.laneGaps, laneConstraint{best, best + 1, distance + extra})
	}
	return left
}

func isFrame(o *d2graph.Object) bool {
	return o.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup || o.IsSequenceDiagramBranch()
}

// A checkpoint is one authored timeline item. Its visual children belong to
// their participants so they receive exactly the same appearance as a mirror.
func (d *diagram) placeCheckpoints() {
	for _, it := range d.timeline {
		if !it.object.IsSequenceDiagramCheckpoint() {
			continue
		}
		b := emptyBounds()
		for _, actor := range it.repeats {
			header := d.repeatActor(actor, it.object.IDVal)
			placeHeader(header, actor.Center().X, it.y)
			header.ZIndex = 6
			d.events = append(d.events, header)
			d.owner[header] = actor
			b.include(objectBounds(header))
		}
		if math.IsInf(b.minX, 1) {
			b.point(0, it.y)
		}
		it.object.Box = b.box()
	}
}

func (d *diagram) repeatActor(actor *d2graph.Object, name string) *d2graph.Object {
	// Structured actors may have consumed all their field children.
	if actor.Children == nil {
		actor.Children = make(map[string]*d2graph.Object)
	}
	clone := *actor
	clone.Parent = actor
	clone.Shape.Value = d2target.ShapeSequenceDiagramActor
	clone.Children = make(map[string]*d2graph.Object)
	clone.ChildrenArray = nil
	clone.References = nil
	for i := 0; ; i++ {
		clone.IDVal = name
		if i > 0 {
			clone.IDVal += strconv.Itoa(i)
		}
		clone.ID = d2format.Format(d2ast.MakeKeyPath([]string{clone.IDVal}))
		if _, exists := actor.Children[strings.ToLower(clone.ID)]; !exists {
			break
		}
	}
	clone.Box = geo.NewBox(geo.NewPoint(actor.TopLeft.X, 0), actor.Width, actor.Height)
	actor.Children[strings.ToLower(clone.ID)] = &clone
	actor.ChildrenArray = append(actor.ChildrenArray, &clone)
	d.graph.Objects = append(d.graph.Objects, &clone)
	return &clone
}

func (d *diagram) actorEnd() (end, mirrorAbove float64) {
	for _, o := range d.graph.Objects {
		if o == d.graph.Root || o.Shape.Value == d2target.ShapeSequenceDiagramActorGroup {
			continue
		}
		end = math.Max(end, objectBounds(o).maxY)
	}
	for _, it := range d.timeline {
		if it.edge != nil {
			end = math.Max(end, edgeBounds(it.edge).maxY)
		}
	}
	end += math.Max(d.vgap, spanPadding)
	if d.graph.Root.Sequence != nil && d.graph.Root.Sequence.Mirrored {
		for _, a := range d.actors {
			if d.lifetimes[a].delete == nil {
				_, above, _ := headerBounds(a)
				mirrorAbove = max(mirrorAbove, above)
			}
		}
	}
	return end, mirrorAbove
}

func (d *diagram) finishActors() {
	end, mirrorAbove := d.actorEnd()
	mirrored := d.graph.Root.Sequence != nil && d.graph.Root.Sequence.Mirrored
	for _, a := range d.actors {
		b := bodyBounds(a).withCornerBadges(a)
		x := a.Center().X
		lineEnd := end
		if stop := d.lifetimes[a].delete; stop != nil {
			lineEnd = stop.TopLeft.Y
		} else if mirrored {
			clone := d.repeatActor(a, "mirror")
			placeHeader(clone, x, end+mirrorAbove)
			lineEnd = bodyBounds(clone).minY
		}
		style := d2graph.Style{Stroke: &d2graph.Scalar{Value: color.N3}, StrokeDash: &d2graph.Scalar{Value: "5"}, StrokeWidth: &d2graph.Scalar{Value: "1"}}
		if a.Style.Stroke != nil {
			style.Stroke = a.Style.Stroke
		} else if theme := d.graph.Theme; theme != nil && theme.Colors.Neutrals.N3 == theme.Colors.Neutrals.N7 {
			// Origami and C4 use the canvas color for N3. Keep their
			// muted N5 at full opacity on a one-pixel dashed line.
			style.Stroke.Value = color.N5
		} else {
			style.Opacity = &d2graph.Scalar{Value: "0.7"}
		}
		if a.Style.StrokeDash != nil {
			style.StrokeDash = a.Style.StrokeDash
		}
		// Break the lifeline around event bodies and outside labels. Index is
		// part of edge identity, so each visible segment is independently addressable.
		var interruptions []bounds
		for _, o := range d.events {
			if d.owner[o] == a {
				if n := d.sharedNotes[o]; n != nil {
					o = n.page
				}
				// Invisible events still reserve their row, but nothing
				// occludes the lifeline. Shared pages use the owner's paint.
				if gap(o.Style.Opacity, 1) == 0 {
					continue
				}
				body := bodyBounds(o)
				if body.minX <= x && x <= body.maxX {
					interruptions = append(interruptions, body)
				}
			}
		}
		sort.SliceStable(interruptions, func(i, j int) bool { return interruptions[i].minY < interruptions[j].minY })
		start := b.maxY
		index := 0
		segment := func(stop float64) {
			if stop <= start {
				return
			}
			d.graph.Edges = append(d.graph.Edges, &d2graph.Edge{Index: index, Src: a, Dst: &d2graph.Object{ID: d2sequence.LifelineEndID(a.ID)}, Attributes: d2graph.Attributes{Style: style}, Route: []*geo.Point{geo.NewPoint(x, start), geo.NewPoint(x, stop)}, ZIndex: 2})
			index++
		}
		for _, gap := range interruptions {
			segment(math.Min(lineEnd, gap.minY-label.PADDING))
			start = math.Max(start, gap.maxY+label.PADDING)
		}
		segment(lineEnd)
	}
}

func (d *diagram) placeActorGroups(preview bool) {
	var end, mirrorAbove float64
	if preview {
		end, mirrorAbove = d.actorEnd()
	}
	peers := make(map[*d2graph.Object]bounds)
	for _, group := range d.actorGroups {
		g := group.node
		if len(g.ChildrenArray) == 0 {
			g.ZIndex = 0
			continue
		}
		b := emptyBounds()
		for _, o := range d.graph.Objects {
			if o != g && o.IsDescendantOf(g) {
				body := objectBounds(o)
				b.include(body)
				// During reflow the final lifeline segments and mirrored
				// actors do not exist yet. Project their combined extent.
				if preview && d.owner[o] == o && d.lifetimes[o].delete == nil {
					b.maxY = max(b.maxY, end)
					if mirrorAbove > 0 {
						b.maxY = max(b.maxY, end+mirrorAbove+bodyBounds(o).halfHeight())
					}
				}
			}
		}
		for _, e := range d.graph.Edges {
			if d2sequence.IsLifelineEnd(e.Dst) && e.Src.IsDescendantOf(g) {
				b.include(edgeBounds(e))
			}
		}
		if math.IsInf(b.minX, 1) {
			b = bounds{0, 0, 100, 60}
		}
		// Use the same horizontal extents as the lane solver. A shared
		// note can span several groups without widening any of them.
		b.minX = d.lanes[group.first].Center().X - group.left
		b.maxX = d.lanes[group.last].Center().X + group.right
		// The group exists even if every actor inside it is created later.
		// Keep its title above timeline frames that contain those creations.
		space := frameInsets(g)
		if space.bottom > framePadding || space.after > 0 {
			// After a participant has been deleted, later messages may
			// still cross its lane. A footer must clear those rows too.
			if end == 0 {
				end, _ = d.actorEnd()
			}
			b.maxY = max(b.maxY, end-max(d.vgap, spanPadding))
		}
		firstHeader := b.minY
		b.minY = math.Min(b.minY, d.headerBottom) - space.top
		b.maxY += space.bottom
		if space.middle > 0 && len(d.timeline) == 0 {
			// With no message gap to open, keep the midpoint at
			// least half a title height above the first header.
			b.minY = min(b.minY, 2*firstHeader-space.middle-b.maxY)
		}
		g.Box = b.box()
		g.ZIndex = 0
		row, ok := peers[g.Parent]
		if !ok {
			row = emptyBounds()
		}
		row.minY = min(row.minY, b.minY-space.before)
		row.maxY = max(row.maxY, b.maxY+space.after)
		peers[g.Parent] = row
	}
	// Align the outside extents of sibling title rows, not their actors.
	// Keep the individual lifeline ends unless a footer needs the bottom row.
	for _, group := range d.actorGroups {
		g := group.node
		if len(g.ChildrenArray) == 0 {
			continue
		}
		row, space := peers[g.Parent], frameInsets(g)
		bottom := g.TopLeft.Y + g.Height
		if space.bottom > framePadding || space.after > 0 {
			bottom = row.maxY - space.after
		}
		g.TopLeft.Y = row.minY + space.before
		g.Height = bottom - g.TopLeft.Y
	}
}

func (d *diagram) fitRoot() {
	b := emptyBounds()
	for _, o := range d.graph.Objects {
		if o != d.graph.Root {
			b.include(objectBounds(o))
		}
	}
	for _, e := range d.graph.Edges {
		b.include(edgeBounds(e))
	}
	if math.IsInf(b.minX, 1) {
		b = bounds{}
	}
	root := d.graph.Root
	setPosition(&root.LabelPosition, label.InsideTopCenter)
	w := b.maxX - b.minX + padding*2
	width := max(w, float64(root.LabelDimensions.Width)+padding*2)
	if d.graph.RootLevel > 0 && root.HasIcon() {
		// The icon stands beside the title.
		corner := label.InsideTopLeft
		if *root.LabelPosition == corner.String() {
			corner = label.InsideTopRight
		}
		setPosition(&root.IconPosition, corner)
		if root.HasLabel() && *root.IconPosition == corner.String() {
			const room = d2target.MAX_ICON_SIZE + 2*label.PADDING
			switch label.FromString(*root.LabelPosition) {
			case label.InsideTopCenter:
				width = max(width, float64(root.LabelDimensions.Width)+2*room)
			case label.InsideTopLeft, label.InsideTopRight:
				width = max(width, float64(root.LabelDimensions.Width)+room+label.PADDING)
			}
		}
	}
	h := b.maxY - b.minY + padding*2
	dx, dy := padding-b.minX, padding-b.minY
	root.Box = geo.NewBox(geo.NewPoint(0, 0), width, h)
	if d.graph.RootLevel > 0 && root.HasSequenceFrame() {
		x, y := fitShapedContainer(root, width, h)
		dx += x + (width-w)/2
		dy += y
	} else {
		var space geo.Spacing
		if d.graph.RootLevel > 0 && root.HasIcon() {
			_, space = root.SpacingOpt(0, 0, true)
			dx += (width - w) / 2
		}
		if root.HasLabel() {
			space.Top = max(space.Top, float64(root.LabelDimensions.Height)+padding)
		}
		root.Width += space.Left + space.Right
		root.Height += space.Top + space.Bottom
		dx += space.Left
		dy += space.Top
	}
	for _, o := range d.graph.Objects {
		if o != d.graph.Root {
			o.TopLeft.X += dx
			o.TopLeft.Y += dy
		}
	}
	for _, e := range d.graph.Edges {
		e.Move(dx, dy)
	}
}

// Fit the complete timeline, including its routes, inside the usable part of
// the enclosing shape. A short package title can occupy the tab by itself.
func fitShapedContainer(root *d2graph.Object, w, h float64) (float64, float64) {
	_, space := root.SpacingOpt(0, 0, true)
	if root.Shape.Value == d2target.ShapePackage && space.Top > 0 && !root.HasIcon() {
		root.SizeToContent(w, h, 0, 0)
		if root.GetLabelTopLeft().Y+float64(root.LabelDimensions.Height) <= root.LayoutInnerBox().TopLeft.Y {
			space.Top = 0
		}
	}
	w += space.Left + space.Right
	h += space.Top + space.Bottom
	root.SizeToContent(w, h, 0, 0)
	inner := root.LayoutInnerBox()
	return inner.TopLeft.X + space.Left + (inner.Width-w)/2, inner.TopLeft.Y + space.Top + (inner.Height-h)/2
}
