package placement

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"sync"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/proximity"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

const maxPlacementMemoEntries = 512

type placementMemoKey struct{}

// placementMemo caches the exact pre-settleHerds outcome of
// placeNodesOrthogonally within a single top-level Layout call. Re-layout
// trials (considerHerdRows, considerPrescaleTrim, considerElasticStretch,
// considerInterfaceAnchors, considerCompactHierarchy, considerDirectedScopes,
// considerLayoutAlternatives) re-run Place on identical or partially unchanged
// containers; any subgraph whose complete canonical input key matches restores
// its exact node/descendant coordinates, dimensions, routing costs, and
// transaction work delta in microseconds instead of repeating annealing.
type placementMemo struct {
	mu      sync.RWMutex
	entries map[string]*placementMemoEntry
}

type savedNodeGeom struct {
	x, y, w, h float64
}

type placementMemoEntry struct {
	nodes          []savedNodeGeom
	descendants    []savedNodeGeom
	costs          layoutgraph.RoutingCostState
	txWorkDelta    int64
	anchored       bool
	idle           bool
	staggeredKnown bool
	staggered      bool
}

// WithPlacementMemo attaches a fresh per-Layout placement memo to ctx unless
// one is already present.
func WithPlacementMemo(ctx context.Context) context.Context {
	if ctx.Value(placementMemoKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, placementMemoKey{}, &placementMemo{
		entries: make(map[string]*placementMemoEntry, 16),
	})
}

func placementMemoFromContext(ctx context.Context) *placementMemo {
	memo, _ := ctx.Value(placementMemoKey{}).(*placementMemo)
	return memo
}

func (m *placementMemo) lookup(key string) (*placementMemoEntry, bool) {
	m.mu.RLock()
	entry, ok := m.entries[key]
	m.mu.RUnlock()
	return entry, ok
}

func (m *placementMemo) store(key string, entry *placementMemoEntry) {
	m.mu.Lock()
	if len(m.entries) < maxPlacementMemoEntries {
		if existing, ok := m.entries[key]; !ok || (!existing.staggeredKnown && entry.staggeredKnown) {
			m.entries[key] = entry
		}
	}
	m.mu.Unlock()
}

// Build directly into the immutable key. These writes occur at many
// sites in the graph traversal. Keep a single copy of each grow path.
type memoKeyWriter struct {
	buf strings.Builder
}

//go:noinline
func (w *memoKeyWriter) u8(v uint8) {
	w.buf.WriteByte(v)
}

func (w *memoKeyWriter) b(v bool) {
	if v {
		w.u8(1)
	} else {
		w.u8(0)
	}
}

//go:noinline
func (w *memoKeyWriter) u32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	w.buf.Write(b[:])
}

//go:noinline
func (w *memoKeyWriter) u64(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	w.buf.Write(b[:])
}

func (w *memoKeyWriter) f64(v float64) {
	w.u64(math.Float64bits(v))
}

func (w *memoKeyWriter) str(s string) {
	w.u32(uint32(len(s)))
	w.buf.WriteString(s)
}

func (w *memoKeyWriter) pt(p *geo.Point) {
	if p == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.f64(p.X)
	w.f64(p.Y)
}

func (w *memoKeyWriter) optF64(p *float64) {
	if p == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.f64(*p)
}

func (w *memoKeyWriter) optInt(p *int) {
	if p == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.u64(uint64(int64(*p)))
}

func (w *memoKeyWriter) anchor(a layoutgraph.NestedAnchor) {
	w.b(a.Valid)
	if !a.Valid {
		return
	}
	w.str(a.ID)
	w.f64(a.X)
	w.f64(a.Y)
	w.f64(a.Width)
	w.f64(a.Height)
}

func (w *memoKeyWriter) label(l *layoutgraph.Label) {
	if l == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.u32(uint32(l.Position))
	w.f64(l.Width)
	w.f64(l.Height)
	w.b(l.KeepInBody)
	w.b(l.PositionFixed())
}

func (w *memoKeyWriter) spacing(s layoutgraph.Spacing) {
	w.f64(s.Top())
	w.f64(s.Bottom())
	w.f64(s.Left())
	w.f64(s.Right())
}

func (w *memoKeyWriter) nodeID(n *layoutgraph.Node) {
	if n == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.u64(uint64(n.ID))
}

func (w *memoKeyWriter) shapeInfo(n *layoutgraph.Node) {
	if n.Shape == nil {
		w.u8(0)
		return
	}
	w.u8(1)
	w.str(n.ShapeType())
	w.u32(uint32(n.NumColumns()))
}

func (w *memoKeyWriter) edgeAbductions(abductions []*layoutgraph.EdgeAbduction) {
	w.u32(uint32(len(abductions)))
	for _, ea := range abductions {
		if ea == nil {
			w.u8(0)
			continue
		}
		w.u8(1)
		if ea.Edge != nil {
			w.u8(1)
			w.u64(uint64(ea.Edge.ID))
		} else {
			w.u8(0)
		}
		w.nodeID(ea.CurrentFrom)
		w.nodeID(ea.CurrentTo)
		for _, orig := range [2]*layoutgraph.Node{ea.OriginallyFrom, ea.OriginallyTo} {
			if orig == nil {
				w.u8(0)
				continue
			}
			w.u8(1)
			w.u64(uint64(orig.ID))
			w.pt(orig.TopLeft)
			w.f64(orig.Width)
			w.f64(orig.Height)
			w.shapeInfo(orig)
			w.nodeID(orig.Container)
		}
	}
}

func (w *memoKeyWriter) appendNestedTree(g *layoutgraph.Graph, n *layoutgraph.Node, depth int) bool {
	if depth > layoutgraph.MaxTopologyDepth {
		return false
	}
	if n.IsContainer() {
		w.u8(1)
		w.spacing(g.ContainerPadding(n, false))
		w.spacing(g.ContainerPadding(n, true))
		children := g.Containers[n]
		w.u32(uint32(len(children)))
		for _, child := range children {
			if child == nil {
				return false
			}
			w.u64(uint64(child.ID))
			w.pt(child.TopLeft)
			w.pt(child.FixedTopLeft)
			w.f64(child.Width)
			w.f64(child.Height)
			w.shapeInfo(child)
			w.b(child.IsInvisible)
			w.b(child.IsContainer())
			w.b(child.IsClusterVessel())
			w.b(g.Sequences[child] != nil)
			if !w.appendNestedTree(g, child, depth+1) {
				return false
			}
		}
	} else {
		w.u8(0)
	}
	if n.IsClusterVessel() {
		c := g.Clusters[n]
		if c == nil {
			return false
		}
		w.u8(1)
		w.str(string(c.Arrangement))
		w.str(string(c.DesiredArrangement))
		w.f64(c.Padding)
		w.b(c.FixedSize)
		w.u32(uint32(len(c.Nodes)))
		for _, cn := range c.Nodes {
			if cn == nil {
				return false
			}
			w.u64(uint64(cn.ID))
			w.pt(cn.TopLeft)
			w.pt(cn.FixedTopLeft)
			w.f64(cn.Width)
			w.f64(cn.Height)
			w.optF64(cn.DesiredWidth)
			w.optF64(cn.DesiredHeight)
			w.shapeInfo(cn)
			w.b(cn.IsInvisible)
			w.b(cn.IsContainer())
			w.b(cn.IsClusterVessel())
			w.b(g.Sequences[cn] != nil)
			if !w.appendNestedTree(g, cn, depth+1) {
				return false
			}
		}
		w.edgeAbductions(c.EdgeAbductions)
	} else {
		w.u8(0)
	}
	if seq := g.Sequences[n]; seq != nil {
		w.u8(1)
		w.u32(uint32(len(seq.Nodes)))
		for _, sn := range seq.Nodes {
			if sn == nil {
				return false
			}
			w.u64(uint64(sn.ID))
			w.pt(sn.TopLeft)
			w.f64(sn.Width)
			w.f64(sn.Height)
			w.shapeInfo(sn)
			w.b(sn.IsInvisible)
		}
		w.edgeAbductions(seq.EdgeAbductions)
	} else {
		w.u8(0)
	}
	return true
}

func captureNodeGeom(n *layoutgraph.Node) savedNodeGeom {
	if n.TopLeft != nil {
		return savedNodeGeom{x: n.TopLeft.X, y: n.TopLeft.Y, w: n.Width, h: n.Height}
	}
	return savedNodeGeom{x: math.NaN(), y: math.NaN(), w: n.Width, h: n.Height}
}

func restoreNodeGeom(n *layoutgraph.Node, s savedNodeGeom) {
	if !math.IsNaN(s.x) {
		if n.TopLeft == nil {
			n.TopLeft = geo.NewPoint(s.x, s.y)
		} else {
			n.TopLeft.X = s.x
			n.TopLeft.Y = s.y
		}
	}
	n.Width = s.w
	n.Height = s.h
}

func captureNestedGeoms(g *layoutgraph.Graph, n *layoutgraph.Node, out []savedNodeGeom) []savedNodeGeom {
	if n.IsContainer() {
		for _, child := range g.Containers[n] {
			out = append(out, captureNodeGeom(child))
			out = captureNestedGeoms(g, child, out)
		}
	}
	if n.IsClusterVessel() {
		if c := g.Clusters[n]; c != nil {
			for _, cn := range c.Nodes {
				out = append(out, captureNodeGeom(cn))
				out = captureNestedGeoms(g, cn, out)
			}
		}
	}
	if seq := g.Sequences[n]; seq != nil {
		for _, sn := range seq.Nodes {
			out = append(out, captureNodeGeom(sn))
		}
	}
	return out
}

func restoreNestedGeoms(g *layoutgraph.Graph, n *layoutgraph.Node, geoms []savedNodeGeom, idx *int) {
	if n.IsContainer() {
		for _, child := range g.Containers[n] {
			restoreNodeGeom(child, geoms[*idx])
			*idx++
			restoreNestedGeoms(g, child, geoms, idx)
		}
	}
	if n.IsClusterVessel() {
		if c := g.Clusters[n]; c != nil {
			for _, cn := range c.Nodes {
				restoreNodeGeom(cn, geoms[*idx])
				*idx++
				restoreNestedGeoms(g, cn, geoms, idx)
			}
		}
	}
	if seq := g.Sequences[n]; seq != nil {
		for _, sn := range seq.Nodes {
			restoreNodeGeom(sn, geoms[*idx])
			*idx++
		}
	}
}

func buildPlacementMemoKey(
	root *layoutgraph.Node,
	subgraph *layoutgraph.Graph,
	edgeAbductions []*layoutgraph.EdgeAbduction,
	fixed []*layoutgraph.Node,
	obstacles []geo.Box,
	seed []int64,
) (string, bool) {
	if len(subgraph.Nodes) < 2 || len(seed) == 0 {
		return "", false
	}
	for _, n := range subgraph.Nodes {
		if n == nil || n.TopLeft != nil || n.Cluster != nil || n.Sequence != nil {
			return "", false
		}
	}

	var w memoKeyWriter
	w.buf.Grow(256 + len(subgraph.Nodes)*96 + len(subgraph.Edges)*48)
	w.u64(uint64(seed[0]))
	w.b(skipIdlePasses)
	w.f64(subgraph.CellSize)
	w.b(subgraph.IsRootHierarchy)
	w.b(subgraph.IsRootOrthogonal)
	w.b(subgraph.WallBounds.Active)
	w.b(subgraph.WallBounds.Valid)
	w.f64(subgraph.WallBounds.Top)
	w.f64(subgraph.WallBounds.Bottom)
	w.f64(subgraph.WallBounds.Left)
	w.f64(subgraph.WallBounds.Right)
	if root != nil {
		w.u8(1)
		w.u64(uint64(root.ID))
		w.u32(uint32(subgraph.Direction(root)))
		w.spacing(subgraph.ContainerPadding(root, false))
		w.spacing(subgraph.ContainerPadding(root, true))
	} else {
		w.u8(0)
		w.u32(uint32(subgraph.Direction(nil)))
	}

	w.u32(uint32(len(obstacles)))
	for i := range obstacles {
		w.pt(obstacles[i].TopLeft)
		w.f64(obstacles[i].Width)
		w.f64(obstacles[i].Height)
	}

	var nearIDs []layoutgraph.EntityID
	w.u32(uint32(len(subgraph.Nodes)))
	for _, n := range subgraph.Nodes {
		w.u64(uint64(n.ID))
		w.pt(n.FixedTopLeft)
		w.f64(n.Width)
		w.f64(n.Height)
		w.shapeInfo(n)
		w.b(n.IsContainer())
		w.b(n.IsClusterVessel())
		w.b(subgraph.Sequences[n] != nil)
		w.b(n.IsInvisible)
		w.b(n.ForceHierarchy)
		w.b(n.ForceOrthogonal)
		w.b(n.Hierarchy != nil)
		w.u8(uint8(n.BoundaryWalls))
		w.u32(uint32(subgraph.Direction(n)))
		dx, dy := n.ModifierElementAdjustments()
		w.f64(dx)
		w.f64(dy)
		w.f64(n.LoopOffsets[geo.Top])
		w.f64(n.LoopOffsets[geo.Bottom])
		w.f64(n.LoopOffsets[geo.Left])
		w.f64(n.LoopOffsets[geo.Right])
		w.optF64(n.DesiredWidth)
		w.optF64(n.DesiredHeight)
		if n.HerdAssignment != nil {
			w.u8(1)
			w.u32(uint32(n.HerdAssignment.Orientation))
		} else {
			w.u8(0)
		}
		w.label(n.Label)
		if n.Icon != nil {
			w.u8(1)
			w.u32(uint32(n.Icon.Position))
			w.b(n.Icon.PositionFixed())
			w.f64(n.OutsideIconReserve())
		} else {
			w.u8(0)
		}
		w.b(n.HasWideCaptionWithFixedIcon())
		w.u32(uint32(len(subgraph.Trees[n])))

		nearIDs = nearIDs[:0]
		for peer := range n.Nears {
			if peer != nil {
				nearIDs = append(nearIDs, peer.ID)
			}
		}
		xsort.Ordered(nearIDs)
		w.u32(uint32(len(nearIDs)))
		for _, id := range nearIDs {
			w.u64(uint64(id))
		}

		sibs := subgraph.CommonUncleSiblings[n]
		w.u32(uint32(len(sibs)))
		for _, s := range sibs {
			w.nodeID(s)
		}

		w.u32(uint32(len(n.Edges)))
		for _, e := range n.Edges {
			if e != nil {
				w.u64(uint64(e.ID))
			} else {
				w.u64(0)
			}
		}

		if !w.appendNestedTree(subgraph, n, 0) {
			return "", false
		}
	}

	w.u32(uint32(len(subgraph.Edges)))
	for _, e := range subgraph.Edges {
		if e == nil {
			w.u8(0)
			continue
		}
		w.u8(1)
		w.u64(uint64(e.ID))
		w.nodeID(e.From)
		w.nodeID(e.To)
		w.str(string(e.SourceArrowhead))
		w.str(string(e.TargetArrowhead))
		w.b(e.ReversedForLayout)
		w.b(e.IsInvisible)
		w.b(e.IsNestedProxy)
		w.label(e.Label)
		w.optInt(e.FromTableColumnIndex)
		w.optInt(e.ToTableColumnIndex)
		w.anchor(e.FromAnchor)
		w.anchor(e.ToAnchor)
	}

	w.edgeAbductions(edgeAbductions)
	return w.buf.String(), true
}

func capturePlacementMemoEntry(
	subgraph *layoutgraph.Graph,
	anchored, idle bool,
	txWorkDelta int64,
) *placementMemoEntry {
	nodes := make([]savedNodeGeom, len(subgraph.Nodes))
	var descendants []savedNodeGeom
	for i, n := range subgraph.Nodes {
		nodes[i] = captureNodeGeom(n)
		descendants = captureNestedGeoms(subgraph, n, descendants)
	}
	return &placementMemoEntry{
		nodes:       nodes,
		descendants: descendants,
		costs:       subgraph.RoutingCosts(),
		txWorkDelta: txWorkDelta,
		anchored:    anchored,
		idle:        idle,
	}
}

func applyPlacementMemoEntry(
	ctx context.Context,
	root *layoutgraph.Node,
	subgraph *layoutgraph.Graph,
	edgeAbductions []*layoutgraph.EdgeAbduction,
	fixed []*layoutgraph.Node,
	obstacles []geo.Box,
	entry *placementMemoEntry,
	txGuard *limits.WorkGuard,
	sharedTxGuard bool,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if sharedTxGuard && txGuard != nil && entry.txWorkDelta > 0 {
		if err := txGuard.Add(entry.txWorkDelta); err != nil {
			return err
		}
	}
	descIdx := 0
	for i, n := range subgraph.Nodes {
		restoreNodeGeom(n, entry.nodes[i])
		restoreNestedGeoms(subgraph, n, entry.descendants, &descIdx)
	}
	subgraph.WallBounds.Active = entry.anchored
	subgraph.RestoreRoutingCosts(entry.costs)
	proximity.SyncHerdFences(subgraph)

	if !entry.idle {
		if herdRows(ctx) {
			if !entry.staggeredKnown || entry.staggered {
				sized, err := newSizedOptimizer(ctx, subgraph, root, edgeAbductions, nil, obstacles)
				if err != nil {
					return err
				}
				defer sized.release()
				if err := sized.settleHerds(ctx); err != nil {
					return err
				}
			}
		} else {
			probe, _ := ctx.Value(herdRowsProbeKey{}).(*HerdRowsProbe)
			if probe != nil && !probe.Staggered {
				if entry.staggeredKnown {
					if entry.staggered {
						probe.Staggered = true
					}
				} else {
					sized, err := newSizedOptimizer(ctx, subgraph, root, edgeAbductions, nil, obstacles)
					if err != nil {
						return err
					}
					defer sized.release()
					if err := sized.settleHerds(ctx); err != nil {
						return err
					}
				}
			}
		}
	}

	if len(fixed) > 0 {
		dx := fixed[0].FixedTopLeft.X - fixed[0].TopLeft.X
		dy := fixed[0].FixedTopLeft.Y - fixed[0].TopLeft.Y
		for _, n := range subgraph.Nodes {
			n.MoveWithChildren(dx, dy)
		}
		for _, n := range fixed {
			n.TopLeft = n.FixedTopLeft.Copy()
		}
	}
	return nil
}
