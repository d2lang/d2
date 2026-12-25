package layoutgraph

import (
	"slices"

	"github.com/d2lang/d2/lib/geo"
)

// LeafSweep is the single-leaf case of PlacementRejected for many
// positions at the same rollback point. Only the top-left of the leaf
// may change between queries. No other transaction or prefilter use is
// allowed until the last query.
type LeafSweep struct {
	leaf         *Node
	boxes        []leafObstacle
	profiles     [][9]int
	gap          float64
	original     geo.Point
	skipOriginal bool
}

type leafObstacle struct {
	node                     *Node
	left, top, right, bottom float64
	maxDelta                 float64
	profile                  int
}

// PrepareLeafSweep requires a geometry transaction that only translates
// the leaf. With clusters, the caller must Rollback when done, including
// on a failed preparation. See the synchronization below.
func (t *Transaction) PrepareLeafSweep(n *Node) (LeafSweep, bool) {
	var empty LeafSweep
	if t == nil || t.Graph == nil || n == nil || n.TopLeft == nil {
		return empty, false
	}
	g, state := t.Graph, t.PriorGraphState
	// Bound the retained scratch and the one-time point ownership checks, which
	// grow with the square of the nodes.
	if state == nil || state.captureTopology || state.existingOverlaps == nil ||
		t.options.AffectContainers || len(g.Sequences) != 0 || len(g.Nodes) > 4096 ||
		n.Cluster != nil || n.Sequence != nil || n.isContainer || n.isClusterVessel || len(g.Containers[n]) != 0 {
		return empty, false
	}
	slot := state.slots.slotOf(n)
	if slot < 0 || !t.ownsTopLeft(n) || !slices.Contains(g.Nodes, n) {
		return empty, false
	}

	if len(g.Clusters) != 0 {
		// An independent top-level leaf in a flat graph cannot be read or
		// moved by cluster synchronization. Synchronize before trying its
		// translations. This gives the same geometry as Commit synchronizing
		// after each translation, even when a vessel needs resizing.
		if n.Container != nil || len(g.Containers) > 1 {
			return empty, false
		}
		for v, c := range g.Clusters {
			if v == n || c == nil || slices.Contains(c.Nodes, n) {
				return empty, false
			}
		}
		g.SyncClusters()
	}
	if g.prefilter == nil {
		g.prefilter = &placementPrefilter{}
	}
	ancestors, ok := t.prefilterAncestors(n)
	if !ok {
		return empty, false
	}
	p := g.prefilter
	clear(p.boxes)
	p.boxes = p.boxes[:0]
	p.profiles = p.profiles[:0]
	set := state.existingOverlaps
	var near []int32
	if i := set.indexOf(n); i >= 0 {
		near = set.near[i]
	}
	reuse := t.indexOrderReady && state.hasOriginalNodeOrder(g)
	for j, o := range g.Nodes {
		if o == nil {
			return empty, false
		}
		if o == n || !transactionNodeHasFiniteBox(o) || slices.Contains(ancestors, o) {
			continue
		}
		if reuse && (j >= len(t.indexOrder) || t.indexOrder[j] != o) {
			continue
		}
		if len(near) != 0 {
			if i := set.indexOf(o); i >= 0 && slices.Contains(near, int32(i)) {
				continue
			}
		}
		if !t.ownsTopLeft(o) {
			continue
		}
		deltas, maxDelta, uniform, err := n.deltaToProfile(o)
		if err != nil {
			return empty, false
		}
		x, y := o.TopLeft.X, o.TopLeft.Y
		b := leafObstacle{node: o, left: x, top: y, right: x + o.Width, bottom: y + o.Height, maxDelta: float64(maxDelta), profile: -1}
		if !uniform {
			b.profile = len(p.profiles)
			p.profiles = append(p.profiles, deltas)
		}
		p.boxes = append(p.boxes, b)
	}
	s := LeafSweep{leaf: n, boxes: p.boxes, profiles: p.profiles, gap: t.maxSafeDelta()}
	prior := state.slots.entries[slot].geometry
	if prior.topLeft.pointer != nil && n.Width == prior.width && n.Height == prior.height {
		s.original = prior.topLeft.value
		s.skipOriginal = true
	}
	return s, true
}

// Rejects checks the broad phase and the exact directional padding used
// by Commit. A false answer still requires validation of the candidate.
func (s *LeafSweep) Rejects(at geo.Point) bool {
	if s.skipOriginal && at == s.original {
		return false
	}
	n := s.leaf
	x, y := at.X, at.Y
	right, bottom := x+n.Width, y+n.Height
	if !((x-x)+(y-y)+(n.Width-n.Width)+(n.Height-n.Height)+(right-right)+(bottom-bottom) == 0 && n.Width >= 0 && n.Height >= 0) {
		return false
	}
	for i := range s.boxes {
		b := &s.boxes[i]
		if x >= b.right+b.maxDelta || right+b.maxDelta <= b.left || y >= b.bottom+b.maxDelta || bottom+b.maxDelta <= b.top {
			continue
		}
		if x > b.right+s.gap || right+s.gap < b.left || y > b.bottom+s.gap || bottom+s.gap < b.top {
			continue
		}
		if b.profile >= 0 {
			d := float64(s.profiles[b.profile][n.orientationAtPoint(b.node, &at)])
			if x >= b.right+d || right+d <= b.left || y >= b.bottom+d || bottom+d <= b.top {
				continue
			}
		}
		return true
	}
	return false
}
