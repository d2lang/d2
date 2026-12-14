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
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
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
	spanMinimums []spanMinimum
	repeats      []*d2graph.Object
	captionGap   float64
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

type diagram struct {
	laneStep                                          float64
	sharedNotes                                       map[*d2graph.Object]*sharedNote
	laneGaps                                          []laneConstraint
	captionHeight, spanShift                          map[*d2graph.Object]float64
	graph                                             *d2graph.Graph
	lifetimes                                         map[*d2graph.Object]lifetime
	headerBottom                                      float64
	actors, lanes, spans, events, groups, checkpoints []*d2graph.Object
	actorGroups                                       []actorGroup
	owner                                             map[*d2graph.Object]*d2graph.Object
	rank                                              map[*d2graph.Object]int
	depth                                             map[*d2graph.Object]int
	spanEnd                                           map[*d2graph.Object]int
	timeline                                          []*item
	emptySpans                                        map[*d2graph.Object]float64
	frameTop, frameBottom                             map[*d2graph.Object]float64
	hgap, vgap                                        float64
}

// Layout places a single sequence diagram after graph text dimensions have been
// measured. The caller is responsible for extracting nested sequence diagrams.
func Layout(ctx context.Context, g *d2graph.Graph) error {
	return layoutStep(ctx, g, defaultLaneStep)
}

func layoutStep(ctx context.Context, g *d2graph.Graph, step float64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d := &diagram{
		graph: g, laneStep: step,
		owner: make(map[*d2graph.Object]*d2graph.Object),
		rank:  make(map[*d2graph.Object]int), depth: make(map[*d2graph.Object]int),
		emptySpans: make(map[*d2graph.Object]float64),
		frameTop:   make(map[*d2graph.Object]float64), frameBottom: make(map[*d2graph.Object]float64),
	}
	d.hgap = gap(g.Root.HorizontalGap, gap(g.Root.GridGap, defaultHorizontalGap))
	d.vgap = gap(g.Root.VerticalGap, gap(g.Root.GridGap, defaultVerticalGap))
	if err := d.collect(g.Root, nil, 0); err != nil {
		return err
	}
	for i, a := range d.lanes {
		d.rank[a] = i
	}
	if err := d.buildTimeline(); err != nil {
		return err
	}
	// Activation bounds are known only after routing. Clearing one caption
	// can move the midpoint of an overlapping activation. Recheck the
	// result, but bound the work even for contradictory placement hints.
	const maxReflows = 3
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
		d.placeNotes(left, right)
		d.placeSharedNotes()
		d.placeBoundaries()
		d.routeEndpoints()
		if pass == maxReflows {
			break
		}
		// Measure the frame before checking pinned text and neighboring
		// lifelines. Only the final placement emits branch dividers.
		d.placeMessageGroups(false)
		if !d.clearSpanCaptions() && len(d.laneGaps) == previousGaps {
			break
		}
	}
	d.placeCheckpoints()
	d.placeMessageGroups(true)
	d.finishActors()
	d.placeActorGroups()
	d.fitRoot()
	return nil
}

func gap(s *d2graph.Scalar, fallback float64) float64 {
	if s == nil {
		return fallback
	}
	n, err := strconv.ParseFloat(s.Value, 64)
	if err != nil || n < 0 || math.IsInf(n, 0) || math.IsNaN(n) {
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
			setPosition(&o.LabelPosition, label.InsideTopLeft)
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
			setPosition(&o.LabelPosition, label.InsideTopCenter)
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
						o.Class = actor.Class
						o.SQLTable = actor.SQLTable
						o.ContentAspectRatio = actor.ContentAspectRatio
					} else {
						setPosition(&o.LabelPosition, label.InsideMiddleCenter)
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
	if o.Icon != nil && o.Shape.Value != d2target.ShapeImage {
		setPosition(&o.LabelPosition, label.OutsideTopCenter)
		setPosition(&o.IconPosition, label.InsideMiddleCenter)
	} else if o.HasOutsideBottomLabel() {
		setPosition(&o.LabelPosition, label.OutsideBottomCenter)
	} else {
		setPosition(&o.LabelPosition, label.InsideMiddleCenter)
	}
}

func (d *diagram) buildTimeline() error {
	var edges []*d2graph.Edge
	for _, e := range d.graph.Edges {
		if !d2sequence.IsLifelineEnd(e.Dst) {
			edges = append(edges, e)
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
	events := append(d.events[:len(d.events):len(d.events)], d.checkpoints...)
	for _, entry := range d2graph.SequenceTimeline(edges, events, d.spans, d.groups) {
		if o := entry.Object; o != nil && o.SequenceNoteContinuation {
			if len(d.timeline) == 0 || !d.timeline[len(d.timeline)-1].object.IsSequenceDiagramNote() {
				return fmt.Errorf("missing first page for shared note %s", o.AbsID())
			}
			d.extendNote(d.timeline[len(d.timeline)-1], o)
			continue
		}
		it := &item{edge: entry.Edge, object: entry.Object, pos: entry.Order, frame: entry.Frame, afterGap: entry.Gap}
		d.timeline = append(d.timeline, it)
		if o := entry.Object; o != nil {
			switch {
			case o.IsSequenceDiagramGroup() || o.IsSequenceDiagramBranch():
				it.below = math.Max(40, float64(o.LabelDimensions.Height)+framePadding*2)
			case o.IsSequenceDiagramCheckpoint():
				for _, actor := range d.actors {
					if absent[actor] {
						continue
					}
					it.repeats = append(it.repeats, actor)
					margin, _ := actor.Spacing()
					it.above = math.Max(it.above, actor.Height/2+margin.Top)
					it.below = math.Max(it.below, actor.Height/2+margin.Bottom)
				}
			case o.IsSequenceDiagramSpan():
				it.above, it.below = spanPadding, spanPadding
			default:
				margin, _ := o.Spacing()
				it.above, it.below = o.Height/2+margin.Top, o.Height/2+margin.Bottom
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
		} else if e.SrcArrow != e.DstArrow {
			it.drop = gap(e.HeightAttr, 0)
		}
		it.above, it.below = h, it.drop+h
		if position := messageLabelPosition(e); position.IsOutside() && (e.Label.Value != "" || e.SequenceNumber > 0) {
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
			c := d2exporter.ToConnection(e, nil)
			if self {
				c.Route = it.messageRoute(0, 0, true)
			} else {
				reversed := d.rank[d.owner[e.Src]] > d.rank[d.owner[e.Dst]]
				run := messageLabelRun(e, reversed, 0, 0)
				pos := messageLabelPosition(e)
				if reversed {
					run = -run
					pos = pos.Mirrored()
				}
				c.Route = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(run, 0)}
				if it.drop > 0 {
					c.LabelPosition = pos.String()
				}
			}
			b := attachmentBounds(&c)
			if !self && it.drop > 0 {
				// The wire's slope changes when lanes widen. Both endpoint
				// captions fit within the horizontal extents at either end.
				b.maxY += it.drop
			}
			it.above, it.below = math.Max(it.above, -b.minY), math.Max(it.below, b.maxY)
		}
		for _, o := range []*d2graph.Object{e.Src, e.Dst} {
			it.reserveBoundary(o)
			if absent != nil && o.SequenceBoundary {
				absent[o.Parent] = o.SequenceLifetimeEvent() == "delete"
			}
		}
	}
	d.reserveSpanExtents()
	return nil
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
	first, last := make(map[*d2graph.Object]int), make(map[*d2graph.Object]int)
	d.spanEnd = last
	for _, s := range d.spans {
		for i, it := range d.timeline {
			inside := it.object != nil && it.object.IsDescendantOf(s)
			if it.edge != nil {
				inside = it.edge.Src.IsDescendantOf(s) || it.edge.Dst.IsDescendantOf(s)
			}
			if inside {
				if _, ok := first[s]; !ok {
					first[s] = i
				}
				last[s] = i
			}
		}
	}
	above, below := make([]float64, len(d.timeline)), make([]float64, len(d.timeline))
	for _, s := range d.spans {
		start, ok := first[s]
		if !ok {
			continue
		}
		end := last[s]
		top, bottom := 0., 0.
		for p := s; p != nil && p != d.owner[s]; p = p.Parent {
			if _, span := d.depth[p]; !span {
				continue
			}
			t, b := spanPadding, spanPadding
			if p.Label.Value != "" && p.LabelPosition != nil {
				height := float64(p.LabelDimensions.Height) + label.PADDING*2
				switch label.FromString(*p.LabelPosition) {
				case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight, label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
					t += height
				case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight, label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
					b += height
				}
			}
			if first[p] == start {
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
			sender := e.Src
			if it.reversed() {
				sender = e.Dst
			}
			if it.drop == 0 || d.owner[e.Src] != d.owner[e.Dst] || !sender.IsDescendantOf(s) {
				_, inset := s.Spacing()
				bottom += max(0, minSpanHeight-2*spanPadding-inset.Top-inset.Bottom)
			}
		}
		above[start] = math.Max(above[start], top)
		below[end] = math.Max(below[end], endOffset+bottom)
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
	receiver := it.edge.Dst
	if it.reversed() {
		receiver = it.edge.Src
	}
	if d.owner[receiver] == d.owner[span] {
		return it.drop
	}
	return 0
}

func groupTitleWidth(g *d2graph.Object) float64 {
	width := float64(g.LabelDimensions.Width)
	if g.HasIcon() && g.IconPosition == nil {
		if !g.HasLabel() {
			return d2target.SequenceTitleIconSize
		}
		width += d2target.SequenceTitleIconWidth
	}
	return width
}

func groupTitleHeight(g *d2graph.Object) float64 {
	h := float64(g.LabelDimensions.Height)
	if g.HasIcon() && g.IconPosition == nil {
		h = max(h, d2target.SequenceTitleIconSize)
	}
	return framePadding + h + label.PADDING*2
}

func (d *diagram) actorGroupDepth(a *d2graph.Object) float64 {
	v := 0.
	for p := a.Parent; p != nil && p != d.graph.Root; p = p.Parent {
		if p.Shape.Value == d2target.ShapeSequenceDiagramActorGroup {
			v += groupTitleHeight(p)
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
		margin, _ := a.Spacing()
		left[i] = a.Width/2 + margin.Left
		right[i] = a.Width/2 + margin.Right
		if a.Parent.IsSequenceDiagramActorGroup() {
			// An off-center label can extend beyond either side of its actor.
			body := objectBounds(a)
			left[i], right[i] = a.Center().X-body.minX, body.maxX-a.Center().X
		} else if a.LabelPosition != nil {
			switch label.FromString(*a.LabelPosition) {
			case label.OutsideTopCenter, label.OutsideBottomCenter:
				half := float64(a.LabelDimensions.Width) / 2
				left[i], right[i] = max(left[i], half), max(right[i], half)
			}
		}
		depth := d.actorGroupDepth(a)
		groupDepth = max(groupDepth, depth)
		if d.lifetimes[a].create == nil {
			half := (a.Height + margin.Top + margin.Bottom) / 2
			above = max(above, depth+half)
			below = max(below, half)
		}
	}
	for _, o := range d.events {
		m, _ := o.Spacing()
		if note := d.sharedNotes[o]; note != nil {
			if note.page == o {
				left[note.left] = max(left[note.left], d.lanes[note.left].Width/2+m.Left)
				right[note.right] = max(right[note.right], d.lanes[note.right].Width/2+m.Right)
			}
			continue
		}
		i := d.rank[d.owner[o]]
		dx := noteOffsets[o]
		if dx != 0 || d.lanes[i].Parent.IsSequenceDiagramActorGroup() {
			// Reserve only the side occupied by a displaced note, including
			// outside labels and icons that must stay inside its group.
			body := objectBounds(o)
			center := o.Center().X - dx
			left[i] = max(left[i], center-body.minX)
			right[i] = max(right[i], body.maxX-center)
		} else {
			left[i] = max(left[i], o.Width/2+m.Left)
			right[i] = max(right[i], o.Width/2+m.Right)
		}
	}
	for _, s := range d.spans {
		i := d.rank[d.owner[s]]
		offset := d.spanOffsetX(s)
		halfWidth := activationWidth(s) / 2
		w := spanWidth + float64(d.depth[s])*spanWidth/2
		left[i] = max(left[i], w, halfWidth-offset)
		right[i] = max(right[i], w, halfWidth+offset)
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
				left[i], right[i] = max(left[i], radius), max(right[i], radius)
				continue
			}
			offset := 0.
			for _, o := range []*d2graph.Object{e.Src, e.Dst} {
				if _, ok := d.depth[o]; ok {
					offset = max(offset, d.spanOffsetX(o)+activationWidth(o)/2)
				}
			}
			overhang := float64(e.LabelDimensions.Width)/2 + spanWidth
			if d.lanes[i].Parent.IsSequenceDiagramActorGroup() && messageLabelPosition(e).IsOutside() {
				// A caption above or below the loop already fits within
				// selfTravel. Only a standalone icon can straddle the bend.
				overhang = 0
				if standaloneIcon(e) {
					overhang = messageIconSize(e) + label.PADDING + e.StrokeWidth()/2
				}
			}
			right[i] = max(right[i], offset+selfTravel(e)+overhang)
		}
	}
	// A title spans the whole group. Only the two outside edges need
	// padding, and internal messages may already provide the required run.
	incoming := make([][]laneConstraint, n)
	for i := range d.actorGroups {
		g := &d.actorGroups[i]
		lo, hi := g.first, g.last
		if len(g.node.ChildrenArray) == 0 {
			continue // The empty group already has its own header column.
		}
		title := groupTitleWidth(g.node)
		margin, _ := g.node.Spacing()
		switch label.FromString(*g.node.LabelPosition) {
		case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom:
			margin.Left = max(margin.Left, title+2*label.PADDING)
			title = 0
		case label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
			margin.Right = max(margin.Right, title+2*label.PADDING)
			title = 0
		}
		missing := title - left[lo] - right[hi]
		if missing > 0 {
			if lo == hi {
				// There is no internal gap to widen. Center the title over
				// the contents, which may extend farther on one side.
				left[lo] += missing / 2
				right[hi] += missing / 2
			} else {
				incoming[hi] = append(incoming[hi], laneConstraint{lo, hi, missing})
			}
		}
		left[lo] += framePadding
		right[hi] += framePadding
		g.left, g.right = left[lo], right[hi]
		left[lo] += margin.Left
		right[hi] += margin.Right
	}
	for _, c := range d.laneGaps {
		incoming[c.to] = append(incoming[c.to], c)
	}
	for _, it := range d.timeline {
		if note := d.sharedNotes[it.object]; note != nil {
			lo, hi := note.left, note.right
			want := note.width - (d.lanes[lo].Width+d.lanes[hi].Width)/2
			incoming[hi] = append(incoming[hi], laneConstraint{lo, hi, want})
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
		want := 0.
		var inset [2]float64
		wideParent := false
		for i, endpoint := range []*d2graph.Object{e.Src, e.Dst} {
			if endpoint.SequenceBoundary {
				want += endpoint.Width/2 + boundaryMargin(endpoint, d.rank[d.owner[endpoint]] == hi)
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
			for other := range d.spanShift {
				if d.owner[other] != actor || other.TopLeft.Y >= it.y+it.below || other.TopLeft.Y+other.Height <= it.y-it.above {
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
		want += messageLabelRun(e, d.rank[d.owner[e.Src]] == hi, inset[0], inset[1])
		incoming[hi] = append(incoming[hi], laneConstraint{lo, hi, want})
	}
	// Every constraint points to the right. Choosing the earliest legal
	// center in actor order therefore yields the minimum total width.
	centers := make([]float64, n)
	centers[0] = left[0]
	for i := 1; i < n; i++ {
		step := right[i-1] + left[i] + d.hgap
		if d.graph.Root.HorizontalGap == nil && d.graph.Root.GridGap == nil {
			step = max(step, d.laneStep)
		}
		centers[i] = centers[i-1] + step
		for _, c := range incoming[i] {
			centers[i] = max(centers[i], centers[c.from]+c.distance)
		}
	}
	titleHeight := 0.
	if d.graph.Root.HasLabel() {
		titleHeight = float64(d.graph.Root.LabelDimensions.Height) + padding
	}
	d.headerBottom = titleHeight + max(above+below, groupDepth)
	for i, a := range d.lanes {
		margin, _ := a.Spacing()
		y := d.headerBottom - below - (a.Height+margin.Bottom-margin.Top)/2
		a.TopLeft = geo.NewPoint(centers[i]-a.Width/2, y)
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

// An off-center label sits a quarter of the way along the message. Reserve
// enough horizontal space for its near half to clear the participant.
func messageLabelRun(e *d2graph.Edge, reversed bool, left, right float64) float64 {
	mainWidth := float64(e.LabelDimensions.Width)
	fraction := label.CENTER_LABEL_POSITION
	if near := e.Attributes.LabelPosition; near != nil {
		switch d2ast.LabelPositionsMapping[near.Value] {
		case label.InsideMiddleLeft, label.OutsideTopLeft, label.OutsideBottomLeft:
			fraction = label.LEFT_LABEL_POSITION
		case label.InsideMiddleRight, label.OutsideTopRight, label.OutsideBottomRight:
			fraction = label.RIGHT_LABEL_POSITION
		}
	}
	var endpointRun float64
	src, dst := left, right
	if e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" {
		src = max(src, float64(e.SrcArrowhead.LabelDimensions.Width))
	}
	if e.DstArrowhead != nil && e.DstArrowhead.Label.Value != "" {
		dst = max(dst, float64(e.DstArrowhead.LabelDimensions.Width))
	}
	if src > left || dst > right {
		if e.Attributes.LabelPosition != nil || e.IsSequenceSeparator() || gap(e.HeightAttr, 0) > 0 {
			left, right = src, dst
		} else {
			// Default captions sit above the wire and endpoint labels
			// below it. On a loop each endpoint gets its own leg.
			endpointRun = src + dst + 2*padding
			if e.Src.SequenceDiagramActor() == e.Dst.SequenceDiagramActor() {
				endpointRun = max(src, dst) + 2*padding
			}
		}
	}
	if reversed {
		left, right = right, left
	}
	if e.Label.Value == "" && e.SequenceNumber == 0 {
		return max(endpointRun, left+right+2*padding)
	}
	// A fixed icon stays on the page-left side even for a reply.
	if size := messageIconSize(e); size > 0 {
		run := size + d2target.CONNECTION_ICON_LABEL_GAP
		wait := e.IsSequenceSeparator()
		loop := !wait && e.Src.SequenceDiagramActor() == e.Dst.SequenceDiagramActor()
		if wait && e.Attributes.LabelPosition == nil || loop && messageLabelPosition(e).IsOutside() {
			// A loop or automatic wait centers the icon and text together.
			mainWidth += run
		} else {
			left += run
		}
	}
	return max(endpointRun, (left+mainWidth/2+padding)/fraction, (right+mainWidth/2+padding)/(1-fraction))
}

func selfDrop(e *d2graph.Edge) float64 {
	// The timeline already reserves outside captions above or below the loop.
	drop := 32.0
	if !messageLabelPosition(e).IsOutside() {
		drop = max(drop, float64(e.LabelDimensions.Height)+12)
	}
	if !hasEndpointLabels(e) {
		return drop
	}
	// Both endpoint captions sit inside the loop. Keep the same clearance
	// from each leg even if only one endpoint has a caption.
	c := d2exporter.ToConnection(e, nil)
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
	return max(60, float64(e.LabelDimensions.Width)/2+padding)
}
func (d *diagram) inGroup(it *item, g *d2graph.Object) bool {
	return it.frame != nil && it.frame.IsDescendantOf(g)
}

func (d *diagram) placeTimeline() error {
	first, last := make(map[*d2graph.Object]int), make(map[*d2graph.Object]int)
	for _, g := range d.groups {
		first[g] = -1
		for i, it := range d.timeline {
			if d.inGroup(it, g) {
				if first[g] < 0 {
					first[g] = i
				}
				last[g] = i
			}
		}
	}
	// A frame boundary ends a shared row and leaves room for its border.
	boundary := make([]bool, len(d.timeline)+1)
	opening, closing := make([][]*d2graph.Object, len(d.timeline)), make([][]*d2graph.Object, len(d.timeline))
	for _, g := range d.groups {
		if first[g] >= 0 {
			start, end := first[g], last[g]
			boundary[start], boundary[end+1] = true, true
			// Collection visits every parent before its descendants.
			opening[start] = append(opening[start], g)
			closing[end] = append(closing[end], g)
		}
	}
	for i, it := range d.timeline {
		if it.object != nil && containsObject(d.groups, it.object) {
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
	end, bottom := headerBottom, headerBottom
	nextGap := d.vgap
	explicit := false
	var frameGap *d2graph.Scalar
	for i, it := range d.timeline {
		y := end + nextGap
		if frameGap != nil {
			y = bottom + gap(frameGap, d.vgap) + it.above
		} else if !explicit {
			y = math.Max(y, bottom+d.vgap+it.above)
			if i > 0 && d.graph.Root.VerticalGap == nil && d.graph.Root.GridGap == nil {
				y = math.Max(y, end+defaultRowStep)
			}
		} else if boundary[i] {
			// Rows may share time within a frame. Items outside it must
			// clear its closing border, including when its last gap is zero.
			y = math.Max(y, bottom+it.above+framePadding)
		}
		it.fixedGap = explicit || frameGap != nil
		y += it.captionGap
		for _, g := range opening[i] {
			top := y - it.above
			d.frameTop[g] = top
			// A frame's title and every guard occupy their own rows. All
			// branches can then use the same inset, independent of title width.
			y += groupTitleHeight(g)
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
			if containsObject(d.groups, o) {
				d.frameTop[o] = y
				d.frameBottom[o] = y + it.below
			} else if _, isSpan := d.depth[o]; isSpan {
				d.emptySpans[o] = y
			} else if !o.IsSequenceDiagramCheckpoint() {
				o.TopLeft = geo.NewPoint(d.owner[o].Center().X-o.Width/2, y-o.Height/2)
				o.ZIndex = 6
			}
			end = y
			if containsObject(d.groups, o) {
				end += it.below
			}
		}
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
			bottom += framePadding
			d.frameBottom[g] = bottom
			if g.VerticalGap != nil {
				frameGap = g.VerticalGap
			}
		}
		explicit = it.afterGap != nil
		nextGap = gap(it.afterGap, d.vgap)
	}
	// An empty group still has a finite, visible frame at its textual position.
	for _, g := range d.groups {
		if _, placed := d.frameTop[g]; placed {
			continue
		}
		if first[g] >= 0 {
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
		x := sx + selfTravel(it.edge)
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

type spanExtent struct {
	left, right         float64
	fromLeft, fromRight float64 // Arrowhead widths on shared arrival rows.
	peer                *d2graph.Object
}

func (d *diagram) placeSpans() {
	spans := insideOut(d.spans)
	extents := make(map[*d2graph.Object]*spanExtent, len(spans))
	for _, s := range spans {
		bar := &spanExtent{}
		extents[s] = bar
		minY, maxY := math.Inf(1), math.Inf(-1)
		for _, it := range d.timeline {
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
				if e.Src == s && e.Dst == s && it.waitRadius == 0 {
					bar.right = max(bar.right, selfTravel(e))
				} else if end == s && head != nil && head.Label.Value != "" {
					width := float64(head.LabelDimensions.Width) + label.PADDING
					if d.rank[peer] < d.rank[d.owner[s]] {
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
			if child.Box != nil && !containsObject(d.groups, child) {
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
		minY -= spanPadding
		maxY += spanPadding
		if s.Label.Value != "" && s.LabelPosition != nil {
			p := label.FromString(*s.LabelPosition)
			switch p {
			case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
				minY -= float64(s.LabelDimensions.Height) + label.PADDING*2
			case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
				maxY += float64(s.LabelDimensions.Height) + label.PADDING*2
			}
		}
		h := max(minSpanHeight, maxY-minY, d.captionHeight[s])
		w := activationWidth(s)
		if s.HeightAttr != nil {
			h = math.Max(h, gap(s.HeightAttr, h))
		}
		bar.left += w / 2
		bar.right += w / 2
		s.Box = geo.NewBox(geo.NewPoint(d.owner[s].Center().X+d.spanOffsetX(s)-w/2, minY), w, h)
		s.ZIndex = d2target.SequenceActivationZIndex
	}
	d.splitSpans(spans, extents)
}

func (d *diagram) spanOffsetX(s *d2graph.Object) float64 {
	return float64(d.depth[s])*spanWidth/2 + d.spanShift[s]
}

// On one row, arrivals from opposite sides can meet at different bars of
// the same actor. Favor the side facing the sender at the first pair of
// siblings where their paths diverge. The timeline is in arrival order.
func (d *diagram) sharedArrivals(extents map[*d2graph.Object]*spanExtent) {
	if len(extents) < 2 {
		return
	}
	type arrival struct {
		bar      *spanExtent
		y, width float64
		left     bool
	}
	last := make(map[*d2graph.Object]arrival)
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
			width, _ := head.Dimensions(e.StrokeWidth())
			y := e.Route[i].Y
			left := d.rank[d.owner[ends[1-i]]] < d.rank[d.owner[end]]
			for s := end; extents[s] != nil; s = s.Parent {
				a := arrival{extents[s], y, width, left}
				b := last[s.Parent]
				last[s.Parent] = a
				if b.bar == nil || a.y != b.y || a.bar == b.bar || a.left == b.left {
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
	for _, s := range spans {
		bar := extents[s]
		var occupiedLeft, occupiedRight float64
		concurrent := false
		for _, other := range s.Parent.ChildrenArray {
			sibling := extents[other]
			if sibling == nil || other == s || other.TopLeft.Y+other.Height <= s.TopLeft.Y || s.TopLeft.Y+s.Height <= other.TopLeft.Y {
				continue
			}
			concurrent = true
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
		}
		if parent := extents[s.Parent]; parent != nil {
			x := d.spanShift[s] + spanWidth/2
			parent.left = max(parent.left, bar.left-x)
			parent.right = max(parent.right, bar.right+x)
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

// Notes stay on their lifeline unless their body would cover an activation.
func (d *diagram) placeNotes(roomLeft, roomRight []float64) {
	if len(d.spans) == 0 || len(d.events) == 0 && len(d.spanShift) == 0 {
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
	for _, note := range d.events {
		if !note.IsSequenceDiagramNote() || d.sharedNotes[note] != nil {
			continue
		}
		body := objectBounds(note)
		actor := d.owner[note]
		left, right := math.Inf(1), math.Inf(-1)
		var leftmost, rightmost *d2graph.Object
		overlap := false
		for _, span := range d.spans {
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

func activationWidth(s *d2graph.Object) float64 {
	w := spanWidth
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
		if it.waitRadius > 0 {
			// Keep the rule centered on the lifeline even inside an activation.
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
			right := d.rank[d.owner[other]] >= d.rank[d.owner[o]]
			point.X = o.TopLeft.X
			if right {
				point.X += o.Width
			}
		}
		if d.owner[e.Src] == d.owner[e.Dst] {
			x := math.Max(e.Route[0].X, e.Route[len(e.Route)-1].X) + selfTravel(e)
			e.Route[1].X = x
			e.Route[2].X = x
		}
		d.positionMessageLabel(it)
	}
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

// D2 target positions follow the route direction. Sequence positions follow
// the page: a return message's "top" must still be above its arrow.
func (d *diagram) positionMessageLabel(it *item) {
	e := it.edge
	position := messageLabelPosition(e)
	if e.Attributes.LabelPosition == nil && position == label.InsideMiddleCenter {
		e.LabelPercentage = nil
		if d.owner[e.Src] != d.owner[e.Dst] {
			position = d.separatorPosition(e)
		}
	}
	if it.captionShift != 0 {
		fraction := label.CENTER_LABEL_POSITION + it.captionShift/math.Abs(e.Route[1].X-e.Route[0].X)
		e.LabelPercentage = &fraction
		position = label.UnlockedTop
		if it.waitRadius > 0 {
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
		distance := fraction * (e.Route[1].X - e.Route[0].X)
		upward := e.Route[0].Y > e.Route[3].Y
		if bottomMessageLabel(position) != upward {
			distance = length - fraction*(e.Route[2].X-e.Route[3].X)
		}
		percentage := distance / length
		e.LabelPercentage = &percentage
		// The outside of both horizontal legs depends on the loop direction.
		position = label.UnlockedTop
		if upward {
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
func objectBounds(o *d2graph.Object) bounds {
	b := bounds{o.TopLeft.X, o.TopLeft.Y, o.TopLeft.X + o.Width, o.TopLeft.Y + o.Height}
	if o.IsSequenceDiagramCheckpoint() || o.SequenceNoteContinuation {
		return b // These objects have no separately painted label or icon.
	}
	margin, _ := o.Spacing()
	b.minX -= margin.Left
	b.minY -= margin.Top
	b.maxX += margin.Right
	b.maxY += margin.Bottom
	if o.HasLabel() && o.LabelPosition != nil {
		b.include(captionBounds(o, label.FromString(*o.LabelPosition)))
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
			SequenceRole:    "message",
			Route:           e.Route,
			StrokeWidth:     e.StrokeWidth(),
			LabelPosition:   *e.LabelPosition,
			LabelPercentage: .5,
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
		c := d2exporter.ToConnection(e, nil)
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
		for _, it := range d.timeline {
			if !d.inGroup(it, g) {
				continue
			}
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
		b.minX -= framePadding
		b.maxX += framePadding
		width := groupTitleWidth(g)
		if g.Sequence != nil && g.Sequence.Branched {
			for _, branch := range g.ChildrenArray {
				width = max(width, float64(branch.LabelDimensions.Width))
			}
		}
		d.fitFrameWidth(&b, first, last, width+2*framePadding, !dividers)
		g.Box = b.box()
		g.ZIndex = 2
		if g.Sequence != nil && g.Sequence.Branched {
			d.placeBranches(g, dividers)
		}
		d.positionFrameTitle(g)
	}
}

// Keep a long title or guard centered over its participants when possible.
// The frame may use empty space on either side, but must contain all of its
// contents and leave the next unrelated lifeline outside.
func (d *diagram) fitFrameWidth(b *bounds, first, last int, width float64, measure bool) {
	left, right := math.Inf(-1), math.Inf(1)
	if first <= last {
		if first > 0 {
			left = d.lanes[first-1].Center().X + framePadding
		}
		if last+1 < len(d.lanes) {
			right = d.lanes[last+1].Center().X - framePadding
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
		distance := d.lanes[first].Center().X - b.minX + framePadding
		d.laneGaps = append(d.laneGaps, laneConstraint{first - 1, first, distance})
	}
	if measure && b.maxX > right {
		distance := b.maxX - d.lanes[last].Center().X + framePadding
		d.laneGaps = append(d.laneGaps, laneConstraint{last, last + 1, distance})
	}
}

// Center a plain title on the top rule. Keep the existing title row so the
// first message, branch guards and enclosing frames stay put. A title tab
// can cover an activation, but an unfilled title needs a clear run of rule.
func (d *diagram) positionFrameTitle(g *d2graph.Object) {
	if !g.HasLabel() || g.Attributes.LabelPosition != nil || g.LabelFill != nil || g.Language != "" ||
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
	w, h := groupTitleWidth(g), float64(g.LabelDimensions.Height)
	radius := gap(g.Style.BorderRadius, d2target.SequenceFrameRadius)
	const pad = d2target.SequenceTitlePadding
	if w+2*(radius+pad+label.PADDING) > g.Width {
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
func (d *diagram) placeBranches(frame *d2graph.Object, dividers bool) {
	branches := append([]*d2graph.Object(nil), frame.ChildrenArray...)
	sort.SliceStable(branches, func(i, j int) bool {
		return d.frameTop[branches[i]] < d.frameTop[branches[j]]
	})
	if len(branches) == 0 {
		return
	}
	var widest float64
	for _, branch := range branches {
		widest = math.Max(widest, float64(branch.LabelDimensions.Width))
	}
	left := d.guardLeft(frame, widest)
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
		branch.Box = geo.NewBox(geo.NewPoint(left-label.PADDING, y), float64(branch.LabelDimensions.Width)+2*label.PADDING, float64(branch.LabelDimensions.Height)+2*label.PADDING)
		branch.ZIndex = 3
	}
}

// Align guards in the first clear space in the frame. If a long guard
// cannot fit beside the first lifeline, keep the frame's left inset and
// let the caption backdrop clear the crossing without widening the lanes.
func (d *diagram) guardLeft(frame *d2graph.Object, width float64) float64 {
	left := frame.TopLeft.X + framePadding
	right := frame.TopLeft.X + frame.Width - framePadding
	var first *d2graph.Object
	for _, actor := range d.actors {
		x := actor.Center().X
		if x < frame.TopLeft.X || x > right {
			continue
		}
		if first != nil {
			right = x - framePadding
			break
		}
		first = actor
	}
	if first == nil || left+width+label.PADDING <= first.Center().X {
		return left
	}
	after := first.Center().X
	for _, bar := range d.spans {
		if d.owner[bar] == first && bar.TopLeft.Y < frame.TopLeft.Y+frame.Height && bar.TopLeft.Y+bar.Height > frame.TopLeft.Y {
			after = math.Max(after, bar.TopLeft.X+bar.Width)
		}
	}
	if after+framePadding+width <= right {
		return after + framePadding
	}
	return left
}

func containsObject(list []*d2graph.Object, o *d2graph.Object) bool {
	for _, v := range list {
		if o == v {
			return true
		}
	}
	return false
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
			header.TopLeft.Y = it.y - header.Height/2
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

func (d *diagram) finishActors() {
	end := 0.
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
	mirrored := d.graph.Root.Sequence != nil && d.graph.Root.Sequence.Mirrored
	mirrorHeight := 0.
	if mirrored {
		for _, a := range d.actors {
			if d.lifetimes[a].delete == nil {
				m, _ := a.Spacing()
				mirrorHeight = max(mirrorHeight, a.Height+m.Top+m.Bottom)
			}
		}
	}
	for _, a := range d.actors {
		b := objectBounds(a)
		x := a.Center().X
		lineEnd := end
		if stop := d.lifetimes[a].delete; stop != nil {
			lineEnd = stop.TopLeft.Y
		} else if mirrored {
			clone := d.repeatActor(a, "mirror")
			margin, _ := clone.Spacing()
			lineEnd += (mirrorHeight - margin.Top - margin.Bottom - clone.Height) / 2
			clone.TopLeft.Y = lineEnd + margin.Top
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
				body := objectBounds(o)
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

func (d *diagram) placeActorGroups() {
	for _, group := range d.actorGroups {
		g := group.node
		if len(g.ChildrenArray) == 0 {
			g.ZIndex = 0
			continue
		}
		b := emptyBounds()
		for _, o := range d.graph.Objects {
			if o != g && o.IsDescendantOf(g) {
				b.include(objectBounds(o))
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
		b.minY = math.Min(b.minY, d.headerBottom) - groupTitleHeight(g)
		b.maxY += framePadding
		g.Box = b.box()
		g.ZIndex = 0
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
	title := 0.
	if d.graph.Root.HasLabel() {
		title = float64(d.graph.Root.LabelDimensions.Height) + padding
	}
	dx, dy := padding-b.minX, padding+title-b.minY
	for _, o := range d.graph.Objects {
		if o != d.graph.Root {
			o.TopLeft.X += dx
			o.TopLeft.Y += dy
		}
	}
	for _, e := range d.graph.Edges {
		e.Move(dx, dy)
	}
	w := math.Max(b.maxX-b.minX+padding*2, float64(d.graph.Root.LabelDimensions.Width)+padding*2)
	h := b.maxY - b.minY + padding*2 + title
	d.graph.Root.Box = geo.NewBox(geo.NewPoint(0, 0), w, h)
	setPosition(&d.graph.Root.LabelPosition, label.InsideTopCenter)
}
