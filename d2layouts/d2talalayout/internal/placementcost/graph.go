package placementcost

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
	"github.com/d2lang/d2/lib/geo"
)

const invalidEdgeLengthState uint64 = 0

// stateHash is FNV-1a (64-bit), the hash/fnv New64a function, computed
// inline: word feeds a value's eight little-endian bytes, exactly the bytes
// binary.LittleEndian.PutUint64 used to write into the hash.
type stateHash uint64

const (
	fnv64Offset stateHash = 14695981039346656037
	fnv64Prime            = 1099511628211
	// Five consecutive multiplications by the FNV prime, modulo 2^64.
	fnv64Prime5 = fnv64Prime * fnv64Prime * fnv64Prime * fnv64Prime * fnv64Prime & math.MaxUint64
)

func (h stateHash) byte(b byte) stateHash {
	return (h ^ stateHash(b)) * fnv64Prime
}

func (h stateHash) word(v uint64) stateHash {
	h = (h ^ stateHash(byte(v))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>8))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>16))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>24))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>32))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>40))) * fnv64Prime
	h = (h ^ stateHash(byte(v>>48))) * fnv64Prime
	return (h ^ stateHash(byte(v>>56))) * fnv64Prime
}

// In FNV-1a a zero byte only multiplies the running hash. An ID that fits
// in 32 bits ends in four such bytes. Fold them into the last multiply.
func (h stateHash) id(v uint64) stateHash {
	if v > math.MaxUint32 {
		return h.word(v)
	}
	h = h.byte(byte(v))
	h = h.byte(byte(v >> 8))
	h = h.byte(byte(v >> 16))
	return (h ^ stateHash(byte(v>>24))) * fnv64Prime5
}

// Small whole and half-pixel coordinates often begin with five zero bytes
// in little-endian order. Test the actual bits so signed zero, fractions,
// infinities and NaNs hash exactly as in word.
func (h stateHash) coordinate(x float64) stateHash {
	v := math.Float64bits(x)
	if v<<24 != 0 {
		return h.word(v)
	}
	h *= fnv64Prime5
	h = h.byte(byte(v >> 40))
	h = h.byte(byte(v >> 48))
	return h.byte(byte(v >> 56))
}

func placementEdgeLengthState(graph *layoutgraph.Graph, costs layoutgraph.RoutingCostState, options EdgeLengthOptions) uint64 {
	h := edgeLengthStateHeader(graph, costs, options)

	// Process nodes
	for _, n := range graph.Nodes {
		if n.TopLeft == nil {
			return invalidEdgeLengthState
		}
		h = edgeLengthStateNode(h, n)
	}

	// Process edge abductions
	for _, ea := range options.EdgeAbductions {
		h = h.word(uint64(ea.Edge.ID))
		if ea.OriginallyFrom != nil {
			h = h.word(uint64(ea.OriginallyFrom.ID))
		}
		if ea.OriginallyTo != nil {
			h = h.word(uint64(ea.OriginallyTo.ID))
		}
		if ea.CurrentTo != nil {
			h = h.word(uint64(ea.CurrentTo.ID))
		}
		if ea.CurrentFrom != nil {
			h = h.word(uint64(ea.CurrentFrom.ID))
		}
	}

	return uint64(h)
}

// edgeLengthStateHeader hashes the options and graph costs, the start of
// every EdgeLength cache key.
func edgeLengthStateHeader(graph *layoutgraph.Graph, costs layoutgraph.RoutingCostState, options EdgeLengthOptions) stateHash {
	h := fnv64Offset

	// Process booleans
	var flags byte
	if options.IncludeNodeSizes {
		flags |= 1 << 0
	}
	if options.EnforceMinimumGap {
		flags |= 1 << 1
	}
	if options.PenalizeDirection {
		flags |= 1 << 2
	}
	h = h.byte(flags)

	// Process graph costs
	h = h.word(math.Float64bits(graph.CellSize))
	h = h.word(math.Float64bits(costs.Turn))
	h = h.word(math.Float64bits(costs.NonCenterPort))
	h = h.word(math.Float64bits(costs.Crossing))
	return h
}

// edgeLengthStateNode hashes one node (TopLeft present) into a cache key.
func edgeLengthStateNode(h stateHash, n *layoutgraph.Node) stateHash {
	h = h.id(uint64(n.ID))
	h = h.coordinate(n.TopLeft.X)
	h = h.coordinate(n.TopLeft.Y)
	h = h.coordinate(n.Width)
	h = h.coordinate(n.Height)
	for _, e := range n.Edges {
		h = h.id(uint64(e.ID))
	}
	return h
}

func edgeLengthWorkerCount(nodeCount, gomaxprocs int) int {
	if nodeCount <= 0 {
		return 0
	}
	// Preserve the inexpensive sequential path for small graphs.
	if nodeCount <= 10 {
		return 1
	}
	if gomaxprocs < 1 {
		gomaxprocs = 1
	}
	return min(nodeCount, gomaxprocs)
}

// EdgeLength evaluates the graph's placement cost and may populate its
// graph-owned edge-length cache.
func EdgeLength(ctx context.Context, graph *layoutgraph.Graph, options EdgeLengthOptions) (float64, error) {
	return edgeLength(ctx, graph, options, nil)
}

func edgeLength(ctx context.Context, graph *layoutgraph.Graph, options EdgeLengthOptions, pass *EdgeLengthPass) (float64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}

	edgeLengthState := placementEdgeLengthState(graph, graph.RoutingCosts(), options)
	if edgeLengthState != invalidEdgeLengthState {
		if d, ok := graph.LookupEdgeLengthCost(edgeLengthState); ok {
			return d, nil
		}
	}

	totalSum, err := sumNodeEdgeLengths(ctx, &p, graph, options)
	if err != nil {
		return 0, err
	}

	crossings, err := graphEdgeCrossings(ctx, graph, pass)
	if err != nil {
		return 0, err
	}
	totalSum = addCrossingCost(totalSum, graph, crossings)
	if err := p.check(); err != nil {
		return 0, err
	}
	if edgeLengthState != invalidEdgeLengthState {
		graph.StoreEdgeLengthCost(edgeLengthState, totalSum)
	}

	return totalSum, nil
}

// addCrossingCost adds the crossing penalty to an EdgeLength sum. Like
// edgeLengthTermValue it is the single, non-inlined place where this sum is
// formed, so every evaluation path performs the same operations.
//
//go:noinline
func addCrossingCost(totalSum float64, graph *layoutgraph.Graph, crossings int64) float64 {
	totalSum += float64(graph.CrossingCost() * float64(crossings))
	return totalSum
}

// edgeCenters holds the centers of an edge's endpoints and their bounding box,
// computed once per count by the same Center method the pair loop used to call.
type edgeCenters struct {
	from, to               geo.Point
	minX, maxX, minY, maxY float64
}

func (a *edgeCenters) overlaps(b *edgeCenters) bool {
	return !(a.maxX < b.minX || b.maxX < a.minX || a.maxY < b.minY || b.maxY < a.minY)
}

func edgeEndpointCenter(node *layoutgraph.Node, anchor layoutgraph.NestedAnchor) geo.Point {
	return edgeEndpointCenterPtr(node, &anchor)
}

func edgeEndpointCenterPtr(node *layoutgraph.Node, anchor *layoutgraph.NestedAnchor) geo.Point {
	if anchor.Valid && !node.IsContainer() {
		return geo.Point{
			X: node.TopLeft.X + anchor.X + anchor.Width/2,
			Y: node.TopLeft.Y + anchor.Y + anchor.Height/2,
		}
	}
	return geo.Point{
		X: node.TopLeft.X + node.Width/2,
		Y: node.TopLeft.Y + node.Height/2,
	}
}

func edgeEndpointCenters(e *layoutgraph.Edge) edgeCenters {
	from := edgeEndpointCenterPtr(e.From, &e.FromAnchor)
	to := edgeEndpointCenterPtr(e.To, &e.ToAnchor)
	minX, maxX := from.X, to.X
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := from.Y, to.Y
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	return edgeCenters{
		from: from,
		to:   to,
		minX: minX,
		maxX: maxX,
		minY: minY,
		maxY: maxY,
	}
}

func sameEdgeEndpoint(n1 *layoutgraph.Node, a1 *layoutgraph.NestedAnchor, n2 *layoutgraph.Node, a2 *layoutgraph.NestedAnchor) bool {
	if n1 != n2 {
		return false
	}
	a1Valid := a1.Valid && !n1.IsContainer()
	a2Valid := a2.Valid && !n2.IsContainer()
	if a1Valid && a2Valid {
		if a1.ID != "" || a2.ID != "" {
			return a1.ID == a2.ID
		}
		return a1.X == a2.X && a1.Y == a2.Y && a1.Width == a2.Width && a1.Height == a2.Height
	}
	return true
}

func isStrictDescendant(node, ancestor *layoutgraph.Node) bool {
	return node != nil && ancestor != nil && node != ancestor && node.IsDescendantOf(ancestor)
}

// edgeCrossingScope returns the innermost container enclosing edge's endpoints.
// When one endpoint is a container and the other is its descendant, the edge
// runs inside that container rather than in the container's parent scope.
func edgeCrossingScope(e *layoutgraph.Edge) *layoutgraph.Node {
	if e.To.IsDescendantOf(e.From) {
		return e.From
	}
	if e.From.IsDescendantOf(e.To) {
		return e.To
	}
	return e.From.NearestSharedAncestor(e.To)
}

func edgesCanCross(e1, e2 *layoutgraph.Edge, scope1, scope2 *layoutgraph.Node) bool {
	if (e1.From == e2.From && sameEdgeEndpoint(e1.From, &e1.FromAnchor, e2.From, &e2.FromAnchor)) ||
		(e1.From == e2.To && sameEdgeEndpoint(e1.From, &e1.FromAnchor, e2.To, &e2.ToAnchor)) ||
		(e1.To == e2.From && sameEdgeEndpoint(e1.To, &e1.ToAnchor, e2.From, &e2.FromAnchor)) ||
		(e1.To == e2.To && sameEdgeEndpoint(e1.To, &e1.ToAnchor, e2.To, &e2.ToAnchor)) {
		return false
	}
	// An edge strictly inside container scope1 cannot cross an edge whose
	// endpoints both lie outside scope1 (including terminating on scope1's outer
	// border), because orthogonal routing keeps unrelated edges out of scope1.
	if scope1 != nil && scope1 != scope2 && !isStrictDescendant(e2.From, scope1) && !isStrictDescendant(e2.To, scope1) {
		return false
	}
	if scope2 != nil && scope2 != scope1 && !isStrictDescendant(e1.From, scope2) && !isStrictDescendant(e1.To, scope2) {
		return false
	}
	return true
}

func countEdgeCrossingsExcludingSharedNodes(p *scoringPoll, edges []*layoutgraph.Edge, scopes []*layoutgraph.Node, centers []edgeCenters) (int64, error) {
	centers = centers[:len(edges)]
	var crossings int64
	for i := 0; i < len(edges)-1; i++ {
		if err := p.at(i); err != nil {
			return 0, err
		}
		edge1 := edges[i]
		scope1 := scopes[i]
		segment1 := &centers[i]
		for j := i + 1; j < len(edges); j++ {
			if err := p.at(j - i - 1); err != nil {
				return 0, err
			}
			segment2 := &centers[j]
			if !segment1.overlaps(segment2) {
				continue
			}
			if !edgesCanCross(edge1, edges[j], scope1, scopes[j]) {
				continue
			}
			if layoutgraph.SegmentsCross(&segment1.from, &segment1.to, &segment2.from, &segment2.to) {
				crossings++
			}
		}
	}
	if err := p.check(); err != nil {
		return 0, err
	}
	return crossings, nil
}

type graphEdgeCrossingScratch struct {
	edges   []*layoutgraph.Edge
	scopes  []*layoutgraph.Node
	centers []edgeCenters
}

const maxPooledGraphEdgeCrossingEntries = 4096

var graphEdgeCrossingScratchPool = typedpool.New(func() *graphEdgeCrossingScratch {
	return &graphEdgeCrossingScratch{}
})

func putGraphEdgeCrossingScratch(scratch *graphEdgeCrossingScratch) {
	if cap(scratch.edges) > maxPooledGraphEdgeCrossingEntries ||
		cap(scratch.scopes) > maxPooledGraphEdgeCrossingEntries ||
		cap(scratch.centers) > maxPooledGraphEdgeCrossingEntries {
		return
	}
	clear(scratch.edges[:cap(scratch.edges)])
	clear(scratch.scopes[:cap(scratch.scopes)])
	scratch.edges = scratch.edges[:0]
	scratch.scopes = scratch.scopes[:0]
	scratch.centers = scratch.centers[:0]
	graphEdgeCrossingScratchPool.Put(scratch)
}

// GraphEdgeCrossings counts crossings between placed visible edges across all
// container depths that do not share an endpoint and can enter a shared scope.
func GraphEdgeCrossings(ctx context.Context, graph *layoutgraph.Graph) (int64, error) {
	return graphEdgeCrossings(ctx, graph, nil)
}

func graphEdgeCrossings(ctx context.Context, graph *layoutgraph.Graph, pass *EdgeLengthPass) (int64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	if len(graph.Edges) == 0 {
		if err := p.check(); err != nil {
			return 0, err
		}
		return 0, nil
	}

	scratch := graphEdgeCrossingScratchPool.Get()
	defer putGraphEdgeCrossingScratch(scratch)

	for i, edge := range graph.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if edge.From == nil || edge.To == nil || edge.From == edge.To || edge.From.TopLeft == nil || edge.To.TopLeft == nil || edge.IsInvisible {
			continue
		}
		scratch.edges = append(scratch.edges, edge)
		scratch.scopes = append(scratch.scopes, edgeCrossingScope(edge))
	}

	edges := scratch.edges
	if cap(scratch.centers) < len(edges) {
		scratch.centers = make([]edgeCenters, len(edges))
	}
	centers := scratch.centers[:len(edges)]
	for k, edge := range edges {
		centers[k] = edgeEndpointCenters(edge)
	}
	totalCrossings, err := pass.count(&p, edges, scratch.scopes, centers)
	if err != nil {
		return 0, err
	}

	if err := p.check(); err != nil {
		return 0, err
	}
	return totalCrossings, nil
}

// NestedAnchorCrossings counts anchor-to-anchor crossings involving at least
// one nested-anchored proxy edge. Used during seed evaluation to detect
// crossings that host-to-host placeholder routing cannot observe.
func NestedAnchorCrossings(ctx context.Context, graph *layoutgraph.Graph) (int64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	hasAnchor := false
	for i, edge := range graph.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if edge != nil && !edge.IsInvisible && edge.HasNestedAnchor() {
			hasAnchor = true
			break
		}
	}
	if !hasAnchor {
		if err := p.check(); err != nil {
			return 0, err
		}
		return 0, nil
	}

	// Bound pairwise work inside seed evaluation without pulling internal/limits
	// into the leaf placementcost package.
	const maxNestedAnchorCrossingPairs = 50_000_000
	scratch := graphEdgeCrossingScratchPool.Get()
	defer putGraphEdgeCrossingScratch(scratch)

	// Partition anchored edges before non-anchored edges so the pair scan only
	// visits pairs containing at least one anchored edge: O(A * E) rather than O(E^2).
	for i, edge := range graph.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if edge == nil || edge.From == nil || edge.To == nil || edge.From == edge.To ||
			edge.From.TopLeft == nil || edge.To.TopLeft == nil || edge.IsInvisible || !edge.HasNestedAnchor() {
			continue
		}
		scratch.edges = append(scratch.edges, edge)
		scratch.scopes = append(scratch.scopes, edgeCrossingScope(edge))
	}
	anchoredCount := len(scratch.edges)
	if anchoredCount == 0 {
		if err := p.check(); err != nil {
			return 0, err
		}
		return 0, nil
	}
	for i, edge := range graph.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if edge == nil || edge.From == nil || edge.To == nil || edge.From == edge.To ||
			edge.From.TopLeft == nil || edge.To.TopLeft == nil || edge.IsInvisible || edge.HasNestedAnchor() {
			continue
		}
		scratch.edges = append(scratch.edges, edge)
		scratch.scopes = append(scratch.scopes, edgeCrossingScope(edge))
	}
	edges := scratch.edges
	if cap(scratch.centers) < len(edges) {
		scratch.centers = make([]edgeCenters, len(edges))
	}
	centers := scratch.centers[:len(edges)]
	for k, edge := range edges {
		if err := p.at(k); err != nil {
			return 0, err
		}
		centers[k] = edgeEndpointCenters(edge)
	}
	var crossings int64
	var pairs int64
	for i := 0; i < anchoredCount; i++ {
		if err := p.at(i); err != nil {
			return 0, err
		}
		edge1 := edges[i]
		scope1 := scratch.scopes[i]
		segment1 := &centers[i]
		for j := i + 1; j < len(edges); j++ {
			if err := p.at(j - i - 1); err != nil {
				return 0, err
			}
			pairs++
			if pairs > maxNestedAnchorCrossingPairs {
				return crossings, p.check()
			}
			edge2 := edges[j]
			if !edgesCanCross(edge1, edge2, scope1, scratch.scopes[j]) {
				continue
			}
			segment2 := &centers[j]
			if layoutgraph.SegmentsCross(&segment1.from, &segment1.to, &segment2.from, &segment2.to) {
				crossings++
			}
		}
	}
	if err := p.check(); err != nil {
		return 0, err
	}
	return crossings, nil
}

// ContainerAlignmentCost scores misalignment between peer containers.
func ContainerAlignmentCost(ctx context.Context, graph *layoutgraph.Graph) (float64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	l := 0.0
	for i := 0; i < len(graph.Nodes)-1; i++ {
		if err := p.at(i); err != nil {
			return 0, err
		}
		n1 := graph.Nodes[i]
		if !n1.IsContainer() {
			continue
		}
		for j := i + 1; j < len(graph.Nodes); j++ {
			if err := p.at(j - i - 1); err != nil {
				return 0, err
			}
			n2 := graph.Nodes[j]
			if !n2.IsContainer() {
				continue
			}
			if n1.EffectiveContainer() != n2.EffectiveContainer() {
				continue
			}
			if n1.Width == n2.Width && n1.Height == n2.Height {
				if n1.TopLeft.X != n2.TopLeft.X && n1.TopLeft.Y != n2.TopLeft.Y {
					l += graph.NonCenterPortCost()
				}
			}
		}
	}
	if err := p.check(); err != nil {
		return 0, err
	}
	return l, nil
}
