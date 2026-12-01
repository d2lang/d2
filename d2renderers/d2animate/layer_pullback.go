package d2animate

import (
	"image"
	"math"
)

// IsLayerPullback reports whether the route travels through linked ancestors.
func IsLayerPullback(legs []LayerLeg) bool {
	if len(legs) < 2 {
		return false
	}
	for _, leg := range legs {
		if leg.Zoom.Inward {
			return false
		}
	}
	return true
}

// PullbackPosition maps route progress to a leg and its local progress. The
// easing starts and stops the whole camera move, rather than each leg.
func PullbackPosition(legCount int, progress float64) (leg int, local float64) {
	if legCount <= 0 {
		return 0, 0
	}
	t := max(0, min(progress, 1))
	travel := t * t * t * (t*(t*6-15) + 10) * float64(legCount)
	leg = min(int(travel), legCount-1)
	return leg, travel - float64(leg)
}

// Portal returns the camera's focus in its enclosing board's viewport.
func (z LayerZoom) Portal() image.Rectangle {
	if z.Focus == nil {
		return image.Rectangle{}
	}
	p := image.Pt(z.Focus.Pos.X, z.Focus.Pos.Y).Add(z.offset)
	return image.Rectangle{Min: p, Max: p.Add(image.Pt(z.Focus.Width, z.Focus.Height))}
}

// PullbackPose includes a blur radius in output pixels, independent of scale.
type PullbackPose struct {
	LayerPose
	Blur float64
}

type pullbackPortal struct {
	x, y, scale, depth float64
}

func fitPullbackPortal(viewport, portal image.Rectangle) pullbackPortal {
	ratio := min(float64(portal.Dx())/float64(max(1, viewport.Dx())), float64(portal.Dy())/float64(max(1, viewport.Dy())))
	// Limit the apparent depth of very large or very small portals. This
	// keeps the zoom moving through each layer without magnifying tiny text.
	ratio = max(1.0/8, min(ratio, 0.85))
	return pullbackPortal{
		x:     float64(portal.Min.X) - float64(viewport.Min.X) + float64(portal.Dx()-viewport.Dx())/2,
		y:     float64(portal.Min.Y) - float64(viewport.Min.Y) + float64(portal.Dy()-viewport.Dy())/2,
		scale: ratio,
		depth: -math.Log(ratio),
	}
}

// PullbackPoses returns the parent and child on the same camera. The previous
// portal is in child coordinates. The next portal is in the next ancestor's
// coordinates. Empty neighbors mark the first and last boards.
func PullbackPoses(viewport, previous, portal, next image.Rectangle, local float64) (parent, child PullbackPose) {
	t := max(0, min(local, 1))
	current := fitPullbackPortal(viewport, portal)

	// Express the neighboring camera displacements in the current parent
	// plane. Shared tangents keep the translation and log zoom velocity
	// continuous when the viewport changes to the next board's coordinates.
	fromX, fromY, fromDepth := -current.x, -current.y, current.depth
	toX, toY, toDepth := fromX, fromY, fromDepth
	if !previous.Empty() {
		p := fitPullbackPortal(viewport, previous)
		fromX, fromY = -p.x*current.scale, -p.y*current.scale
		fromDepth = p.depth
	}
	if !next.Empty() {
		n := fitPullbackPortal(viewport, next)
		toX, toY = -n.x/n.scale, -n.y/n.scale
		toDepth = n.depth
	}
	x := pullbackCurve(current.x, 0, pullbackTangent(fromX, -current.x), pullbackTangent(-current.x, toX), t)
	y := pullbackCurve(current.y, 0, pullbackTangent(fromY, -current.y), pullbackTangent(-current.y, toY), t)
	depth := pullbackCurve(current.depth, 0, -pullbackTangent(fromDepth, current.depth), -pullbackTangent(current.depth, toDepth), t)
	zoom := math.Exp(depth)
	childZoom := zoom * current.scale
	cx, cy := float64(viewport.Min.X)+float64(viewport.Dx())/2, float64(viewport.Min.Y)+float64(viewport.Dy())/2

	cross := max(0, min((t-0.12)/0.76, 1))
	cross = cross * cross * (3 - 2*cross)
	parent.LayerPose = LayerPose{Scale: zoom, DX: (1-zoom)*cx - zoom*x, DY: (1-zoom)*cy - zoom*y, Opacity: cross}
	child.LayerPose = LayerPose{Scale: childZoom, DX: (1-childZoom)*cx + zoom*(current.x-x), DY: (1-childZoom)*cy + zoom*(current.y-y), Opacity: 1 - cross}
	if t == 0 {
		child.Scale, child.DX, child.DY = 1, 0, 0
	}
	if t == 1 {
		parent.Scale, parent.DX, parent.DY = 1, 0, 0
	}

	const waypointOpacity = 0.55
	const waypointBlur = 1.2
	if !previous.Empty() {
		child.Opacity *= waypointOpacity
		child.Blur = waypointBlur
	}
	if !next.Empty() {
		parent.Opacity *= waypointOpacity
		parent.Blur = waypointBlur
	}
	return parent, child
}

// Use a monotone cubic at the join so the camera cannot overshoot a portal
// when adjacent boards differ greatly in layout or scale.
func pullbackTangent(before, after float64) float64 {
	if before == 0 || after == 0 || math.Signbit(before) != math.Signbit(after) {
		return 0
	}
	return 2 * before * after / (before + after)
}

func pullbackCurve(from, to, fromTangent, toTangent, t float64) float64 {
	t2, t3 := t*t, t*t*t
	return (2*t3-3*t2+1)*from + (t3-2*t2+t)*fromTangent + (-2*t3+3*t2)*to + (t3-t2)*toTangent
}
