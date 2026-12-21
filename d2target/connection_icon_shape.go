package d2target

import (
	"errors"

	"github.com/d2lang/d2/lib/geo"
)

// The centered square reserved for the triangle and diamond includes their tips.
const (
	connectionTallIconSize           = 16
	connectionLabeledIconSize        = 24
	connectionLabeledTallIconSize    = 32
	connectionLabeledIconStrokeWidth = 1.5
	connectionLabeledIconFontSize    = 11
	connectionLabeledCircleRadius    = 11.25
)

// ValidateConnectionIconLabel accepts a single ASCII letter or one or two ASCII digits.
func ValidateConnectionIconLabel(s string) error {
	n := len(s)
	if n == 1 {
		b := s[0]
		if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
			return nil
		}
	} else if n == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9' {
		return nil
	}
	return errors.New("connection icon.label must be a single letter or one or two digits")
}

// IconBadgeStrokeWidth returns the outline width for a labeled connection icon badge.
func (c *Connection) IconBadgeStrokeWidth() float64 {
	if c.IconLabel == "" || c.Icon != nil {
		return 0
	}
	return connectionLabeledIconStrokeWidth
}

// IconCircleRadius returns the radius of a circular connection icon badge.
func (c *Connection) IconCircleRadius() float64 {
	if c.IconLabel != "" && c.Icon == nil {
		return connectionLabeledCircleRadius
	}
	return float64(c.IconSize()) / 2
}

// IconLabelFontSize returns the font size in pixels for a labeled connection icon badge.
func (c *Connection) IconLabelFontSize() int {
	return connectionLabeledIconFontSize
}

// IconLabelCenter returns the optical center for a connection icon badge's text.
func (c *Connection) IconLabelCenter(center geo.Point) geo.Point {
	if c.IconShape == ConnectionIconTriangle {
		return geo.Point{X: center.X, Y: center.Y + 5}
	}
	return center
}

// IconLabelBaseline returns the text baseline Y coordinate for a badge centered at center.
func (c *Connection) IconLabelBaseline(center geo.Point) float64 {
	at := c.IconLabelCenter(center)
	return at.Y + float64(c.IconLabelFontSize())*0.325
}

// IconPolygon returns the upright vertices of a built-in polygon with its
// filled centroid at center.
// Circles and image icons have no polygon.
func (c *Connection) IconPolygon(center geo.Point) []geo.Point {
	if c.Icon != nil {
		return nil
	}
	x, y := center.X, center.Y
	if c.IconLabel != "" {
		switch c.IconShape {
		case ShapeSquare:
			const r = 10.5
			return []geo.Point{{X: x - r, Y: y - r}, {X: x + r, Y: y - r}, {X: x + r, Y: y + r}, {X: x - r, Y: y + r}}
		case ConnectionIconTriangle:
			// Place the triangle slightly higher so its wider lower half frames 11px text cleanly.
			return []geo.Point{{X: x, Y: y - 14}, {X: x + 15, Y: y + 13}, {X: x - 15, Y: y + 13}}
		case ShapeDiamond:
			const r = 15
			return []geo.Point{{X: x, Y: y - r}, {X: x + r, Y: y}, {X: x, Y: y + r}, {X: x - r, Y: y}}
		}
		return nil
	}
	const tip = connectionTallIconSize / 2
	switch c.IconShape {
	case ShapeSquare:
		const r = connectionIconShapeSize / 2
		return []geo.Point{{X: x - r, Y: y - r}, {X: x + r, Y: y - r}, {X: x + r, Y: y + r}, {X: x - r, Y: y + r}}
	case ConnectionIconTriangle:
		// A triangle's centroid sits one third of its height above its base.
		return []geo.Point{{X: x, Y: y - tip}, {X: x + 7, Y: y + tip/2}, {X: x - 7, Y: y + tip/2}}
	case ShapeDiamond:
		return []geo.Point{{X: x, Y: y - tip}, {X: x + 6, Y: y}, {X: x, Y: y + tip}, {X: x - 6, Y: y}}
	}
	return nil
}
