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

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// layoutInputSignature is an exact, length-delimited encoding of the graph
// fields consumed by D2's layout pipeline. It is captured after theme and text
// dimensions have been applied, but before layout mutates geometry.
//
// Deliberately omitted fields are render-only metadata (colors, opacity,
// tooltips, links, classes, and AST references). Text styling is represented by
// the resulting label dimensions. The two visual modifiers that affect routing
// bounds, 3d and multiple, are included explicitly.
type layoutInputSignature string

type layoutSignatureBuilder struct {
	bytes.Buffer
	scratch [8]byte
}

type talaSignatureFlags struct {
	enabled       bool
	noEdges       bool
	anyPinned     bool
	hasSelfLoop   bool
	hasContainers bool
}

func newLayoutInputSignature(g *d2graph.Graph, engine string, ignoreEndpointLabels bool) (layoutInputSignature, bool, error) {
	engine = strings.ToLower(engine)
	if !supportsLayoutReuse(g, engine) {
		return "", false, nil
	}

	talaFlags := talaSignatureFlags{
		enabled: engine == "tala",
		noEdges: len(g.Edges) == 0,
	}
	if talaFlags.enabled {
		for _, obj := range g.Objects {
			if obj.Left != nil || obj.Top != nil {
				talaFlags.anyPinned = true
			}
			if obj.IsContainer() {
				talaFlags.hasContainers = true
			}
		}
		for _, edge := range g.Edges {
			if edge.Src == edge.Dst {
				talaFlags.hasSelfLoop = true
				break
			}
		}
	}

	b := &layoutSignatureBuilder{}
	b.writeString(engine)
	b.writeBool(ignoreEndpointLabels)
	b.writeInt(g.RootLevel)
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
	b.writeInt(len(edges))
	for _, edge := range edges {
		if err := b.writeEdge(edge, talaFlags, ignoreEndpointLabels); err != nil {
			return "", false, err
		}
	}
	return layoutInputSignature(b.String()), true, nil
}

// Sequence, grid, constant-near, and TALA sequence-step layouts can synthesize
// or temporarily restructure graph topology. Geometry-only replay is
// intentionally disabled for those graph types until their generated topology
// can be snapshotted too.
func supportsLayoutReuse(g *d2graph.Graph, engine string) bool {
	// The built-in Dagre, ELK, and TALA adapters consume the geometry inputs
	// encoded below. Custom layout functions receive the whole graph and may
	// choose to make render-only styling affect geometry, so they remain
	// opt-out by default until the layout API exposes an explicit capability.
	tala := false
	switch strings.ToLower(engine) {
	case "dagre", "elk":
	case "tala":
		tala = true
	default:
		return false
	}
	objects := make([]*d2graph.Object, 0, len(g.Objects)+1)
	objects = append(objects, g.Root)
	objects = append(objects, g.Objects...)
	for _, obj := range objects {
		if obj.IsSequenceDiagram() || obj.IsGridDiagram() || obj.IsConstantNear() {
			return false
		}
		if tala && strings.EqualFold(obj.Shape.Value, d2target.ShapeStep) {
			return false
		}
	}
	return true
}

func isZeroOpacityScalar(s *d2graph.Scalar) bool {
	if s == nil {
		return false
	}
	v, err := strconv.ParseFloat(s.Value, 64)
	return err == nil && v+s.TweenOffset <= 0
}

func isTransparentStyleScalar(s *d2graph.Scalar) bool {
	if s == nil {
		return false
	}
	return strings.EqualFold(s.Value, "none") || strings.EqualFold(s.Value, "transparent")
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

	if tala.enabled {
		b.writeInt(obj.ZIndex)
		b.writeBool(obj.Style.FontSize == nil || obj.HasLayoutFontSize())
		b.writeInt(obj.Text().FontSize)
		b.writeString(obj.Label.Value)
		b.writeBool(obj.Link != nil)
		b.writeBool(obj.Link != nil && obj.Link.Value != "")
		b.writeBool(obj.Tooltip != nil)
		b.writeBool(obj.Tooltip != nil && obj.Tooltip.Value != "")
		b.writeOptionalScalar(obj.Attributes.TooltipPosition)
		b.writeBool(len(obj.Classes) > 0)
		b.writeBool(obj.IconStyle != (d2graph.Style{}))
		b.writeOptionalScalar(obj.Style.StrokeWidth)
		b.writeOptionalScalar(obj.Style.BorderRadius)
		b.writeOptionalScalar(obj.Style.DoubleBorder)
		b.writeOptionalScalar(obj.Style.Shadow)
		b.writeBool(isZeroOpacityScalar(obj.Style.Opacity))
		if obj.Label.Value == "" && obj.Icon == nil {
			b.writeOptionalScalar(obj.Style.Fill)
			b.writeOptionalScalar(obj.Style.Stroke)
			b.writeOptionalScalar(obj.Style.Opacity)
			b.writeOptionalScalar(obj.Style.FillPattern)
		}
		if tala.noEdges || tala.anyPinned || tala.hasSelfLoop {
			b.writeBool(obj.Style == (d2graph.Style{FontSize: obj.Style.FontSize}))
		}
		if !ignoreEndpointLabels && !tala.noEdges && !tala.hasContainers {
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

func (b *layoutSignatureBuilder) writeEdge(edge *d2graph.Edge, tala talaSignatureFlags, ignoreEndpointLabels bool) error {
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
		b.writeBool(edge.Tooltip != nil)
		b.writeBool(edge.Link != nil)
		b.writeBool(len(edge.Classes) > 0)
		b.writeOptionalScalar(edge.Style.StrokeWidth)
		b.writeOptionalScalar(edge.Style.BorderRadius)
		b.writeOptionalScalar(edge.Style.Shadow)
		b.writeBool(isZeroOpacityScalar(edge.Style.Opacity))
		b.writeBool(isTransparentStyleScalar(edge.Style.Stroke))
		if tala.hasSelfLoop {
			b.writeBool(edge.Style == (d2graph.Style{}))
		}
	}

	if ignoreEndpointLabels {
		srcArrow, dstArrow := edge.Arrowheads()
		b.writeString(string(srcArrow))
		b.writeString(string(dstArrow))
	} else {
		b.writeBool(edge.SrcArrowhead != nil)
		if edge.SrcArrowhead != nil {
			b.writeAttributes(edge.SrcArrowhead)
			b.writeOptionalScalar(edge.SrcArrowhead.Style.Filled)
		}
		b.writeBool(edge.DstArrowhead != nil)
		if edge.DstArrowhead != nil {
			b.writeAttributes(edge.DstArrowhead)
			b.writeOptionalScalar(edge.DstArrowhead.Style.Filled)
		}
	}
	return nil
}

func (b *layoutSignatureBuilder) writeAttributes(attrs *d2graph.Attributes) {
	b.writeBool(attrs.Label.Value != "")
	b.writeInt(attrs.LabelDimensions.Width)
	b.writeInt(attrs.LabelDimensions.Height)
	b.writeString(attrs.Shape.Value)
	b.writeString(attrs.Direction.Value)
	b.writeStrings(attrs.Constraint)
	b.writeString(attrs.Language)
	b.writeOptionalScalar(attrs.WidthAttr)
	b.writeOptionalScalar(attrs.HeightAttr)
	b.writeOptionalScalar(attrs.Top)
	b.writeOptionalScalar(attrs.Left)
	b.writeOptionalScalar(attrs.GridRows)
	b.writeOptionalScalar(attrs.GridColumns)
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
	reservedEndpoints    map[string]endpointLabelBounds
	root                 objectGeometry
	objects              map[string]objectGeometry
	edges                map[string]edgeGeometry
}

type objectGeometry struct {
	box             *geo.Box
	motionOffset    *geo.Point
	labelPosition   *string
	labelDimensions d2target.TextDimensions
	iconPosition    *string
	layoutFontSize  *string
}

type edgeGeometry struct {
	route           []*geo.Point
	labelPosition   *string
	labelPercentage *float64
	labelDimensions d2target.TextDimensions
	isCurve         bool
}

func captureLayoutGeometry(g *d2graph.Graph, signature layoutInputSignature, ignoreEndpointLabels bool, reservedEndpoints map[string]endpointLabelBounds) *layoutGeometry {
	geometry := &layoutGeometry{
		signature:            signature,
		ignoreEndpointLabels: ignoreEndpointLabels,
		reservedEndpoints:    reservedEndpoints,
		root:                 captureObjectGeometry(g.Root),
		objects:              make(map[string]objectGeometry, len(g.Objects)),
		edges:                make(map[string]edgeGeometry, len(g.Edges)),
	}
	for _, obj := range g.Objects {
		geometry.objects[obj.AbsID()] = captureObjectGeometry(obj)
	}
	for _, edge := range g.Edges {
		geometry.edges[edge.AbsID()] = captureEdgeGeometry(edge)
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
		box:             copyBox(obj.Box),
		motionOffset:    copyPoint(obj.MotionOffset),
		labelPosition:   copyString(obj.LabelPosition),
		labelDimensions: obj.LabelDimensions,
		iconPosition:    copyString(obj.IconPosition),
		layoutFontSize:  layoutFontSize,
	}
}

func captureEdgeGeometry(edge *d2graph.Edge) edgeGeometry {
	return edgeGeometry{
		route:           copyPoints(edge.Route),
		labelPosition:   copyString(edge.LabelPosition),
		labelPercentage: copyFloat(edge.LabelPercentage),
		labelDimensions: edge.LabelDimensions,
		isCurve:         edge.IsCurve,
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
		edgeID := edge.AbsID()
		if _, ok := geometry.edges[edgeID]; !ok {
			return false
		}
		if geometry.ignoreEndpointLabels {
			res, ok := geometry.reservedEndpoints[edgeID]
			if !ok {
				return false
			}
			_, srcW, srcH := endpointLabelDims(edge.SrcArrowhead)
			_, dstW, dstH := endpointLabelDims(edge.DstArrowhead)
			if srcW > res.maxSrcW || srcH > res.maxSrcH || dstW > res.maxDstW || dstH > res.maxDstH {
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
	edge.Route = copyPoints(geometry.route)
	edge.LabelPosition = copyString(geometry.labelPosition)
	edge.LabelPercentage = copyFloat(geometry.labelPercentage)
	edge.LabelDimensions = geometry.labelDimensions
	edge.IsCurve = geometry.isCurve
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

// reserveUnionEndpointLabels inspects reachable steps and scenarios that share
// g's endpoint-label-agnostic layout signature. When any peer differs only in
// endpoint labels, it temporarily reserves the union maximum endpoint label
// dimensions on g so a single layout produces stable boxes and routes across
// the entire sequence with zero layout jumps.
func reserveUnionEndpointLabels(
	ctx context.Context,
	g *d2graph.Graph,
	peerSteps []*d2graph.Graph,
	engine string,
	exactSig, unionSig layoutInputSignature,
	prepare func(*d2graph.Graph) error,
) (*endpointLabelReservation, map[string]endpointLabelBounds, bool, error) {
	if len(g.Steps) == 0 && len(peerSteps) == 0 && len(g.Scenarios) == 0 {
		return nil, nil, false, nil
	}

	var peers []*d2graph.Graph
	visited := map[*d2graph.Graph]bool{g: true}
	variesEndpointLabels := false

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
		if board == nil || visited[board] {
			return true, nil
		}
		if len(board.Objects) != len(g.Objects) || len(board.Edges) != len(g.Edges) {
			return false, nil
		}
		if err := prepare(board); err != nil {
			return false, err
		}
		bExact, ok1, err := newLayoutInputSignature(board, engine, false)
		if err != nil {
			return false, err
		}
		bUnion, ok2, err := newLayoutInputSignature(board, engine, true)
		if err != nil {
			return false, err
		}
		if !ok1 || !ok2 || bUnion != unionSig {
			return false, nil
		}
		visited[board] = true
		peers = append(peers, board)
		if bExact != exactSig {
			variesEndpointLabels = true
		}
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

	if !variesEndpointLabels {
		return nil, nil, false, nil
	}

	type edgeEndpointBounds struct {
		endpointLabelBounds
		changed bool
	}
	bounds := make([]edgeEndpointBounds, len(g.Edges))
	peerEdgesByID := make([]map[string]*d2graph.Edge, len(peers))
	for p, peer := range peers {
		m := make(map[string]*d2graph.Edge, len(peer.Edges))
		for _, pe := range peer.Edges {
			m[pe.AbsID()] = pe
		}
		peerEdgesByID[p] = m
	}
	for i, edge := range g.Edges {
		edgeID := edge.AbsID()
		baseSrcLabel, baseSrcW, baseSrcH := endpointLabelDims(edge.SrcArrowhead)
		baseDstLabel, baseDstW, baseDstH := endpointLabelDims(edge.DstArrowhead)
		b := edgeEndpointBounds{
			endpointLabelBounds: endpointLabelBounds{
				maxSrcW: baseSrcW, maxSrcH: baseSrcH,
				maxDstW: baseDstW, maxDstH: baseDstH,
			},
		}
		for p := range peers {
			pe := peerEdgesByID[p][edgeID]
			if pe == nil {
				continue
			}
			pSrcLabel, pSrcW, pSrcH := endpointLabelDims(pe.SrcArrowhead)
			pDstLabel, pDstW, pDstH := endpointLabelDims(pe.DstArrowhead)
			if pSrcLabel != baseSrcLabel || pSrcW != baseSrcW || pSrcH != baseSrcH ||
				pDstLabel != baseDstLabel || pDstW != baseDstW || pDstH != baseDstH {
				b.changed = true
			}
			b.maxSrcW = max(b.maxSrcW, pSrcW)
			b.maxSrcH = max(b.maxSrcH, pSrcH)
			b.maxDstW = max(b.maxDstW, pDstW)
			b.maxDstH = max(b.maxDstH, pDstH)
		}
		bounds[i] = b
	}

	res := &endpointLabelReservation{
		entries: make([]endpointLabelReservationEntry, len(g.Edges)),
	}
	reserved := make(map[string]endpointLabelBounds, len(g.Edges))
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
		b := bounds[i]
		if !b.changed {
			reserved[edge.AbsID()] = b.endpointLabelBounds
			continue
		}
		// Reserve the widest and tallest pill on both ends of any edge whose
		// endpoint labels change across steps so launching, traveling, and
		// docking pills all have full layout clearance.
		w := max(b.maxSrcW, b.maxDstW)
		h := max(b.maxSrcH, b.maxDstH)
		edge.SrcArrowhead = cloneWithDims(edge.SrcArrowhead, w, h)
		edge.DstArrowhead = cloneWithDims(edge.DstArrowhead, w, h)
		reserved[edge.AbsID()] = endpointLabelBounds{
			maxSrcW: w, maxSrcH: h,
			maxDstW: w, maxDstH: h,
		}
	}
	return res, reserved, true, nil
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
