package d2target

import (
	"cmp"
	"math"
	"math/bits"
	"slices"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const connectionIconShapeSize = 10

// MovingIconFootprint describes the artwork that a primary caption must clear.
// A stopped stream keeps its footprint while its last icons finish traveling.
type MovingIconFootprint uint8

const (
	noMovingIcon MovingIconFootprint = iota
	movingCircle
	movingImage
	movingPolygon
	movingTallPolygon
	movingLabeledCircle
	movingLabeledPolygon
	movingLabeledTallPolygon
)

func (c *Connection) MovingIconFootprint() MovingIconFootprint {
	if c.IconAnimation == nil {
		return noMovingIcon
	}
	return c.iconFootprint()
}

// Share the icon shape switch across layout, measurement and rendering.
//
//go:noinline
func (c *Connection) iconFootprint() MovingIconFootprint {
	if c.Icon != nil {
		return movingImage
	}
	if c.IconLabel != "" {
		switch c.IconShape {
		case ConnectionIconTriangle, ShapeDiamond:
			return movingLabeledTallPolygon
		case ShapeSquare:
			return movingLabeledPolygon
		default:
			return movingLabeledCircle
		}
	}
	switch c.IconShape {
	case ConnectionIconTriangle, ShapeDiamond:
		return movingTallPolygon
	case ShapeSquare:
		return movingPolygon
	case ShapeCircle:
		return movingCircle
	}
	if c.IconAnimation != nil {
		return movingCircle
	}
	return noMovingIcon
}

func (icon MovingIconFootprint) size() int {
	switch icon {
	case movingCircle, movingPolygon:
		return connectionIconShapeSize
	case movingTallPolygon:
		return connectionTallIconSize
	case movingLabeledCircle, movingLabeledPolygon:
		return connectionLabeledIconSize
	case movingLabeledTallPolygon:
		return connectionLabeledTallIconSize
	default:
		return DEFAULT_ICON_SIZE
	}
}

// LabelTopLeft measures a candidate caption at the same position for layout and
// for painting. Inline captions retain their intentional gap in the connection.
// A layout work guard can stop the measurement by returning false from charge.
func (icon MovingIconFootprint) LabelTopLeft(c *Connection, pos label.Position, fraction, width, height float64, charge func(int64) bool) *geo.Point {
	fixedIcon := c.HasStaticIcon() && c.HasLabel()
	if fixedIcon && c.SequenceRole == "message" && len(c.Route) == 4 && (pos == label.UnlockedTop || pos == label.UnlockedBottom) {
		// A self-call anchors the icon and text together on the selected
		// horizontal leg. Follow the route normal even for a reversed loop.
		size := float64(c.IconSize())
		inset := size + CONNECTION_ICON_LABEL_GAP
		at, _ := pos.GetPointOnRoute(c.Route, c.StrokeWidth, fraction, width+inset, max(height, size))
		at.X += inset
		at.Y += max(0, size-height) / 2
		return at
	}
	var topLeft *geo.Point
	var segment int
	// A slanted message has exactly one segment. Its outside caption
	// uses the normal distance to the nearest corner. Computing a
	// generic route label first would only discard that position.
	// A full-size image can be taller than the caption, even on a flat wire.
	if !pos.IsOnEdge() && c.isInterLaneMessage() && (fixedIcon || c.Route[0].Y != c.Route[1].Y) {
		side, fraction := pos.RouteFraction(fraction)
		if side != label.UnlockedTop && side != label.UnlockedBottom {
			return nil
		}
		x := c.Route[0].X + fraction*(c.Route[1].X-c.Route[0].X)
		bottom := side == label.UnlockedBottom
		gap := label.PADDING + c.StrokeWidth/2
		topLeft = c.slantCaption(x, width, height, gap, bottom)
		if fixedIcon {
			// The fixed icon sits to the left of the text. Keep their centers
			// aligned while clearing whichever corner is closer to the wire.
			size := float64(c.IconSize())
			iconX := topLeft.X - CONNECTION_ICON_LABEL_GAP - size/2
			iconTop := c.slantCaption(iconX, size, size, gap, bottom)
			y := iconTop.Y + (size-height)/2
			if bottom == (c.Route[1].X > c.Route[0].X) {
				topLeft.Y = max(topLeft.Y, y)
			} else {
				topLeft.Y = min(topLeft.Y, y)
			}
		}
	} else {
		topLeft, segment = pos.GetPointOnRoute(c.Route, c.StrokeWidth, fraction, width, height)
		// An inline caption between two immediate turns may be shifted
		// horizontally to accommodate an icon. Keep the pair at the same
		// time on the wire and clear a flat reply leaving its lower tip.
		if topLeft != nil && pos == label.UnlockedMiddle && c.IsSlantedMessage() && c.HasLabel() {
			a, b := c.Route[0], c.Route[1]
			topLeft.Y = min((a.Y+b.Y-height)/2, max(a.Y, b.Y)-height-label.PADDING)
		}
	}
	if icon == noMovingIcon || topLeft == nil || pos.IsOnEdge() || segment < 0 {
		return topLeft
	}

	a, b := c.Route[segment], c.Route[segment+1]
	nx, ny := geo.GetUnitNormalVector(a.X, a.Y, b.X, b.Y)
	switch pos {
	case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight, label.UnlockedTop:
		nx, ny = -nx, -ny
	}
	// The primary wire sets the side and minimum normal clearance. The text
	// mask extends two units past either end of the measured caption.
	cx, cy := topLeft.X+width/2, topLeft.Y+height/2
	halfIcon := float64(icon.size()) / 2
	extent := func(x, y float64) float64 {
		x, y = math.Abs(x), math.Abs(y)
		radius := halfIcon
		if icon != movingCircle && icon != movingLabeledCircle {
			// Images and polygons stay upright inside their reserved square.
			radius *= x + y
		}
		return (width/2+2)*x + height/2*y + max(radius, c.StrokeWidth/2) + label.PADDING
	}
	normalGap := extent(nx, ny) - ((cx-a.X)*nx + (cy-a.Y)*ny)
	if normalGap > 0 {
		topLeft.X += nx * normalGap
		topLeft.Y += ny * normalGap
	}
	if len(c.Route) == 2 {
		return topLeft
	}

	// At an elbow the next leg may still cover the caption. Choose the shortest
	// slide along the wire or farther out on the chosen side. For example, a
	// caption above a horizontal run often needs to slide just past its elbow.
	center := geo.Point{X: topLeft.X + width/2, Y: topLeft.Y + height/2}
	src, dst := c.arrowheadAdjustments(c.IconLabelInsets)
	var path []geo.Point
	for point := range c.iconMotionPoints(src, dst) {
		if charge != nil && !charge(1) {
			return nil
		}
		if len(path) == 0 || path[len(path)-1] != point {
			path = append(path, point)
		}
	}
	direction := geo.Point{X: nx, Y: ny}
	distance, ok := firstIconClearance(path, center, direction, extent, charge)
	if !ok {
		return nil
	}
	if distance > 0 {
		for _, tangent := range [...]geo.Point{{X: -ny, Y: nx}, {X: ny, Y: -nx}} {
			slide, ok := firstIconClearance(path, center, tangent, extent, charge)
			if !ok {
				return nil
			}
			if slide < distance {
				distance, direction = slide, tangent
			}
		}
		topLeft.X += direction.X * distance
		topLeft.Y += direction.Y * distance
	}
	return topLeft
}

// WithIconLabelInsets resolves derived geometry for standalone render targets
// and for frames whose endpoint strokes changed after layout. The original
// board and its connections remain usable by concurrent renders.
func (d *Diagram) WithIconLabelInsets() *Diagram {
	result := d
	var widths map[string]float64
	for i := range d.Connections {
		c := &d.Connections[i]
		if c.IconAnimation == nil || c.Label == "" || len(c.Route) <= 2 || label.FromString(c.LabelPosition).IsOnEdge() {
			continue
		}
		if widths == nil {
			widths = d.shapeStrokeWidths()
		}
		insets := c.EndpointInsets(widths[c.Src], widths[c.Dst])
		if c.IconLabelInsets != insets {
			if result == d {
				copy := *d
				copy.Connections = slices.Clone(d.Connections)
				result = &copy
			}
			result.Connections[i].IconLabelInsets = insets
		}
	}
	return result
}

// Moving the caption along a ray gives one forbidden interval for each painted
// segment. Return the end of the connected interval containing the starting
// position, so separated legs on the far side of a loop do not displace it.
func firstIconClearance(path []geo.Point, center, direction geo.Point, extent func(float64, float64) float64, charge func(int64) bool) (float64, bool) {
	type interval struct{ start, end float64 }
	var later []interval
	var shift float64
	for i := 1; i < len(path); i++ {
		// Batch the guard checks without letting a long scan run uncancelled.
		if charge != nil && (i-1)%64 == 0 && !charge(int64(min(64, len(path)-i))) {
			return 0, false
		}
		p, q := path[i-1], path[i]
		lo, hi := 0., math.Inf(1)
		// The separating axes of an upright rectangle and a line segment are X,
		// Y and the segment normal. Extending each projection by the moving
		// artwork's support also clears its diagonal corners.
		clip := func(x, y float64) bool {
			from := (p.X-center.X)*x + (p.Y-center.Y)*y
			to := (q.X-center.X)*x + (q.Y-center.Y)*y
			r := extent(x, y)
			left, right := min(from, to)-r, max(from, to)+r
			speed := direction.X*x + direction.Y*y
			if math.Abs(speed) < 1e-12 {
				return left < -1e-9 && right > 1e-9
			}
			t0, t1 := left/speed, right/speed
			lo, hi = max(lo, min(t0, t1)), min(hi, max(t0, t1))
			return lo < hi
		}
		if !clip(1, 0) || !clip(0, 1) {
			continue
		}
		nx, ny := geo.GetUnitNormalVector(p.X, p.Y, q.X, q.Y)
		if !clip(nx, ny) {
			continue
		}
		if lo <= shift {
			shift = max(shift, hi)
		} else {
			later = append(later, interval{lo, hi})
		}
	}
	if shift > 0 && len(later) > 0 {
		if charge != nil && !charge(int64(len(later))*int64(bits.Len(uint(len(later))))) {
			return 0, false
		}
		xsort.SharedFunc(later, func(a, b interval) int { return cmp.Compare(a.start, b.start) })
		for _, blocked := range later {
			if blocked.start > shift {
				break
			}
			shift = max(shift, blocked.end)
		}
	}
	return shift, true
}
