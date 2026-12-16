package layoutgraph

import (
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// LabelSearchInterval is the fraction of a route between successive
// candidate anchors when placing a movable connection caption.
const LabelSearchInterval = 0.025

// Label is the label state attached to a layout node or edge.
type Label struct {
	Text       string
	Position   label.Position
	Width      float64
	Height     float64
	KeepInBody bool
	// Painted caption margins, excluded from text anchoring.
	PadX, PadY uint8

	// A static connector icon shares this obstacle with its caption. Width
	// and Height cover both. Only the text anchors to the route.
	StaticIcon StaticIcon

	positionFixed bool
}

// StaticIcon describes the extra space a connector icon adds to its caption.
type StaticIcon struct {
	Left, ExtraHeight int
	MarkerRadii       [2]float64     // In layout route order.
	Position          label.Position // Authored position for an icon without text.
}

// TextSize excludes the icon and its gap from the exported text dimensions.
func (l *Label) TextSize() (float64, float64) {
	return l.Width - float64(l.StaticIcon.Left), l.Height - float64(l.StaticIcon.ExtraHeight)
}

// TopLeft mirrors Connection.GetIconPosition. A caption stays anchored at
// its own measured size, and its icon always extends to the left.
func (icon StaticIcon) TopLeft(route geo.Route, stroke float64, pos label.Position, pct, width, height float64) *geo.Point {
	if icon.Position != label.Unset {
		// A standalone icon is fixed even when a routing stage proposes
		// a different position for the obstacle.
		pos = icon.Position
	}
	p, _ := pos.GetPointOnRoute(route, stroke, pct, width-float64(icon.Left), height-float64(icon.ExtraHeight))
	if p != nil {
		p.X -= float64(icon.Left)
		p.Y -= float64(icon.ExtraHeight) / 2
	}
	return p
}

// PositionFixed reports whether Position was supplied by the caller and must
// be preserved by automatic label placement.
func (l *Label) PositionFixed() bool {
	return l.positionFixed || l.StaticIcon.Position != label.Unset
}

// FixPosition marks Position as supplied by the caller.
func (l *Label) FixPosition() {
	l.positionFixed = true
}

// CaptionBox returns the occupied area of the caption in the rendered diagram.
func (l *Label) CaptionBox(topLeft *geo.Point) geo.Box {
	if l.PadX == 0 && l.PadY == 0 {
		return geo.Box{TopLeft: topLeft, Width: l.Width, Height: l.Height}
	}
	x, y := float64(l.PadX), float64(l.PadY)
	return geo.Box{TopLeft: geo.NewPoint(topLeft.X-x, topLeft.Y-y), Width: l.Width + 2*x, Height: l.Height + 2*y}
}
