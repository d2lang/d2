package routing

import "github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"

type idealTurnAxis struct {
	isX bool
	val float64
}

// idealTurnAxes returns the midpoint axes where a route can turn between two
// node boxes without adding avoidable distance.
func idealTurnAxes(nodeA, nodeB *layoutgraph.Node) []idealTurnAxis {
	axes, n := idealTurnAxesFixed(nodeA, nodeB)
	if n == 0 {
		return []idealTurnAxis{}
	}
	out := make([]idealTurnAxis, n)
	copy(out, axes[:n])
	return out
}

func idealTurnAxesFixed(nodeA, nodeB *layoutgraph.Node) (axes [2]idealTurnAxis, n int) {
	x1 := nodeA.TopLeft.X
	y1 := nodeA.TopLeft.Y
	x1b := nodeA.TopLeft.X + nodeA.Width
	y1b := nodeA.TopLeft.Y + nodeA.Height

	x2 := nodeB.TopLeft.X
	y2 := nodeB.TopLeft.Y
	x2b := nodeB.TopLeft.X + nodeB.Width
	y2b := nodeB.TopLeft.Y + nodeB.Height

	left := x2b < x1
	right := x1b < x2
	top := y2b < y1
	bottom := y1b < y2

	switch {
	case top && left:
		axes[0] = idealTurnAxis{isX: true, val: (x1 + x2b) / 2}
		axes[1] = idealTurnAxis{isX: false, val: (y1 + y2b) / 2}
		return axes, 2
	case left && bottom:
		axes[0] = idealTurnAxis{isX: true, val: (x1 + x2b) / 2}
		axes[1] = idealTurnAxis{isX: false, val: (y2 + y1b) / 2}
		return axes, 2
	case bottom && right:
		axes[0] = idealTurnAxis{isX: true, val: (x2 + x1b) / 2}
		axes[1] = idealTurnAxis{isX: false, val: (y2 + y1b) / 2}
		return axes, 2
	case right && top:
		axes[0] = idealTurnAxis{isX: true, val: (x2 + x1b) / 2}
		axes[1] = idealTurnAxis{isX: false, val: (y1 + y2b) / 2}
		return axes, 2
	case left:
		axes[0] = idealTurnAxis{isX: true, val: (x1 + x2b) / 2}
		return axes, 1
	case right:
		axes[0] = idealTurnAxis{isX: true, val: (x2 + x1b) / 2}
		return axes, 1
	case bottom:
		axes[0] = idealTurnAxis{isX: false, val: (y2 + y1b) / 2}
		return axes, 1
	case top:
		axes[0] = idealTurnAxis{isX: false, val: (y1 + y2b) / 2}
		return axes, 1
	}

	return axes, 0
}
