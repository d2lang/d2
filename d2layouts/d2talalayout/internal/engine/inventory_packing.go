package engine

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Inventory lists a frame's immediate children in D2 declaration order.
type Inventory struct {
	Frame  layoutgraph.EntityID
	Leaves []layoutgraph.EntityID
}

// PackInventories lays out eligible lists at their measured sizes. Ancestors
// contract around the lists; unrelated subtrees translate as rigid blocks.
func PackInventories(ctx context.Context, incumbent *layoutgraph.Graph, groups []Inventory) (*layoutgraph.Graph, error) {
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(incumbent.Nodes))
	for _, n := range incumbent.Nodes {
		byID[n.ID] = n
	}
	// Derived grouping vessels can be absent from the drawing's public node
	// list. Reflow needs original boxes for every sibling it moves.
	for _, children := range incumbent.Containers {
		for _, child := range children {
			if byID[child.ID] != child {
				return incumbent, nil
			}
		}
	}
	groups = slices.DeleteFunc(groups, func(group Inventory) bool {
		frame := byID[group.Frame]
		if frame == nil || frame.IsInvisible || len(incumbent.Containers[frame]) != len(group.Leaves) {
			return true
		}
		for _, id := range group.Leaves {
			n := byID[id]
			if n == nil || n.Container != frame || n.IsContainer() || len(n.Edges) > 0 ||
				n.IsInvisible || n.Is3D || n.IsMultiple || n.Icon != nil || n.Label != nil && n.Label.Position.IsOutside() {
				return true
			}
		}
		return false
	})
	if len(groups) == 0 {
		return incumbent, nil
	}
	g, err := cloneForElastic(ctx, incumbent)
	if err != nil {
		return incumbent, err
	}
	nodes := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	packed := make(map[*layoutgraph.Node]bool, len(groups))
	for _, group := range groups {
		frame := nodes[group.Frame]
		leaves := make([]*layoutgraph.Node, len(group.Leaves))
		for i, id := range group.Leaves {
			leaves[i] = nodes[id]
		}
		wrapInventory(frame, leaves)
		packed[frame] = true
	}

	labelGaps := inventoryLabelGaps(incumbent)
	var refit func(*layoutgraph.Node) bool
	refit = func(parent *layoutgraph.Node) bool {
		if packed[parent] {
			return true
		}
		children := g.Containers[parent]
		changed := false
		for _, child := range children {
			if refit(child) {
				changed = true
			}
		}
		if !changed {
			return false
		}
		x := packInventoryAxis(children, byID, labelGaps, true)
		y := packInventoryAxis(children, byID, labelGaps, false)
		right, bottom := math.Inf(-1), math.Inf(-1)
		oldRight, oldBottom := right, bottom
		for _, n := range children {
			n.MoveWithChildren(x[n]-n.TopLeft.X, y[n]-n.TopLeft.Y)
			right = max(right, n.TopLeft.X+n.Width)
			bottom = max(bottom, n.TopLeft.Y+n.Height)
			orig := byID[n.ID]
			oldRight = max(oldRight, orig.TopLeft.X+orig.Width)
			oldBottom = max(oldBottom, orig.TopLeft.Y+orig.Height)
		}
		if parent != nil {
			orig := byID[parent.ID]
			pad := func(gap float64) float64 { return max(layoutgraph.NodeGap, min(layoutgraph.ConnectedNodeGap, gap)) }
			parent.Width = right - parent.TopLeft.X + pad(orig.TopLeft.X+orig.Width-oldRight)
			parent.Height = bottom - parent.TopLeft.Y + pad(orig.TopLeft.Y+orig.Height-oldBottom)
			if parent.Label != nil {
				parent.Width = max(parent.Width, parent.Label.Width+layoutgraph.ConnectedNodeGap)
			}
		}
		return true
	}
	refit(nil)
	if err := rerouteElasticGraph(ctx, g, false); err != nil {
		return incumbent, err
	}
	return g, nil
}

// Reserve room for a caption where its original straight route runs between
// sibling blocks. Connections may terminate inside either block.
func inventoryLabelGaps(g *layoutgraph.Graph) map[[2]*layoutgraph.Node]geo.Point {
	gaps := make(map[[2]*layoutgraph.Node]geo.Point)
	for _, e := range g.Edges {
		if e.IsInvisible || e.Label == nil || len(e.Points) < 2 || !e.IsStraight() {
			continue
		}
		a, b := e.From, e.To
		scope := a.NearestSharedAncestor(b)
		for a != nil && a.Container != scope {
			a = a.Container
		}
		for b != nil && b.Container != scope {
			b = b.Container
		}
		if a == nil || b == nil || a == b {
			continue
		}
		first, last := e.Points[0], e.Points[len(e.Points)-1]
		horizontal := first.Y == last.Y
		if !horizontal && first.X != last.X {
			continue
		}
		if horizontal && first.X > last.X || !horizontal && first.Y > last.Y {
			a, b = b, a
		}
		key := [2]*layoutgraph.Node{a, b}
		gap := gaps[key]
		if horizontal {
			gap.X = max(gap.X, e.Label.Width+2*layoutgraph.NodeGap)
		} else {
			gap.Y = max(gap.Y, e.Label.Height+2*layoutgraph.NodeGap)
		}
		gaps[key] = gap
	}
	return gaps
}

// Compact one axis without reversing the old order of sibling centers. For
// overlapping projections the other axis must keep the boxes apart. If both
// projections are disjoint, preserve separation on the axis with more room.
// This lets diagonal neighbors share a row or column after a shelf shrinks.
func packInventoryAxis(children []*layoutgraph.Node, old map[layoutgraph.EntityID]*layoutgraph.Node, labelGaps map[[2]*layoutgraph.Node]geo.Point, horizontal bool) map[*layoutgraph.Node]float64 {
	start := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.TopLeft.X
		}
		return n.TopLeft.Y
	}
	extent := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Width
		}
		return n.Height
	}
	center := func(n *layoutgraph.Node) float64 { return start(n) + extent(n)/2 }
	crossGap := func(a, b *layoutgraph.Node) float64 {
		if horizontal {
			return a.TopLeft.Y - b.TopLeft.Y - b.Height
		}
		return a.TopLeft.X - b.TopLeft.X - b.Width
	}
	order := slices.Clone(children)
	xsort.StableFunc(order, func(a, b *layoutgraph.Node) int { return cmp.Compare(center(old[a.ID]), center(old[b.ID])) })
	pos := make(map[*layoutgraph.Node]float64, len(order))
	origin, left := math.Inf(1), math.Inf(1)
	for i, n := range order {
		orig := old[n.ID]
		at := 0.
		for _, prev := range order[:i] {
			prior := old[prev.ID]
			gap := start(orig) - start(prior) - extent(prior)
			across := max(crossGap(orig, prior), crossGap(prior, orig))
			distance := min(2*layoutgraph.NodeGap, center(orig)-center(prior))
			if gap >= 0 && (across < 0 || gap > across || gap == across && horizontal) {
				labelGap := labelGaps[[2]*layoutgraph.Node{prior, orig}]
				room := labelGap.Y
				if horizontal {
					room = labelGap.X
				}
				distance = max(distance, (extent(n)+extent(prev))/2+min(max(layoutgraph.ConnectedNodeGap, room), gap))
			}
			at = max(at, pos[prev]+distance)
		}
		pos[n] = at
		left = min(left, at-extent(n)/2)
		origin = min(origin, start(orig))
	}
	for _, n := range children {
		pos[n] = origin + math.Round(pos[n]-extent(n)/2-left)
	}
	return pos
}

// Try ordered rows of every possible length. Prefer the aspect ratio of a
// compact, slightly wider than tall frame. A short row keeps the same leading
// edge as the rows above it.
func wrapInventory(frame *layoutgraph.Node, items []*layoutgraph.Node) {
	const gap = float64(layoutgraph.NodeGap)
	const padding = 1.5 * layoutgraph.NodeGap
	top, minWidth := padding, 2*padding
	if frame.Label != nil {
		top += frame.Label.Height
		minWidth += frame.Label.Width
		frame.Label.Position = label.InsideTopCenter
	}
	least := math.Inf(1)
	for cols := 1; cols <= len(items); cols++ {
		width, y := minWidth, top
		var offsets []geo.Point
		for start := 0; start < len(items); start += cols {
			row := items[start:min(start+cols, len(items))]
			x, h := padding, 0.
			for _, n := range row {
				h = max(h, n.Height)
			}
			for _, n := range row {
				offsets = append(offsets, geo.Point{X: x, Y: y + math.Floor((h-n.Height)/2)})
				x += n.Width + gap
			}
			width = max(width, x-gap+padding)
			y += h + gap
		}
		height := y - gap + padding
		score := math.Abs(math.Log(width / height / 1.35))
		if score >= least {
			continue
		}
		least = score
		frame.Width, frame.Height = width, height
		for i, off := range offsets {
			items[i].TopLeft = geo.NewPoint(frame.TopLeft.X+off.X, frame.TopLeft.Y+off.Y)
		}
	}
}
