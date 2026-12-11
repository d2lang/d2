package hierarchy

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// freeInterior is a container whose descendants have no connections, with
// the left edge of each of its shapes in the row placeNodesByLevel gave them,
// the room between those shapes and the container's sides, and the shapes the
// container's own connections lead to in the levels next to it.
//
// Alignment flattens containers into their shapes and hands each connection
// of a container to one of them. The shapes with no connection are held only
// by their neighbors: every alignment packs them against a different side,
// and the balanced median spreads them over the whole span between those
// neighbors. Packing cannot close the gaps between containers that belong
// to the hierarchy.
type freeInterior struct {
	shapes            []*layoutgraph.Node
	left              []float64
	padLeft, padRight float64
	neighbors         []*placementNode
}

// recordFreeInteriors must run before alignment, which moves the connections
// of a container onto its contents.
func recordFreeInteriors(byLevel map[int][]*placementNode) []freeInterior {
	var interiors []freeInterior
	var visit func(nodes []*placementNode)
	visit = func(nodes []*placementNode) {
		for _, pn := range nodes {
			if !pn.isContainer {
				continue
			}
			if !placementInteriorFree(pn) {
				visit(pn.children)
				continue
			}
			var interior freeInterior
			interior.shapes = appendInteriorShapes(pn, nil)
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, n := range interior.shapes {
				interior.left = append(interior.left, n.TopLeft.X)
				lo, hi = math.Min(lo, n.TopLeft.X), math.Max(hi, n.TopLeft.X+n.Width)
			}
			interior.padLeft = lo - pn.graphNode.TopLeft.X
			interior.padRight = pn.graphNode.TopLeft.X + pn.graphNode.Width - hi
			for _, adjacent := range []map[*placementNode]struct{}{pn.aboves, pn.belows} {
				for nb := range adjacent {
					// A long connection's waypoint is laid out again by the router.
					// Where the connection's other end lies beyond the narrowed
					// container, the router may take it out through a side.
					if !nb.isDummy {
						interior.neighbors = append(interior.neighbors, nb)
					}
				}
			}
			interiors = append(interiors, interior)
		}
	}
	for level := 0; level < len(byLevel); level++ {
		visit(byLevel[level])
	}
	return interiors
}

// placementInteriorFree reports whether container pn holds shapes and no
// connection or long-connection lane runs to any of its descendants.
func placementInteriorFree(pn *placementNode) bool {
	if !pn.isContainer || len(pn.children) == 0 {
		return false
	}
	for _, child := range pn.children {
		if child.isDummy || len(child.aboves) > 0 || len(child.belows) > 0 {
			return false
		}
		if child.isContainer && !placementInteriorFree(child) {
			return false
		}
	}
	return true
}

func appendInteriorShapes(pn *placementNode, shapes []*layoutgraph.Node) []*layoutgraph.Node {
	for _, child := range pn.children {
		if child.isContainer {
			shapes = appendInteriorShapes(child, shapes)
		} else {
			shapes = append(shapes, child.graphNode)
		}
	}
	return shapes
}

// compact puts the shapes back in their row, centered on the span alignment
// gave them. Alignment keeps the shapes of a container at least as far apart
// as their row, so the container narrows by the room alignment added and
// stays between its neighbors. Alignment placed the shapes the container
// connects to against the spread contents: when one of them would be
// centered beyond the narrowed container, its connection would have to leave
// through a side, and the contents stay as aligned.
func (f freeInterior) compact() {
	if len(f.shapes) == 0 {
		return
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	rowLo, rowHi := math.Inf(1), math.Inf(-1)
	for i, n := range f.shapes {
		lo, hi = math.Min(lo, n.TopLeft.X), math.Max(hi, n.TopLeft.X+n.Width)
		rowLo, rowHi = math.Min(rowLo, f.left[i]), math.Max(rowHi, f.left[i]+n.Width)
	}
	if rowHi-rowLo >= hi-lo-1e-6 {
		return
	}
	shift := math.Round((lo+hi)/2 - (rowLo+rowHi)/2)
	for _, nb := range f.neighbors {
		nbLo, nbHi, ok := placedSpan(nb)
		if !ok {
			continue
		}
		if center := (nbLo + nbHi) / 2; center < rowLo+shift-f.padLeft || center > rowHi+shift+f.padRight {
			return
		}
	}
	for i, n := range f.shapes {
		n.TopLeft.X = f.left[i] + shift
	}
}

// placedSpan is the extent across the flow alignment gave pn: its own for a
// shape, its shapes' for a container, whose box is fitted afterwards.
func placedSpan(pn *placementNode) (lo, hi float64, ok bool) {
	if !pn.isContainer {
		if pn.graphNode == nil || pn.graphNode.TopLeft == nil {
			return 0, 0, false
		}
		return pn.graphNode.TopLeft.X, pn.graphNode.TopLeft.X + pn.graphNode.Width, true
	}
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, n := range appendInteriorShapes(pn, nil) {
		if n == nil || n.TopLeft == nil {
			continue
		}
		lo, hi = math.Min(lo, n.TopLeft.X), math.Max(hi, n.TopLeft.X+n.Width)
	}
	return lo, hi, lo <= hi
}
