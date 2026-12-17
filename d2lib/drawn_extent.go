package d2lib

import (
	"context"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
)

// drawnExtentSignature encodes what d2 draws past the layout of g that layout
// signatures leave out: the notes, marks and caption of its annotations;
// whether its shapes are drawn 3D or multiple, which d2 does for every true
// value (1, t, True) where layout signatures read only "true"; whether the
// labels of its connections have a background; and how wide the outlines of
// its arrowhead labels are. Over the same layout, d2 draws boards with the
// same layout signature and the same drawnExtentSignature at the same size,
// whatever their colors.
func drawnExtentSignature(g *d2graph.Graph) layoutInputSignature {
	b := &layoutSignatureBuilder{}
	b.writeAnnotation(g.Root.Annotation)
	for _, obj := range g.Objects {
		b.writeAnnotation(obj.Annotation)
		b.writeBool(talapaint.Enabled(obj.Style.ThreeDee))
		b.writeBool(talapaint.Enabled(obj.Style.Multiple))
	}
	clearBoard := g.Root.Style.Fill != nil && clearPaint(g.Root.Style.Fill.Value)
	for _, edge := range g.Edges {
		b.writeAnnotation(edge.Annotation)
		b.writeBool(labelBackground(edge, clearBoard))
		b.writeFloat(arrowheadLabelOutline(edge.SrcArrowhead))
		b.writeFloat(arrowheadLabelOutline(edge.DstArrowhead))
	}
	return layoutInputSignature(b.String())
}

// labelBackground reports whether d2exporter draws a background behind the
// label of edge on a board that is transparent if clearBoard: unless the
// connection is transparent or, by default, the board is or the label is
// code.
func labelBackground(edge *d2graph.Edge, clearBoard bool) bool {
	if edge.Label.Value == "" {
		return false
	}
	if fill := edge.Style.Fill; fill != nil {
		return !clearPaint(fill.Value)
	}
	return edge.Language == "" && !clearBoard
}

// writeAnnotation writes what sets the size of the mark and note of a, not
// their colors. The shapes that a caption marks follow from its text.
func (b *layoutSignatureBuilder) writeAnnotation(a *d2graph.Annotation) {
	b.writeBool(a != nil)
	if a == nil {
		return
	}
	b.writeString(a.Label.Value)
	b.writeInt(a.LabelDimensions.Width)
	b.writeInt(a.LabelDimensions.Height)
	b.writeOptionalScalar(a.Shape)
	b.writeOptionalScalar(a.Position)
	b.writeString(a.Group)
}

// arrowheadLabelOutline is the width of the outline d2exporter draws around
// the arrowhead label of attrs, 0 for none.
func arrowheadLabelOutline(attrs *d2graph.Attributes) float64 {
	if attrs == nil || attrs.Label.Value == "" {
		return 0
	}
	width := d2target.DEFAULT_ENDPOINT_LABEL_STROKE_WIDTH
	if attrs.Style.StrokeWidth != nil {
		width = d2graph.ParseStrokeWidth(attrs.Style.StrokeWidth)
	}
	if stroke := attrs.Style.Stroke; width <= 0 || stroke != nil && clearPaint(stroke.Value) || stroke == nil && attrs.Style.Fill != nil {
		return 0
	}
	return width
}

// clearPaint reports whether d2exporter paints nothing with paint.
func clearPaint(paint string) bool {
	return paint == "" || strings.EqualFold(paint, color.None) || strings.EqualFold(paint, "transparent")
}

// drawnOtherwise reports whether d2 draws the layout of g, whose layout
// signature is sig, on a board that it draws otherwise than g
// (drawnExtentSignature): a board that replays that layout (visitReplays).
func drawnOtherwise(ctx context.Context, g *d2graph.Graph, peerSteps []*d2graph.Graph, engine string, sig layoutInputSignature, prepare func(*d2graph.Graph) error) (bool, error) {
	own := drawnExtentSignature(g)
	otherwise := false
	err := visitReplays(ctx, g, peerSteps, prepare, func(board *d2graph.Graph) (bool, error) {
		if otherwise {
			return false, nil
		}
		boardSig, ok, err := newLayoutInputSignature(board, engine, false)
		if err != nil || !ok || boardSig != sig {
			return false, err
		}
		otherwise = drawnExtentSignature(board) != own
		return true, nil
	})
	return otherwise, err
}
