package d2target

import (
	"math"
	"strconv"

	"github.com/d2lang/d2/internal/color"
)

const (
	SequenceNumberInline = "inline"
	SequenceNumberFilled = "filled"
	SequenceNumberPaired = "paired"
	SequenceNumberTinted = "tinted"
)

// IsSequenceBadge deliberately excludes the empty style. Older exported
// diagrams already measured their numbers as inline text.
// Keep the three string comparisons out of the many layout and rendering
// call sites to limit the size of the CLI and WebAssembly builds.
//
//go:noinline
func IsSequenceBadge(style string) bool {
	return style == SequenceNumberFilled || style == SequenceNumberPaired || style == SequenceNumberTinted
}

// SequenceOrdinal uses the stable global number unless the timeline
// supplies a branch-specific display value, including after a join.
func SequenceOrdinal(number int, text string) string {
	if number <= 0 {
		return ""
	}
	if text != "" {
		return text
	}
	return strconv.Itoa(number)
}

func (c *Connection) SequenceOrdinal() string {
	return SequenceOrdinal(c.SequenceNumber, c.SequenceNumberText)
}

// SequenceBadgeSize reserves a one-em circle that grows horizontally for
// longer ordinals. Only a visible caption needs a gap after the marker.
func SequenceBadgeSize(number, fontSize int, hasLabel bool) (width, height int) {
	return SequenceBadgeTextSize(strconv.Itoa(number), fontSize, hasLabel)
}

// SequenceBadgeTextSize uses the same width for layout and rendering.
// Give lettered badges at least three characters of space for the suffix.
func SequenceBadgeTextSize(text string, fontSize int, hasLabel bool) (width, height int) {
	n := len(text)
	if n > 0 && text[n-1] >= 'a' {
		n = max(n, 3)
	}
	em := float64(fontSize)
	width = max(fontSize, int(math.Ceil(em*(.30+.42*float64(n)))))
	if hasLabel {
		width += (fontSize + 1) / 3
	}
	return width, fontSize
}

// VisualCaption leaves badge digits to the graphical renderers. PlainCaption
// includes every ordinal, including in terminal output.
func (c *Connection) VisualCaption() string {
	label := c.displayLabel()
	if IsSequenceBadge(c.SequenceNumberStyle) {
		return label
	}
	return SequenceCaption(c.SequenceOrdinal(), label)
}

// SequenceBadge positions the marker relative to the label's top-left corner.
// Baseline is the vertical coordinate of the centered number.
type SequenceBadge struct {
	X, Y, Width, Height, Baseline float64
	StrokeWidth, TintOpacity      float64
	Fill, Ink, Text               string
	FontSize                      int
}

// SequenceBadge returns the marker for a message, if any. All paint stays
// in the diagram palette, including when an SVG switches themes at runtime.
func (c *Connection) SequenceBadge() *SequenceBadge {
	if c.SequenceNumber <= 0 || !IsSequenceBadge(c.SequenceNumberStyle) ||
		(c.Color != "" && !color.IsThemeColor(c.Color) && !color.PaintVisibleThroughout(c.Color)) {
		return nil
	}
	text := c.SequenceOrdinal()
	w, h := SequenceBadgeTextSize(text, c.FontSize, false)
	em := float64(h)
	scale := .76
	if len(text) > 1 {
		scale = .69
	}
	b := &SequenceBadge{
		Width: float64(w), Height: em, FontSize: max(1, int(math.Round(em*scale))),
		Fill: color.B1, Ink: color.N7, Text: text,
	}
	if c.SequenceNumberStyle == SequenceNumberTinted {
		// Tint the canvas with the same ink as the digit. B4 and B5 can
		// be midtones, especially in the C4 and Dark Mauve palettes.
		b.Fill, b.Ink, b.TintOpacity = color.N7, color.B1, .18
	} else if c.SequenceNumberStyle == SequenceNumberPaired && c.StrokeDash > 0 &&
		(c.SrcArrow == NoArrowhead) != (c.DstArrow == NoArrowhead) {
		b.Fill, b.Ink = color.N7, color.B1
		b.StrokeWidth = em / 12
	}
	b.Align(0, float64(c.FontSize), c.LabelHeight)
	return b
}

// Align places the center at the first line's optical center. A code panel
// or Markdown title supplies its actual first baseline after typesetting.
func (b *SequenceBadge) Align(x, baseline float64, height int) {
	b.X = x
	b.Y = max(0, min(baseline-.83*b.Height, float64(height)-b.Height))
	b.Baseline = b.Y + b.Height/2 + float64(b.FontSize)*.325
}
