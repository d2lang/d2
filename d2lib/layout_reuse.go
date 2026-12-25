package d2lib

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// LayoutCache stores up to four recent TALA layouts for a single-board
// editing session, including geometry for quick undo and redo. Its zero
// value is ready for use. Discard it when the layout settings change.
// It is safe for concurrent use and must not be copied after first use.
type LayoutCache struct {
	last atomic.Pointer[layoutHistory]
}

// Every published history is immutable. Only the small array of pointers
// is copied on insertion or undo. Replaying the first entry writes nothing.
type layoutHistory [4]*editorLayout

type editorLayout struct {
	*layoutGeometry
	// TALA may fuse step transitions, retaining a subsequence of the
	// input edges in order. Save only indices into the measured input.
	kept []int
}

func (entry *editorLayout) replay(g *d2graph.Graph, sig layoutInputSignature) bool {
	if entry == nil || entry.signature != sig {
		return false
	}
	if entry.kept == nil {
		return entry.apply(g, sig, "")
	}
	// The exact signature includes the number, order and IDs of all edges
	// before fusion. Always take edges from this revision to preserve its
	// styling and references back into the current source.
	all := g.Edges
	var retained []*d2graph.Edge
	for _, i := range entry.kept {
		retained = append(retained, all[i])
	}
	g.Edges = retained
	if entry.apply(g, sig, "") {
		return true
	}
	g.Edges = all
	return false
}

func (cache *LayoutCache) remember(g *d2graph.Graph, sig layoutInputSignature, input []*d2graph.Edge) {
	geometry := new(editorLayout)
	if len(input) != len(g.Edges) {
		geometry.kept = make([]int, 0, len(g.Edges))
		j := 0
		for i, edge := range input {
			if j < len(g.Edges) && edge == g.Edges[j] {
				geometry.kept = append(geometry.kept, i)
				j++
			}
		}
		if j != len(g.Edges) {
			return
		}
	}
	geometry.layoutGeometry = captureLayoutGeometry(g, sig, false, nil)
	next := &layoutHistory{geometry}
	for {
		prev := cache.last.Load()
		if prev != nil {
			for _, entry := range prev {
				if entry != nil && entry.signature == geometry.signature {
					return
				}
			}
			copy(next[1:], prev[:])
		}
		if cache.last.CompareAndSwap(prev, next) {
			return
		}
	}
}

// Except for port boards, cache only the core layout. LayoutNested still positions
// detached near objects on each edit. Other nested layouts use extra
// constraints that are not represented in the measured graph.
func (cache *LayoutCache) wrap(root *d2graph.Graph, layout d2graph.LayoutGraph) d2graph.LayoutGraph {
	return func(ctx context.Context, g *d2graph.Graph) error {
		hints := nestedhints.LayoutHintsFromContext(ctx, g)
		if g != root || ctx.Err() != nil || (hints != nil && !hints.OnlyDetachedNears) || (!g.IsWholeLayout() && hints == nil) {
			return layout(ctx, g)
		}
		sig, ok, err := layoutSignature(g, "tala", false, true)
		if err != nil || !ok {
			return layout(ctx, g)
		}
		if recent := cache.last.Load(); recent != nil {
			for i, entry := range recent {
				if entry.replay(g, sig) {
					// Keep the layout the editor just returned to. Never
					// replace a newer history published by a concurrent edit.
					if i > 0 && ctx.Err() == nil {
						next := *recent
						copy(next[1:i+1], recent[:i])
						next[0] = entry
						cache.last.CompareAndSwap(recent, &next)
					}
					return ctx.Err()
				}
			}
		}
		inputEdges := g.Edges
		if err := layout(ctx, g); err != nil {
			return err
		}
		if ctx.Err() == nil {
			cache.remember(g, sig, inputEdges)
		}
		return ctx.Err()
	}
}

// layoutInputSignature is an exact, length-delimited encoding of the graph
// fields consumed by D2's layout pipeline. It is captured after theme and text
// dimensions have been applied, but before layout mutates geometry.
//
// Measured dimensions capture most text styling. Render-only metadata
// stays out of the key unless a layout uses it, as TALA does when deciding
// whether an edge may cross a transparent shape.
type layoutInputSignature string

type layoutSignatureBuilder struct {
	bytes.Buffer
	scratch [8]byte
}

type talaSignatureFlags struct {
	enabled     bool
	noEdges     bool
	anyPinned   bool
	hasSelfLoop bool
	plainStyles bool                  // a pass may ask whether shapes and wires are unstyled
	visibility  *talapaint.Visibility // non-nil for edits on an unprojected core graph
}

func talaEdgeStyleKey(s d2graph.Style) string {
	normNum := func(sc *d2graph.Scalar, fallback float64) string {
		if sc == nil {
			return strconv.FormatFloat(fallback, 'g', -1, 64)
		}
		if v, err := strconv.ParseFloat(sc.Value, 64); err == nil {
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
		return "raw:" + sc.Value
	}
	optStr := func(sc *d2graph.Scalar) string {
		if sc == nil {
			return ""
		}
		return "v:" + sc.Value
	}
	return normNum(s.Opacity, 1) + "\x00" +
		normNum(s.StrokeWidth, 1.5) + "\x00" +
		optStr(s.Stroke) + "\x00" +
		optStr(s.StrokeDash) + "\x00" +
		optStr(s.Animated)
}

func newLayoutInputSignature(g *d2graph.Graph, engine string, ignoreEndpointLabels bool) (layoutInputSignature, bool, error) {
	return layoutSignature(g, engine, ignoreEndpointLabels, false)
}

func layoutSignature(g *d2graph.Graph, engine string, ignoreEndpointLabels, revision bool) (layoutInputSignature, bool, error) {
	engine = strings.ToLower(engine)
	reusable, projected := layoutReuseSupport(g, engine, revision)
	if !reusable {
		return "", false, nil
	}

	// Port and cycle projections lay wires in graph order and only keep the first
	// constraint between two owners. A union signature sorts edges and
	// ignores endpoint labels, so use exact signatures only on these boards.
	if projected && ignoreEndpointLabels {
		return "", false, nil
	}
	talaFlags := talaSignatureFlags{
		enabled:     engine == "tala",
		noEdges:     len(g.Edges) == 0,
		plainStyles: projected,
	}
	if talaFlags.enabled {
		// Beyond pins and self-loops, only endpoint captions, fused steps and the
		// smaller graphs of a port or cycle projection compare plain styles.
		for _, obj := range g.Objects {
			if obj.Left != nil || obj.Top != nil {
				talaFlags.anyPinned = true
			}
			if strings.EqualFold(obj.Shape.Value, d2target.ShapeStep) {
				talaFlags.plainStyles = true
			}
		}
		for _, edge := range g.Edges {
			if edge.Src == edge.Dst {
				talaFlags.hasSelfLoop = true
			}
			for _, end := range [...]*d2graph.Attributes{edge.SrcArrowhead, edge.DstArrowhead} {
				if end != nil && end.Label.Value != "" {
					talaFlags.plainStyles = true
				}
			}
		}
		if ignoreEndpointLabels || talaFlags.noEdges {
			talaFlags.plainStyles = false
		}
	}

	b := &layoutSignatureBuilder{}
	b.writeString(engine)
	b.writeBool(ignoreEndpointLabels)
	b.writeInt(g.RootLevel)
	if revision {
		b.writeBool(g.IsPartialLayout)
		_, hasSeeds := g.Data["tala-seeds"]
		b.writeBool(hasSeeds)
		// TALA skips some passes on the samples of a transition.
		b.writeBool(g.Parent != nil && slices.Contains(g.Parent.TweenFrames, g))
		// Port and cycle boards are measured before projection. Use the same
		// body and ancestor checks as exact board replay in that case.
		if !projected {
			talaFlags.visibility = talapaint.New(g)
		}
	}
	if talaFlags.enabled {
		if err := b.writeJSON(g.Data["tala-seeds"]); err != nil {
			return "", false, err
		}
		if g.Theme != nil {
			r := g.Theme.SpecialRules
			b.writeBool(r.Mono)
			b.writeBool(r.NoCornerRadius)
			b.writeBool(r.OuterContainerDoubleBorder)
			b.writeBool(r.ContainerDots)
			b.writeBool(r.CapsLock)
			b.writeBool(r.C4)
			b.writeBool(r.AllPaper)
		} else {
			for range 7 {
				b.writeBool(false)
			}
		}
	}
	if err := b.writeObject(g.Root, talaFlags, ignoreEndpointLabels); err != nil {
		return "", false, err
	}
	b.writeInt(len(g.Objects))
	for _, obj := range g.Objects {
		if err := b.writeObject(obj, talaFlags, ignoreEndpointLabels); err != nil {
			return "", false, err
		}
	}
	edges := g.Edges
	if ignoreEndpointLabels && len(edges) > 1 {
		edges = slices.Clone(edges)
		xsort.Func(edges, func(a, b *d2graph.Edge) int {
			return cmp.Compare(a.AbsID(), b.AbsID())
		})
	}
	var edgeStyleClasses map[string]int
	if talaFlags.enabled && len(edges) > 0 {
		edgeStyleClasses = make(map[string]int, 4)
	}
	// To keep a self-loop label off the bends, ELK inspects the rounded
	// paths of the loop and all neighboring wires.
	elkLoop := engine == "elk" && slices.ContainsFunc(edges, func(e *d2graph.Edge) bool {
		return e.Src == e.Dst && e.Label.Value != ""
	})
	b.writeBool(elkLoop)
	b.writeInt(len(edges))
	for _, edge := range edges {
		// Equal-size captions can change which TALA tracks are shared.
		if revision {
			b.writeString(edge.Label.Value)
			b.writeBool(edge.Annotation != nil)
			b.writeBool(edge.Style == (d2graph.Style{}))
			b.writeBool(edge.Style == (d2graph.Style{StrokeWidth: edge.Style.StrokeWidth}))
		}
		styleClass := 0
		if edgeStyleClasses != nil {
			key := talaEdgeStyleKey(edge.Style)
			var ok bool
			if styleClass, ok = edgeStyleClasses[key]; !ok {
				styleClass = len(edgeStyleClasses)
				edgeStyleClasses[key] = styleClass
			}
		}
		// Port captions account for the stroke of every routed edge, even
		// when the placement engine itself ignores it.
		if (projected || elkLoop) && !talaFlags.enabled {
			b.writeFloat(edge.StrokeWidth())
		}
		if elkLoop {
			b.writeOptionalScalar(edge.Style.BorderRadius)
		}
		if err := b.writeEdge(edge, talaFlags, ignoreEndpointLabels, styleClass); err != nil {
			return "", false, err
		}
	}
	return layoutInputSignature(b.String()), true, nil
}

// Sequence diagrams, grids and constant-near layouts can rewrite graph
// topology. Only editor revisions also record which step transitions were
// fused and can replay those changes.
func layoutReuseSupport(g *d2graph.Graph, engine string, revision bool) (reusable, projected bool) {
	// The built-in Dagre, ELK, and TALA adapters consume the geometry inputs
	// encoded below. Custom layout functions receive the whole graph and may
	// choose to make render-only styling affect geometry, so they remain
	// opt-out by default until the layout API exposes an explicit capability.
	var tala, hasSteps bool
	switch engine {
	case "dagre", "elk":
	case "tala":
		tala = true
	default:
		return false, false
	}
	objects := make([]*d2graph.Object, 0, len(g.Objects)+1)
	objects = append(objects, g.Root)
	objects = append(objects, g.Objects...)
	for _, obj := range objects {
		projected = projected || obj.Port != nil || obj.IsCycle()
		if obj.IsSequenceDiagram() || obj.IsGridDiagram() || obj.IsConstantNear() {
			return false, false
		}
		hasSteps = hasSteps || (tala && strings.EqualFold(obj.Shape.Value, d2target.ShapeStep))
	}
	// Only the core layout can replay fusion of step transitions. Port
	// and cycle projection creates temporary edges inside a different graph.
	if hasSteps && (!revision || projected) {
		return false, false
	}
	return true, projected
}

func isZeroOpacityScalar(s *d2graph.Scalar) bool {
	if s == nil {
		return false
	}
	v, err := strconv.ParseFloat(s.Value, 64)
	return err == nil && (v == 0 || v+s.TweenOffset <= 0)
}

func isDefaultOpacityOne(s *d2graph.Scalar) bool {
	if s == nil {
		return true
	}
	if s.TweenOffset != 0 {
		return false
	}
	v, err := strconv.ParseFloat(s.Value, 64)
	return err == nil && v == 1
}

func isTransparentStrokeScalar(s *d2graph.Scalar) bool {
	return s != nil && strings.EqualFold(s.Value, "transparent")
}

func (b *layoutSignatureBuilder) writeObject(obj *d2graph.Object, tala talaSignatureFlags, ignoreEndpointLabels bool) error {
	b.writeString(obj.AbsID())
	if obj.Parent == nil {
		b.writeOptionalString(nil)
	} else {
		parentID := obj.Parent.AbsID()
		b.writeOptionalString(&parentID)
	}
	b.writeInt(len(obj.ChildrenArray))
	for _, child := range obj.ChildrenArray {
		b.writeString(child.AbsID())
	}
	b.writeInt(len(obj.Children))
	b.writeBool(obj.IsContainer())
	b.writeBox(obj.Box)
	b.writeOptionalString(obj.LabelPosition)
	b.writeOptionalString(obj.IconPosition)
	b.writeOptionalFloat(obj.ContentAspectRatio)
	b.writeBool(obj.HasLabel())
	b.writeBool(obj.HasIcon())
	b.writeBool(obj.Icon != nil)
	b.writeBool(obj.Is3D())
	b.writeBool(obj.IsMultiple())

	// Ports are removed before placement. The shared pass uses their
	// measured captions and options, independently of paint and engine.
	b.writeBool(obj.Port != nil)
	if obj.Port != nil {
		b.writeString(obj.Port.Side)
		b.writeString(obj.Port.Marker)
	} else if tala.enabled {
		b.writeInt(obj.ZIndex)
		b.writeBool(obj.Style.FontSize == nil || obj.HasLayoutFontSize())
		b.writeInt(obj.Text().FontSize)
		b.writeString(obj.Label.Value)
		b.writeBool(obj.Link != nil)
		b.writeBool(obj.Link != nil && obj.Link.Value != "")
		b.writeBool(obj.Tooltip != nil)
		b.writeBool(obj.Tooltip != nil && obj.Tooltip.Value != "")
		b.writeOptionalScalar(obj.Attributes.TooltipPosition)
		if tala.noEdges || tala.anyPinned || tala.hasSelfLoop || tala.plainStyles {
			// Only the passes for these boards ask whether a shape has a class.
			b.writeBool(len(obj.Classes) > 0)
		}
		b.writeBool(obj.IconStyle != (d2graph.Style{}))
		b.writeOptionalScalar(obj.Style.StrokeWidth)
		b.writeOptionalScalar(obj.Style.BorderRadius)
		b.writeOptionalScalar(obj.Style.DoubleBorder)
		b.writeOptionalScalar(obj.Style.Shadow)
		b.writeBool(isZeroOpacityScalar(obj.Style.Opacity))
		b.writeBool(isDefaultOpacityOne(obj.Style.Opacity))
		// Use the adapter's actual decisions. An empty caption can
		// denote a spacer, and a transparent step may keep its edge.
		// Recoloring a visible body need not invalidate either.
		if v := tala.visibility; v != nil {
			b.writeBool(obj.Annotation != nil)
			b.writeBool(obj.LabelFill != nil)
			b.writeBool(obj.Style == (d2graph.Style{FontSize: obj.Style.FontSize, Fill: obj.Style.Fill, Opacity: obj.Style.Opacity}))
			b.writeBool(obj.Style.Opacity != nil && obj.Style.Opacity.TweenOffset != 0)
			b.writeBool(v.Spacer(obj))
			step := strings.EqualFold(obj.Shape.Value, d2target.ShapeStep)
			b.writeBool(step)
			if step {
				covers, unpainted := v.Step(obj)
				b.writeBool(covers)
				b.writeBool(unpainted)
			}
		} else {
			b.writeTALABody(obj)
		}
		if tala.noEdges || tala.anyPinned || tala.hasSelfLoop {
			b.writeBool(obj.Style == (d2graph.Style{FontSize: obj.Style.FontSize}))
		}
		if tala.plainStyles {
			b.writeBool(obj.Style == (d2graph.Style{FontSize: obj.Style.FontSize, StrokeWidth: obj.Style.StrokeWidth}))
		}
	}

	if err := b.writeJSON(obj.Class); err != nil {
		return err
	}
	if err := b.writeJSON(obj.SQLTable); err != nil {
		return err
	}
	b.writeAttributes(&obj.Attributes)
	return nil
}

// TALA can route through an unpainted shape or one camouflaged against
// its background. Port projection can turn containers into leaves, omit
// connections and shorten the ancestor chain, so record the matching
// ancestor and pattern inputs before projection rather than assuming which
// shapes are spacers. Ordinary palette changes keep the same signature.
func (b *layoutSignatureBuilder) writeTALABody(obj *d2graph.Object) {
	var clear bool
	var background *d2graph.Object
	if obj.Parent != nil && talapaint.BodyOnly(obj) {
		_, high := talapaint.AlphaRange(obj.Style.Fill)
		clear = high == 0 && talapaint.InvisibleOutline(obj)
		background = talapaint.MatchingBackground(obj)
	}
	b.writeBool(clear)
	b.writeBool(background != nil)
	if clear || background != nil {
		b.writeOptionalScalar(obj.Style.FillPattern)
	}
	if background != nil {
		b.writeInt(int(obj.Level() - background.Level()))
		b.writeOptionalScalar(obj.Style.Opacity)
		b.writeOptionalScalar(background.Style.Opacity)
		for p := obj.Parent; ; p = p.Parent {
			b.writeOptionalScalar(p.Style.FillPattern)
			if p == background {
				break
			}
		}
	}
}

func (b *layoutSignatureBuilder) writeEdge(edge *d2graph.Edge, tala talaSignatureFlags, ignoreEndpointLabels bool, styleClass int) error {
	b.writeString(edge.AbsID())
	b.writeString(edge.Src.AbsID())
	b.writeString(edge.Dst.AbsID())
	b.writeInt(edge.Index)
	b.writeOptionalInt(edge.SrcTableColumnIndex)
	b.writeOptionalInt(edge.DstTableColumnIndex)
	b.writeBool(edge.SrcArrow)
	b.writeBool(edge.DstArrow)
	b.writeBool(edge.IsCurve)
	b.writePoints(edge.Route)
	b.writeOptionalString(edge.LabelPosition)
	b.writeOptionalFloat(edge.LabelPercentage)
	b.writeInt(edge.Text().FontSize)
	b.writeAttributes(&edge.Attributes)
	var icon d2target.Connection
	edge.ExportIcon(&icon)
	// The static gutter and the clearance around a traveling icon both affect
	// label placement. Changing the departure rate alone keeps the same layout.
	b.writeBool(icon.HasStaticIcon())
	if icon.HasStaticIcon() {
		b.writeInt(icon.IconSize())
	}
	footprint := icon.MovingIconFootprint()
	b.writeInt(int(footprint))
	if footprint != 0 && edge.Label.Value != "" {
		srcWidth, dstWidth := edge.EndpointStrokeWidths()
		b.writeFloat(srcWidth)
		b.writeFloat(dstWidth)
		b.writeOptionalScalar(edge.Style.BorderRadius)
		b.writeOptionalScalar(edge.Style.StrokeWidth)
	}

	if tala.enabled {
		b.writeInt(edge.ZIndex)
		b.writeInt(styleClass)
		// Hierarchy tracks compare captions, even at equal text widths.
		// Route cleanup also treats animated edges differently.
		b.writeString(edge.Label.Value)
		b.writeBool(edge.Style.Animated != nil)
		b.writeBool(edge.Tooltip != nil)
		b.writeBool(edge.Link != nil)
		b.writeBool(len(edge.Classes) > 0)
		b.writeBool(edge.Style.Fill != nil && edge.Style.Fill.Value != "")
		b.writeOptionalScalar(edge.Style.StrokeWidth)
		b.writeOptionalScalar(edge.Style.BorderRadius)
		b.writeOptionalScalar(edge.Style.Shadow)
		b.writeBool(isZeroOpacityScalar(edge.Style.Opacity))
		b.writeBool(isDefaultOpacityOne(edge.Style.Opacity))
		b.writeBool(isTransparentStrokeScalar(edge.Style.Stroke))
		if tala.anyPinned || tala.hasSelfLoop {
			b.writeBool(edge.Style == (d2graph.Style{}))
		}
		if tala.plainStyles {
			b.writeBool(edge.Style == (d2graph.Style{FontSize: edge.Style.FontSize, StrokeWidth: edge.Style.StrokeWidth}))
		}
	}

	if ignoreEndpointLabels {
		srcArrow, dstArrow := edge.Arrowheads()
		b.writeString(string(srcArrow))
		b.writeString(string(dstArrow))
	} else {
		for _, attrs := range [2]*d2graph.Attributes{edge.SrcArrowhead, edge.DstArrowhead} {
			b.writeBool(attrs != nil)
			if attrs != nil {
				b.writeAttributes(attrs)
				b.writeOptionalScalar(attrs.Style.Filled)
				if tala.enabled {
					b.writeString(attrs.Label.Value)
					b.writeBool(attrs.Style == (d2graph.Style{FontSize: attrs.Style.FontSize, StrokeWidth: attrs.Style.StrokeWidth}))
				}
			}
		}
	}
	return nil
}

func (b *layoutSignatureBuilder) writeAttributes(attrs *d2graph.Attributes) {
	b.writeBool(attrs.Label.Value != "")
	b.writeInt(attrs.LabelDimensions.Width)
	b.writeInt(attrs.LabelDimensions.Height)
	b.writeString(attrs.Shape.Value)
	b.writeOptionalScalar(attrs.Layout)
	b.writeBool(attrs.Hierarchy != nil && !attrs.Hierarchy.Orthogonal)
	if attrs.Cycle != nil {
		b.writeString(attrs.Cycle.Center)
		b.writeString(attrs.Cycle.Start)
	}
	b.writeString(attrs.Direction.Value)
	b.writeStrings(attrs.Constraint)
	b.writeString(attrs.Language)
	b.writeOptionalScalar(attrs.WidthAttr)
	b.writeOptionalScalar(attrs.HeightAttr)
	b.writeOptionalScalar(attrs.Top)
	b.writeOptionalScalar(attrs.Left)
	b.writeOptionalScalar(attrs.GridRows)
	b.writeOptionalScalar(attrs.GridColumns)
	b.writeBool(attrs.GridRowsFirst != nil && *attrs.GridRowsFirst)
	b.writeBool(attrs.GridSizing != nil)
	if s := attrs.GridSizing; s != nil {
		b.writeOptionalInt(s.Padding)
		b.writeBool(s.FitWidth)
		b.writeBool(s.FitHeight)
		for _, tracks := range []d2graph.GridTracks{s.Widths, s.Heights} {
			b.writeInt(len(tracks))
			for _, share := range tracks {
				b.writeInt(share)
			}
		}
	}
	b.writeOptionalScalar(attrs.GridGap)
	b.writeOptionalScalar(attrs.VerticalGap)
	b.writeOptionalScalar(attrs.HorizontalGap)
	b.writeOptionalScalar(attrs.LabelPosition)
	b.writeOptionalScalar(attrs.IconPosition)

	if attrs.NearKey == nil {
		b.writeBool(false)
	} else {
		b.writeBool(true)
		b.writeStrings(d2graph.Key(attrs.NearKey))
	}
}

func (b *layoutSignatureBuilder) writeJSON(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	b.writeBytes(encoded)
	return nil
}

func (b *layoutSignatureBuilder) writeBytes(value []byte) {
	b.writeUint64(uint64(len(value)))
	_, _ = b.Write(value)
}

func (b *layoutSignatureBuilder) writeString(value string) {
	b.writeBytes([]byte(value))
}

func (b *layoutSignatureBuilder) writeStrings(values []string) {
	b.writeInt(len(values))
	for _, value := range values {
		b.writeString(value)
	}
}

func (b *layoutSignatureBuilder) writeBool(value bool) {
	if value {
		_ = b.WriteByte(1)
	} else {
		_ = b.WriteByte(0)
	}
}

func (b *layoutSignatureBuilder) writeInt(value int) {
	b.writeUint64(uint64(value))
}

func (b *layoutSignatureBuilder) writeUint64(value uint64) {
	binary.LittleEndian.PutUint64(b.scratch[:], value)
	_, _ = b.Write(b.scratch[:])
}

func (b *layoutSignatureBuilder) writeFloat(value float64) {
	b.writeUint64(math.Float64bits(value))
}

func (b *layoutSignatureBuilder) writeOptionalFloat(value *float64) {
	b.writeBool(value != nil)
	if value != nil {
		b.writeFloat(*value)
	}
}

func (b *layoutSignatureBuilder) writeOptionalInt(value *int) {
	b.writeBool(value != nil)
	if value != nil {
		b.writeInt(*value)
	}
}

func (b *layoutSignatureBuilder) writeOptionalString(value *string) {
	b.writeBool(value != nil)
	if value != nil {
		b.writeString(*value)
	}
}

func (b *layoutSignatureBuilder) writeOptionalScalar(value *d2graph.Scalar) {
	b.writeBool(value != nil)
	if value != nil {
		b.writeString(value.Value)
		b.writeFloat(value.TweenOffset)
		b.writeBool(value.TweenedPin)
	}
}

func (b *layoutSignatureBuilder) writeBox(box *geo.Box) {
	b.writeBool(box != nil)
	if box == nil {
		return
	}
	b.writePoint(box.TopLeft)
	b.writeFloat(box.Width)
	b.writeFloat(box.Height)
}

func (b *layoutSignatureBuilder) writePoint(point *geo.Point) {
	b.writeBool(point != nil)
	if point != nil {
		b.writeFloat(point.X)
		b.writeFloat(point.Y)
	}
}

func (b *layoutSignatureBuilder) writePoints(points []*geo.Point) {
	b.writeBool(points != nil)
	if points == nil {
		return
	}
	b.writeInt(len(points))
	for _, point := range points {
		b.writePoint(point)
	}
}

type endpointLabelBounds struct {
	maxSrcW, maxSrcH int
	maxDstW, maxDstH int
}

type layoutGeometry struct {
	signature            layoutInputSignature
	ignoreEndpointLabels bool
	root                 objectGeometry
	objects              map[string]objectGeometry
	edges                map[string]edgeGeometry
}

type objectGeometry struct {
	box                *geo.Box
	contentAspectRatio *float64
	motionOffset       *geo.Point
	labelPosition      *string
	labelDimensions    d2target.TextDimensions
	iconPosition       *string
	layoutFontSize     *string
}

type edgeGeometry struct {
	srcEdgePosition    float64
	dstEdgePosition    float64
	route              []*geo.Point
	labelPosition      *string
	labelPercentage    *float64
	labelDimensions    d2target.TextDimensions
	reserved           endpointLabelBounds
	isCurve            bool
	flipEndpointLabels bool
}

func captureLayoutGeometry(g *d2graph.Graph, signature layoutInputSignature, ignoreEndpointLabels bool, reserved []endpointLabelBounds) *layoutGeometry {
	geometry := &layoutGeometry{
		signature:            signature,
		ignoreEndpointLabels: ignoreEndpointLabels,
		root:                 captureObjectGeometry(g.Root),
		objects:              make(map[string]objectGeometry, len(g.Objects)),
		edges:                make(map[string]edgeGeometry, len(g.Edges)),
	}
	for _, obj := range g.Objects {
		geometry.objects[obj.AbsID()] = captureObjectGeometry(obj)
	}
	for i, edge := range g.Edges {
		eg := captureEdgeGeometry(edge)
		if i < len(reserved) {
			eg.reserved = reserved[i]
		}
		geometry.edges[edge.AbsID()] = eg
	}
	return geometry
}

func captureObjectGeometry(obj *d2graph.Object) objectGeometry {
	var layoutFontSize *string
	if obj.HasLayoutFontSize() && obj.Style.FontSize != nil {
		v := obj.Style.FontSize.Value
		layoutFontSize = &v
	}
	return objectGeometry{
		box:                copyBox(obj.Box),
		contentAspectRatio: copyFloat(obj.ContentAspectRatio),
		motionOffset:       copyPoint(obj.MotionOffset),
		labelPosition:      copyString(obj.LabelPosition),
		labelDimensions:    obj.LabelDimensions,
		iconPosition:       copyString(obj.IconPosition),
		layoutFontSize:     layoutFontSize,
	}
}

func captureEdgeGeometry(edge *d2graph.Edge) edgeGeometry {
	return edgeGeometry{
		srcEdgePosition:    edge.SrcEdgePosition,
		dstEdgePosition:    edge.DstEdgePosition,
		route:              copyPoints(edge.Route),
		labelPosition:      copyString(edge.LabelPosition),
		labelPercentage:    copyFloat(edge.LabelPercentage),
		labelDimensions:    edge.LabelDimensions,
		isCurve:            edge.IsCurve,
		flipEndpointLabels: edge.FlipEndpointLabels,
	}
}

func endpointLabelDims(attrs *d2graph.Attributes) (string, int, int) {
	if attrs == nil || attrs.Label.Value == "" {
		return "", 0, 0
	}
	return attrs.Label.Value, attrs.LabelDimensions.Width, attrs.LabelDimensions.Height
}

// apply replays only geometry and layout-selected label/icon placement. Every
// structural key must be present, and union-reserved reuse also verifies that
// every edge's actual endpoint labels fit within the reserved bounds.
func (geometry *layoutGeometry) apply(g *d2graph.Graph, exactSignature, unionSignature layoutInputSignature) bool {
	if geometry == nil || len(geometry.objects) != len(g.Objects) || len(geometry.edges) != len(g.Edges) {
		return false
	}
	wantSignature := exactSignature
	if geometry.ignoreEndpointLabels {
		wantSignature = unionSignature
	}
	if geometry.signature != wantSignature {
		return false
	}
	for _, obj := range g.Objects {
		if _, ok := geometry.objects[obj.AbsID()]; !ok {
			return false
		}
	}
	for _, edge := range g.Edges {
		eg, ok := geometry.edges[edge.AbsID()]
		if !ok {
			return false
		}
		if geometry.ignoreEndpointLabels {
			_, srcW, srcH := endpointLabelDims(edge.SrcArrowhead)
			_, dstW, dstH := endpointLabelDims(edge.DstArrowhead)
			if srcW > eg.reserved.maxSrcW || srcH > eg.reserved.maxSrcH || dstW > eg.reserved.maxDstW || dstH > eg.reserved.maxDstH {
				return false
			}
		}
	}

	applyObjectGeometry(g.Root, geometry.root)
	for _, obj := range g.Objects {
		applyObjectGeometry(obj, geometry.objects[obj.AbsID()])
	}
	for _, edge := range g.Edges {
		applyEdgeGeometry(edge, geometry.edges[edge.AbsID()])
	}
	return true
}

func applyObjectGeometry(obj *d2graph.Object, geometry objectGeometry) {
	obj.Box = copyBox(geometry.box)
	obj.ContentAspectRatio = copyFloat(geometry.contentAspectRatio)
	obj.MotionOffset = copyPoint(geometry.motionOffset)
	obj.LabelPosition = copyString(geometry.labelPosition)
	obj.LabelDimensions = geometry.labelDimensions
	obj.IconPosition = copyString(geometry.iconPosition)
	if geometry.layoutFontSize != nil {
		obj.Style.FontSize = &d2graph.Scalar{Value: *geometry.layoutFontSize}
		obj.MarkLayoutFontSize()
	}
}

func applyEdgeGeometry(edge *d2graph.Edge, geometry edgeGeometry) {
	edge.SrcEdgePosition = geometry.srcEdgePosition
	edge.DstEdgePosition = geometry.dstEdgePosition
	edge.Route = copyPoints(geometry.route)
	edge.LabelPosition = copyString(geometry.labelPosition)
	edge.LabelPercentage = copyFloat(geometry.labelPercentage)
	edge.LabelDimensions = geometry.labelDimensions
	edge.IsCurve = geometry.isCurve
	edge.FlipEndpointLabels = geometry.flipEndpointLabels
}

type endpointLabelReservationEntry struct {
	edge    *d2graph.Edge
	origSrc *d2graph.Attributes
	origDst *d2graph.Attributes
}

type endpointLabelReservation struct {
	entries []endpointLabelReservationEntry
}

func (r *endpointLabelReservation) restore() {
	if r == nil {
		return
	}
	for _, entry := range r.entries {
		entry.edge.SrcArrowhead = entry.origSrc
		entry.edge.DstArrowhead = entry.origDst
	}
}

// reserveUnionEndpointLabels inspects reachable steps, tween samples, and
// scenarios that share g's endpoint-label-agnostic layout signature. When at
// least one edge actually varies its endpoint labels across peers, it
// temporarily reserves the union maximum endpoint label dimensions on g so a
// single layout produces stable boxes and routes across the entire sequence
// with zero layout jumps.
func reserveUnionEndpointLabels(
	ctx context.Context,
	g *d2graph.Graph,
	peerSteps []*d2graph.Graph,
	engine string,
	unionSig layoutInputSignature,
	prepare func(*d2graph.Graph) error,
) (*endpointLabelReservation, []endpointLabelBounds, bool, error) {
	if len(g.Steps) == 0 && len(peerSteps) == 0 && len(g.Scenarios) == 0 && len(g.TweenFrames) == 0 {
		return nil, nil, false, nil
	}

	var peers []*d2graph.Graph

	var scanBoard func(board *d2graph.Graph) (bool, error)
	var scanChildren func(board *d2graph.Graph) error
	scanSteps := func(steps []*d2graph.Graph) error {
		for _, step := range steps {
			matched, err := scanBoard(step)
			if err != nil {
				return err
			}
			if !matched {
				break
			}
		}
		return nil
	}
	scanChildren = func(board *d2graph.Graph) error {
		for _, frame := range board.TweenFrames {
			if _, err := scanBoard(frame); err != nil {
				return err
			}
		}
		if err := scanSteps(board.Steps); err != nil {
			return err
		}
		for _, scenario := range board.Scenarios {
			if _, err := scanBoard(scenario); err != nil {
				return err
			}
		}
		return nil
	}
	scanBoard = func(board *d2graph.Graph) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if board == nil || board == g || slices.Contains(peers, board) {
			return true, nil
		}
		if len(board.Objects) != len(g.Objects) || len(board.Edges) != len(g.Edges) {
			return false, nil
		}
		if err := prepare(board); err != nil {
			return false, err
		}
		bUnion, ok, err := newLayoutInputSignature(board, engine, true)
		if err != nil {
			return false, err
		}
		if !ok || bUnion != unionSig {
			return false, nil
		}
		peers = append(peers, board)
		if err := scanChildren(board); err != nil {
			return false, err
		}
		return true, nil
	}

	if err := scanChildren(g); err != nil {
		return nil, nil, false, err
	}
	if err := scanSteps(peerSteps); err != nil {
		return nil, nil, false, err
	}

	if len(peers) == 0 {
		return nil, nil, false, nil
	}

	bounds := make([]endpointLabelBounds, len(g.Edges))
	baseSrcLabels := make([]string, len(g.Edges))
	baseDstLabels := make([]string, len(g.Edges))
	changed := make([]bool, len(g.Edges))
	edgeIndex := make(map[string]int, len(g.Edges))
	for i, edge := range g.Edges {
		edgeIndex[edge.AbsID()] = i
		var sw, sh, dw, dh int
		baseSrcLabels[i], sw, sh = endpointLabelDims(edge.SrcArrowhead)
		baseDstLabels[i], dw, dh = endpointLabelDims(edge.DstArrowhead)
		bounds[i] = endpointLabelBounds{maxSrcW: sw, maxSrcH: sh, maxDstW: dw, maxDstH: dh}
	}

	anyEdgeChanged := false
	for _, peer := range peers {
		for _, pe := range peer.Edges {
			i, ok := edgeIndex[pe.AbsID()]
			if !ok {
				continue
			}
			pSrcLabel, pSrcW, pSrcH := endpointLabelDims(pe.SrcArrowhead)
			pDstLabel, pDstW, pDstH := endpointLabelDims(pe.DstArrowhead)
			b := &bounds[i]
			if !changed[i] && (pSrcLabel != baseSrcLabels[i] || pSrcW != b.maxSrcW || pSrcH != b.maxSrcH ||
				pDstLabel != baseDstLabels[i] || pDstW != b.maxDstW || pDstH != b.maxDstH) {
				changed[i] = true
				anyEdgeChanged = true
			}
			b.maxSrcW = max(b.maxSrcW, pSrcW)
			b.maxSrcH = max(b.maxSrcH, pSrcH)
			b.maxDstW = max(b.maxDstW, pDstW)
			b.maxDstH = max(b.maxDstH, pDstH)
		}
	}
	if !anyEdgeChanged {
		return nil, nil, false, nil
	}

	res := &endpointLabelReservation{
		entries: make([]endpointLabelReservationEntry, len(g.Edges)),
	}
	cloneWithDims := func(orig *d2graph.Attributes, w, h int) *d2graph.Attributes {
		if w <= 0 || h <= 0 {
			return orig
		}
		var clone d2graph.Attributes
		if orig != nil {
			clone = *orig
		}
		if clone.Label.Value == "" {
			clone.Label.Value = "x"
		}
		clone.LabelDimensions = d2target.TextDimensions{Width: w, Height: h}
		return &clone
	}
	for i, edge := range g.Edges {
		res.entries[i] = endpointLabelReservationEntry{
			edge:    edge,
			origSrc: edge.SrcArrowhead,
			origDst: edge.DstArrowhead,
		}
		if !changed[i] {
			continue
		}
		// Reserve the widest and tallest pill on both ends of any edge whose
		// endpoint labels change across steps so launching, traveling, and
		// docking pills all have full layout clearance.
		w := max(bounds[i].maxSrcW, bounds[i].maxDstW)
		h := max(bounds[i].maxSrcH, bounds[i].maxDstH)
		edge.SrcArrowhead = cloneWithDims(edge.SrcArrowhead, w, h)
		edge.DstArrowhead = cloneWithDims(edge.DstArrowhead, w, h)
		bounds[i] = endpointLabelBounds{maxSrcW: w, maxSrcH: h, maxDstW: w, maxDstH: h}
	}
	return res, bounds, true, nil
}

func copyBox(box *geo.Box) *geo.Box {
	if box == nil {
		return nil
	}
	return geo.NewBox(copyPoint(box.TopLeft), box.Width, box.Height)
}

func copyPoints(points []*geo.Point) []*geo.Point {
	if points == nil {
		return nil
	}
	result := make([]*geo.Point, len(points))
	for i, point := range points {
		result[i] = copyPoint(point)
	}
	return result
}

func copyPoint(point *geo.Point) *geo.Point {
	if point == nil {
		return nil
	}
	return geo.NewPoint(point.X, point.Y)
}

func copyString(value *string) *string {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}

func copyFloat(value *float64) *float64 {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}
