package d2graph

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Keep width and measurement caches local to one SetDimensions call. A
// later layout can have different fonts, parents, gaps or authored sizes.
type markdownSizer struct {
	widths, cells map[*Object]int
	sizes         map[markdownKey]markdownSize
	fallback      *textmeasure.Ruler
}

type markdownKey struct {
	text         string
	font         d2fonts.FontFamily
	size, width  int
	bold, italic bool
}

type markdownSize struct {
	dims    d2target.TextDimensions
	wrapped bool
}

// boxWidth walks the authored widths from the outside in. Computed
// boxes aren't available yet and may still contain a previous layout's sizes.
func (m *markdownSizer) boxWidth(obj *Object) int {
	if w, ok := m.widths[obj]; ok {
		return w
	}
	if m.widths == nil {
		m.widths = make(map[*Object]int)
	}
	width := 0
	if p := obj.Parent; p != nil && !obj.IsConstantNear() && !p.IsSequenceDiagramActor() {
		if outer := m.boxWidth(p); outer > 0 {
			width = outer - 2*shape.DefaultContainerPadding
			if p.IsGridDiagram() {
				if m.cells == nil {
					m.cells = make(map[*Object]int)
				}
				if _, ok := m.cells[obj]; !ok {
					p.markdownCellWidths(m.cells, outer)
				}
				width = m.cells[obj]
			}
			// Leave at least one em when the frame itself is too narrow
			// for both insets. The layout can grow to fit its children.
			width = max(min(outer, obj.Text().FontSize), width)
		}
	}
	if obj.WidthAttr != nil {
		if w, err := strconv.Atoi(obj.WidthAttr.Value); err == nil && w > 0 && (width == 0 || w < width) {
			width = w
		}
	}
	m.widths[obj] = width
	return width
}

func (obj *Object) markdownLabelWidth(width int) int {
	if width == 0 {
		return 0
	}
	// A text shape can use the entire width. Inside a visible outline,
	// leave room on both sides so layout can keep the label inside.
	kind := d2target.DSL_SHAPE_TO_SHAPE_TYPE[strings.ToLower(obj.Shape.Value)]
	if kind == shape.TEXT_TYPE {
		return width
	}
	s := shape.NewShape(kind, geo.NewBox(geo.NewPoint(0, 0), float64(width), float64(width)))
	inner := int(s.GetInnerBox().Width)
	if obj.WidthAttr != nil {
		inner -= 2 * label.PADDING
	} else {
		pad, _ := s.GetDefaultPadding()
		inner -= int(pad)
		if obj.HeightAttr == nil {
			inner -= INNER_LABEL_PADDING
		}
	}
	return max(min(width, obj.Text().FontSize), inner)
}

func (m *markdownSizer) measure(mtexts []*d2target.MText, ruler *textmeasure.Ruler, t *d2target.MText, family, mono *d2fonts.FontFamily, width int, fitCodeBlocks bool) (*d2target.TextDimensions, bool, error) {
	var key markdownKey
	if width > 0 {
		key = markdownKey{text: t.Text, size: t.FontSize, width: width, bold: t.IsBold, italic: t.IsItalic}
		if family != nil {
			key.font = *family
		}
		if hit, ok := m.sizes[key]; ok {
			return &hit.dims, hit.wrapped, nil
		}
	}
	if dims := findMeasured(mtexts, t); dims != nil {
		if width <= 0 || dims.Width <= width {
			return dims, false, nil
		}
		// Premeasurements are shared by labels with different width limits.
		// Reflow without changing them, even if no ruler was supplied.
		if ruler == nil {
			if m.fallback == nil {
				var err error
				m.fallback, err = textmeasure.NewRuler()
				if err != nil {
					return nil, false, err
				}
			}
			ruler = m.fallback
		}
	}
	if ruler == nil {
		if strings.TrimSpace(t.Text) == "" {
			return d2target.NewTextDimensions(1, 1), false, nil
		}
		return nil, false, fmt.Errorf("text not pre-measured and no ruler provided")
	}
	layout, err := textmeasure.LayoutMarkdownWithWidth(t.Text, ruler, family, mono, t.FontSize, width)
	if err != nil {
		return nil, false, err
	}
	if fitCodeBlocks {
		layout.FitCodeBlocks()
	}
	dims := d2target.NewTextDimensions(layout.Width, layout.Height)
	if width > 0 {
		if m.sizes == nil {
			m.sizes = make(map[markdownKey]markdownSize)
		}
		m.sizes[key] = markdownSize{*dims, layout.Wrapped}
	}
	return dims, layout.Wrapped, nil
}
