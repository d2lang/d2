package d2svg

import (
	"bytes"
	"strconv"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/svg"
)

// Browsers can rasterize a board-sized mask for every message. On a tall
// timeline those surfaces dwarf the strokes they cover. Let nearby horizontal
// messages share a short section of the same mask. The original still covers
// lifelines, self-calls and other connections that can cross sections.
const (
	labelBandHeight = 1024
	labelBandBleed  = 64
)

type labelBand struct {
	id     string
	labels []string
}

type sequenceMaskBands struct {
	top   int
	bands []labelBand
}

func (v crossingViewport) sequenceMasks(d *d2target.Diagram) *sequenceMaskBands {
	// Short diagrams don't amortize the extra markup. Never size a table
	// from a large coordinate alone, e.g. a long wait between two events.
	if v.height < 4*labelBandHeight || len(d.Connections) < 32 {
		return nil
	}
	messages := 0
	for i := range d.Connections {
		c := &d.Connections[i]
		// A caption (including the translucent fill padding) can then
		// contribute to at most three sections. Icons have a fixed size.
		if c.LabelHeight > labelBandHeight-2 || c.MotionClip != nil {
			return nil
		}
		if horizontalMessage(c) {
			messages++
		}
	}
	if messages < 32 || v.height/labelBandHeight > messages {
		return nil
	}
	for i := range d.Shapes {
		// A shape's border mask can be translated in a different coordinate
		// system. Keep the original mask when any such cut is possible.
		if hasBorderLabel(&d.Shapes[i]) {
			return nil
		}
	}
	return &sequenceMaskBands{top: v.top, bands: make([]labelBand, 1+(v.height-1)/labelBandHeight)}
}

func horizontalMessage(c *d2target.Connection) bool {
	return c.SequenceRole == "message" && c.IconAnimation == nil && !c.IsCurve && len(c.Route) == 2 && c.Route[0].Y == c.Route[1].Y
}

func (m *sequenceMaskBands) mask(id string, c *d2target.Connection) string {
	if m == nil || !horizontalMessage(c) {
		return id
	}
	// Horizontal markers are centered on the stroke. Include both marker
	// viewports, the stroke and a little room for antialiasing at the seam.
	_, src := c.SrcArrow.Dimensions(c.StrokeWidth)
	_, dst := c.DstArrow.Dimensions(c.StrokeWidth)
	if max(src, dst)+c.StrokeWidth > 2*(labelBandBleed-2) {
		return id
	}
	i := int(c.Route[0].Y-float64(m.top)) / labelBandHeight
	if i < 0 || i >= len(m.bands) {
		return id
	}
	b := &m.bands[i]
	if b.id == "" {
		b.id = id + "-sm" + strconv.Itoa(i)
	}
	return b.id
}

// Include every intersecting mask in paint order, even from a neighboring
// row or an entirely different kind of connection. The overlap protects
// markers that straddle a section boundary.
func (m *sequenceMaskBands) add(y float64, height int, mask string) {
	y -= float64(m.top)
	first := max(0, int(y-labelBandBleed-1)/labelBandHeight)
	last := min(len(m.bands)-1, int(y+float64(height)+labelBandBleed+1)/labelBandHeight)
	for i := first; i <= last; i++ {
		b := &m.bands[i]
		b.labels = append(b.labels, mask)
	}
}

func (v crossingViewport) writeLabelMask(buf *bytes.Buffer, id string, labels []string) []svg.Attribute {
	bounds, backdrop := v.maskBounds()
	attrs := []svg.Attribute{svg.Attr("id", id), svg.Attr("maskUnits", "userSpaceOnUse")}
	buf.WriteString(svg.OpenElement("mask", append(attrs, bounds...)...))
	buf.WriteString(backdrop)
	for _, label := range labels {
		buf.WriteString(label)
	}
	buf.WriteString(svg.CloseElement("mask"))
	return bounds
}

func (v crossingViewport) writeSequenceMasks(buf *bytes.Buffer, m *sequenceMaskBands) {
	for i, b := range m.bands {
		if b.id == "" {
			continue
		}
		top := max(0, i*labelBandHeight-labelBandBleed)
		bottom := min(v.height, (i+1)*labelBandHeight+labelBandBleed)
		band := crossingViewport{v.left, v.top + top, v.width, bottom - top}
		band.writeLabelMask(buf, b.id, b.labels)
	}
}
