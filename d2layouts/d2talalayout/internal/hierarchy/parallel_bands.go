package hierarchy

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// A series of framed ranks can share its transverse coordinate system when
// their leaves are independent inside each frame. Contracting the frames
// before placement obscures those shared lanes.
func HasParallelBands(g *layoutgraph.Graph) bool {
	frames := g.Containers[nil]
	if len(frames) < 2 || len(g.Nodes) > 128 || len(g.Edges) > 256 || len(g.Edges) == 0 {
		return false
	}
	levels := make(map[int]bool, len(frames))
	for _, f := range frames {
		if !f.IsContainer() || len(g.Containers[f]) == 0 || f.Hierarchy == nil || f.Hierarchy != frames[0].Hierarchy || levels[f.HierarchyLevel()] || f.DesiredWidth != nil || f.DesiredHeight != nil {
			return false
		}
		levels[f.HierarchyLevel()] = true
	}
	for _, n := range g.Nodes {
		if n.FixedTopLeft != nil || n.RigidSize || len(n.Nears) > 0 || n.Sequence != nil || n.Cluster != nil || n.IsInvisible || n.Is3D || n.IsMultiple || n.Icon != nil {
			return false
		}
		if kind := n.ShapeType(); kind != "" && kind != shape.SQUARE_TYPE {
			return false
		}
		if n.Container != nil && (n.IsContainer() || n.Hierarchy != n.Container.Hierarchy || n.Label != nil && n.Label.Position.IsOutside()) {
			return false
		}
	}
	adjacent := 0
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || a.Container == nil || b.Container == nil || a.Container.HierarchyLevel() >= b.Container.HierarchyLevel() || e.IsInvisible || e.IsCurve || e.Label != nil || e.HasTableColumn() || e.HasNestedAnchor() || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return false
		}
		if b.Container.HierarchyLevel() == a.Container.HierarchyLevel()+1 {
			adjacent++
		}
	}
	return adjacent > 0
}

type bandSpan struct{ lo, hi int }

func PlaceParallelBands(ctx context.Context, g *layoutgraph.Graph, grow bool) (bool, error) {
	horizontal := g.Direction(nil).IsHorizontal()
	geom := func(n *layoutgraph.Node) (float64, float64) {
		if horizontal {
			return n.TopLeft.Y, n.Height
		}
		return n.TopLeft.X, n.Width
	}
	set := func(n *layoutgraph.Node, start, length float64) {
		if horizontal {
			n.TopLeft.Y, n.Height = start, length
		} else {
			n.TopLeft.X, n.Width = start, length
		}
	}
	frames := slices.Clone(g.Containers[nil])
	sort.SliceStable(frames, func(i, j int) bool { return frames[i].HierarchyLevel() < frames[j].HierarchyLevel() })
	cols := make([][]*layoutgraph.Node, len(frames))
	centers := map[*layoutgraph.Node]float64{}
	leadingPadding, trailingPadding := 0., 0.
	bands := 0
	for i, f := range frames {
		leaves := slices.Clone(g.Containers[f])
		sort.SliceStable(leaves, func(i, j int) bool {
			a, _ := geom(leaves[i])
			b, _ := geom(leaves[j])
			return a < b
		})
		cols[i] = leaves
		n := len(leaves)
		first, _ := geom(leaves[0])
		last, h := geom(leaves[n-1])
		top, extent := geom(f)
		leadingPadding = max(leadingPadding, first-top)
		trailingPadding = max(trailingPadding, top+extent-last-h)
		bands = max(bands, n)
		for k, l := range leaves {
			centers[l] = (float64(k) + .5) / float64(n)
		}
	}
	guard, err := limits.NewWorkGuard(ctx, "Parallel hierarchy bands", 2_000_000)
	if err != nil {
		return false, err
	}
	// Swapping neighboring leaves affects crossings only between their own
	// incident edges that travel through the same inter-frame corridor.
	neighbors := map[*layoutgraph.Node][]*layoutgraph.Node{}
	for _, e := range g.Edges {
		a, b, _ := e.DirectedEndpoints()
		if b.Container.HierarchyLevel() == a.Container.HierarchyLevel()+1 {
			neighbors[a] = append(neighbors[a], b)
			neighbors[b] = append(neighbors[b], a)
		}
	}
	for {
		changed := false
		for _, col := range cols {
			for i := 1; i < len(col); i++ {
				a, b := col[i-1], col[i]
				x, y := centers[a], centers[b]
				inversions := 0
				gain := 0.
				for _, p := range neighbors[a] {
					gain += math.Abs(x-centers[p]) - math.Abs(y-centers[p])
					for _, q := range neighbors[b] {
						if err := guard.Step(); err != nil {
							return false, err
						}
						if p.Container != q.Container {
							continue
						}
						inversions += cmp.Compare(centers[p], centers[q])
					}
				}
				for _, p := range neighbors[b] {
					gain += math.Abs(y-centers[p]) - math.Abs(x-centers[p])
				}
				if inversions > 0 || inversions == 0 && gain > 1e-8 {
					col[i-1], col[i] = b, a
					centers[a], centers[b] = y, x
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	// Represent a sparse column by consecutive bands of the denser columns.
	// The same band boundary has the same coordinate throughout the drawing.
	spans := make(map[*layoutgraph.Node]bandSpan)
	heights := make([]float64, bands)
	for _, col := range cols {
		for j, n := range col {
			from := int(math.Round(float64(j*bands) / float64(len(col))))
			to := int(math.Round(float64((j+1)*bands) / float64(len(col))))
			spans[n] = bandSpan{from, to}
			_, h := geom(n)
			per := (h - float64(to-from-1)*layoutgraph.NodeGap) / float64(to-from)
			for k := from; k < to; k++ {
				heights[k] = max(heights[k], math.Ceil(per))
			}
		}
	}
	pos := make([]float64, bands+1)
	pos[0] = leadingPadding
	for i, h := range heights {
		pos[i+1] = pos[i] + h + layoutgraph.NodeGap
	}
	baseCenter := func(n *layoutgraph.Node) float64 {
		s := spans[n]
		return (pos[s.lo] + pos[s.hi] - layoutgraph.NodeGap) / 2
	}
	grew := false
	for i, col := range cols {
		minTop, maxBottom := math.Inf(1), math.Inf(-1)
		for _, n := range col {
			_, h := geom(n)
			center := baseCenter(n)
			s := spans[n]
			if grow && !n.RigidSize && len(neighbors[n]) > 1 && (horizontal && n.DesiredHeight == nil || !horizontal && n.DesiredWidth == nil) {
				// Request only the interval needed to reach another occupied lane.
				// Stop at the existing lane boundary and preserve the sibling gap.
				need := h
				for _, peer := range neighbors[n] {
					if t := spans[peer]; max(s.lo, t.lo) < min(s.hi, t.hi) {
						peerCenter := baseCenter(peer)
						outer := 0
						for _, other := range neighbors[n] {
							if other == peer || other.Container != peer.Container {
								continue
							}
							oc := baseCenter(other)
							if (peerCenter < center && oc < peerCenter) || (peerCenter > center && oc > peerCenter) {
								outer++
							}
						}
						need = max(need, 2*(math.Abs(peerCenter-center)+float64(outer)*layoutgraph.FanCornerInset)+layoutgraph.MinArrowheadClearance)
					}
				}
				// Limit optional growth to one short side (or the minimum face budget on compact pills).
				full := min(pos[s.hi]-pos[s.lo]-layoutgraph.NodeGap, need, h+max(min(n.Width, n.Height), layoutgraph.MinFaceGrowthBudget))
				grew = grew || full > h
				h = full
			}
			top := math.Round(center - h/2)
			set(n, top, h)
			minTop = min(minTop, top)
			maxBottom = max(maxBottom, top+h)
		}
		start := minTop - leadingPadding
		extent := maxBottom - minTop + leadingPadding + trailingPadding
		if f := frames[i]; f.Label != nil && !f.Label.Position.IsOutside() {
			minExtent := f.Label.Width + 4*label.PADDING
			if horizontal {
				minExtent = f.Label.Height + 4*label.PADDING
			}
			if minExtent > extent {
				start -= math.Round((minExtent - extent) / 2)
				extent = minExtent
			}
		}
		set(frames[i], start, extent)
	}
	return !grow || grew, guard.Finish()
}
