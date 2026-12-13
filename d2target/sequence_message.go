package d2target

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// IsSlantedMessage reports whether a sequence arrow travels between lanes at different heights.
func (c *Connection) IsSlantedMessage() bool {
	return c.isInterLaneMessage() && c.Route[0].Y != c.Route[1].Y
}

func (c *Connection) isInterLaneMessage() bool {
	return c.SequenceRole == "message" && len(c.Route) == 2 && c.Route[0] != nil && c.Route[1] != nil &&
		c.Route[0].X != c.Route[1].X
}

// Keep the caption centered at the requested lane fraction. Slide it vertically
// until its nearest corner clears the wire by gap, measured along the normal.
func (c *Connection) slantCaption(x, width, height, gap float64, bottom bool) *geo.Point {
	a, b := c.Route[0], c.Route[1]
	slope := (b.Y - a.Y) / (b.X - a.X)
	y := a.Y + slope*(x-a.X)
	offset := math.Abs(slope)*width/2 + gap*math.Hypot(1, slope)
	if bottom == (b.X > a.X) {
		y += offset
	} else {
		y -= offset + height
	}
	return geo.NewPoint(x-width/2, y)
}
