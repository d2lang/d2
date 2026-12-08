package layoutgraph

import (
	"maps"

	"github.com/d2lang/d2/lib/geo"
)

// WallMask is a bitmask of container perimeter walls toward which a child node
// has cross-container connections in an interface-anchored placement pass.
type WallMask uint8

const (
	WallTop WallMask = 1 << iota
	WallBottom
	WallLeft
	WallRight
)

func (m WallMask) Has(bit WallMask) bool {
	return m&bit != 0
}

// SingleOrientation returns the cardinal wall orientation when exactly one
// wall bit is set.
func (m WallMask) SingleOrientation() (geo.Orientation, bool) {
	switch m {
	case WallTop:
		return geo.Top, true
	case WallBottom:
		return geo.Bottom, true
	case WallLeft:
		return geo.Left, true
	case WallRight:
		return geo.Right, true
	default:
		return geo.NONE, false
	}
}

// WallBounds tracks the current container-scope bounding box for wall-anchored
// placement scoring.
type WallBounds struct {
	Active bool
	Valid  bool
	Top    float64
	Bottom float64
	Left   float64
	Right  float64
}

// HerdAssignment records the side of a container toward which a node should
// be placed, together with the uncles paired on the same and opposite sides.
// The proximity package owns the algorithms that produce and synchronize
// these assignments.
type HerdAssignment struct {
	// The whole point of herding to one side is so another herd can pair on the
	// opposite side. Keep unique counts of connected uncles on each side.
	oppositeSidePaired map[*Node]struct{}
	sameSidePaired     map[*Node]struct{}

	// Orientation is the side to herd to: TOP, LEFT, BOTTOM, or RIGHT.
	Orientation geo.Orientation

	// Val is the y-axis coordinate for TOP/BOTTOM and the x-axis coordinate for
	// LEFT/RIGHT.
	Val float64
}

func NewHerdAssignment() *HerdAssignment {
	return &HerdAssignment{
		oppositeSidePaired: make(map[*Node]struct{}),
		sameSidePaired:     make(map[*Node]struct{}),
	}
}

func (ha *HerdAssignment) Copy() *HerdAssignment {
	return &HerdAssignment{
		oppositeSidePaired: maps.Clone(ha.oppositeSidePaired),
		sameSidePaired:     maps.Clone(ha.sameSidePaired),
		Orientation:        ha.Orientation,
		Val:                ha.Val,
	}
}
