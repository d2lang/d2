package labeling

import (
	"errors"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// A caption may obscure several things at once. Give each kind of
// conflict priority over any combination of the less serious ones.
const (
	gridWireConflict = 1 << iota
	gridMarkerConflict
	gridAncestorConflict
	gridFrameConflict
	gridContentConflict
)

type edgeLabelLocation struct {
	position   label.Position
	percentage float64
}

func locationOf(edge *layoutgraph.Edge) edgeLabelLocation {
	return edgeLabelLocation{edge.Label.Position, edge.LabelPercentage}
}

func (loc edgeLabelLocation) apply(edge *layoutgraph.Edge) {
	edge.Label.Position = loc.position
	edge.LabelPercentage = loc.percentage
}

type edgeLabelPlacement struct {
	edgeLabelLocation
	box       *layoutgraph.Node
	ahBoxes   [2]*layoutgraph.Node
	score     float64
	conflicts int
	blocker   *layoutgraph.Node
}

// During repair, find positions blocked by a single label, then a
// home for that label. All candidates must clear solid obstacles.
type edgeLabelAlternatives struct {
	conflicts int
	choices   []edgeLabelPlacement
}

func syncEdgeArrowheadNodes(edge *layoutgraph.Edge, ahBoxes [2]*layoutgraph.Node, arrowheadNodes map[*layoutgraph.Edge][2]*layoutgraph.Node) {
	if edge == nil || arrowheadNodes == nil {
		return
	}
	pair, ok := arrowheadNodes[edge]
	if !ok {
		return
	}
	for i := range pair {
		if pair[i] != nil && ahBoxes[i] != nil {
			pair[i].Box = ahBoxes[i].Box
			pair[i].SetShape(shape.SQUARE_TYPE)
		}
	}
}

func placeMovableEdgeLabels(g *layoutgraph.Graph, edges []*layoutgraph.Edge, obstacles, shared []*layoutgraph.Node, arrowheadNodes map[*layoutgraph.Edge][2]*layoutgraph.Node, guard *labelPlacementWorkGuard, detour GridLabelDetour) error {
	edges, err := sortLabelPlacementEdges(edges, guard)
	if err != nil {
		return err
	}
	fixed := len(obstacles)
	hints := make([]edgeLabelLocation, len(edges))
	var collisions []int
	var grid *gridLabelIndex
	remaining := guard.limit / 100
	for i, edge := range edges {
		if err := guard.step(); err != nil {
			return err
		}
		if grid == nil && len(arrowheadNodes) == 0 && len(g.Nodes) >= layoutgraph.MinIndexedGridNodes &&
			len(edges)-i >= labelBlockSize && (edge.From.GridCell || edge.To.GridCell) {
			grid, err = newGridLabelIndex(g, obstacles, guard)
			if err != nil {
				return err
			}
		}
		hints[i] = locationOf(edge)
		best, err := findBestEdgeLabelPosition(edge, g, obstacles, shared, arrowheadNodes, nil, grid, guard)
		if err == errOutsideGridWindow {
			hints[i].apply(edge)
			best, err = findBestEdgeLabelPosition(edge, g, obstacles, shared, arrowheadNodes, nil, nil, guard)
		}
		if err != nil {
			return err
		}
		// Only retry a wire conflict between siblings if the new route
		// clears the caption and leaves the neighboring lanes free.
		threshold := gridContentConflict
		if edge.From.Container == edge.To.Container && best.conflicts < gridAncestorConflict {
			if best.conflicts&gridMarkerConflict != 0 {
				threshold = gridMarkerConflict
			} else if best.conflicts == gridWireConflict {
				threshold = gridWireConflict
			}
		}
		if detour != nil && best.conflicts >= threshold && edge.From.GridCell && edge.To.GridCell && remaining > 0 && guard.used < guard.limit/2 {
			path, err := detour(edge, obstacles, threshold == gridWireConflict)
			if err != nil {
				return err
			}
			if path != nil {
				original := edge.Points
				edge.Points = path
				hints[i].apply(edge)
				trial := *guard
				trial.limit = guard.used + remaining
				trial.exhaustion = errors.New("grid label retry exhausted")
				next, err := findBestEdgeLabelPosition(edge, g, obstacles, shared, arrowheadNodes, nil, nil, &trial)
				use := err == nil && next.conflicts < threshold
				if use && threshold == gridWireConflict {
					use, err = trial.freeGridLane(g, edge)
				}
				remaining -= trial.used - guard.used
				guard.used = trial.used
				if err == trial.exhaustion {
					remaining = 0
				} else if err != nil {
					return err
				}
				if use {
					best = next
					grid = nil // the previous edge bounds no longer apply
				} else {
					edge.Points = original
				}
			}
		}
		if grid != nil {
			grid.labels.addNode(best.box)
		}
		obstacles = append(obstacles, best.box)
		best.apply(edge)
		syncEdgeArrowheadNodes(edge, best.ahBoxes, arrowheadNodes)
		if best.conflicts != 0 {
			collisions = append(collisions, i)
		}
	}
	if len(collisions) == 0 {
		return guard.check()
	}
	// Greedy placement is complete. Spend at most 1% of the normal work budget
	// resolving visible collisions, always staying inside the caller's limit.
	exhausted := errors.New("edge label repair budget exhausted")
	repair := *guard
	repair.limit = repair.used + min(guard.limit-guard.used, maxLabelPlacementWorkUnits/100)
	repair.exhaustion = exhausted
	search := edgeLabelRepair{
		graph: g, edges: edges, hints: hints,
		obstacles: obstacles, shared: shared, arrowheadNodes: arrowheadNodes, fixed: fixed, guard: &repair,
	}
	for _, i := range collisions {
		err := search.resolve(i)
		if err == exhausted {
			break
		}
		if err != nil {
			return err
		}
	}
	guard.used = repair.used
	return guard.check()
}

type edgeLabelRepair struct {
	graph             *layoutgraph.Graph
	edges             []*layoutgraph.Edge
	hints             []edgeLabelLocation
	obstacles, shared []*layoutgraph.Node
	arrowheadNodes    map[*layoutgraph.Edge][2]*layoutgraph.Node
	fixed             int // The remaining obstacle boxes correspond to edges, in placement order.
	guard             *labelPlacementWorkGuard
}

// Enumerate with the moving labels removed and all other final obstacles in
// place. An automatically chosen percentage must not pin the repair search.
func (r *edgeLabelRepair) choices(index, conflicts int, partner *layoutgraph.Node) (edgeLabelPlacement, []edgeLabelPlacement, error) {
	edge := r.edges[index]
	defer locationOf(edge).apply(edge)
	r.hints[index].apply(edge)
	own := r.obstacles[r.fixed+index]
	obstacles := make([]*layoutgraph.Node, 0, len(r.obstacles)-1)
	for _, obstacle := range r.obstacles {
		if err := r.guard.step(); err != nil {
			return edgeLabelPlacement{}, nil, err
		}
		if obstacle != own && obstacle != partner {
			obstacles = append(obstacles, obstacle)
		}
	}
	alternatives := edgeLabelAlternatives{conflicts: conflicts}
	best, err := findBestEdgeLabelPosition(edge, r.graph, obstacles, r.shared, r.arrowheadNodes, &alternatives, nil, r.guard)
	return best, alternatives.choices, err
}

func (r *edgeLabelRepair) resolve(index int) error {
	best, choices, err := r.choices(index, 1, nil)
	if err != nil {
		return err
	}
	if best.conflicts == 0 {
		best.apply(r.edges[index])
		syncEdgeArrowheadNodes(r.edges[index], best.ahBoxes, r.arrowheadNodes)
		r.obstacles[r.fixed+index] = best.box
		return nil
	}
	if len(choices) == 0 {
		return nil
	}
	blocked := make(map[*layoutgraph.Node][]edgeLabelPlacement)
	for _, c := range choices {
		blocked[c.blocker] = append(blocked[c.blocker], c)
	}
	// Reconsider the most recently placed blocker first. Fixed labels never
	// enter this loop. Commit both new locations only when both are clear.
	for j := len(r.edges) - 1; j >= 0; j-- {
		if err := r.guard.step(); err != nil {
			return err
		}
		options := blocked[r.obstacles[r.fixed+j]]
		if len(options) == 0 {
			continue
		}
		_, other, err := r.choices(j, 0, r.obstacles[r.fixed+index])
		if err != nil {
			return err
		}
		a, b, err := bestClearLabelPair(options, other, r.guard)
		if err != nil {
			return err
		}
		// A wire can pass behind text to uncover an arrowhead, a cell or another caption.
		e := r.edges[index]
		covered := e.From.GridCell && e.To.GridCell && (best.conflicts >= gridContentConflict || best.conflicts&gridMarkerConflict != 0)
		if a.box != nil && (a.conflicts+b.conflicts == 0 || covered) {
			a.apply(r.edges[index])
			b.apply(r.edges[j])
			syncEdgeArrowheadNodes(r.edges[index], a.ahBoxes, r.arrowheadNodes)
			syncEdgeArrowheadNodes(r.edges[j], b.ahBoxes, r.arrowheadNodes)
			r.obstacles[r.fixed+index], r.obstacles[r.fixed+j] = a.box, b.box
			return nil
		}
	}
	return nil
}

func placementsExactOverlap(a, b edgeLabelPlacement) bool {
	if a.box.DoesOverlapExact(b.box) {
		return true
	}
	for _, ah := range a.ahBoxes {
		if ah == nil {
			continue
		}
		if ah.DoesOverlapExact(b.box) {
			return true
		}
		for _, bh := range b.ahBoxes {
			if bh != nil && ah.DoesOverlapExact(bh) {
				return true
			}
		}
	}
	for _, bh := range b.ahBoxes {
		if bh != nil && bh.DoesOverlapExact(a.box) {
			return true
		}
	}
	return false
}

func bestClearLabelPair(choices, other []edgeLabelPlacement, guard *labelPlacementWorkGuard) (a, b edgeLabelPlacement, err error) {
	bestScore := math.Inf(1)
	fewest := math.MaxInt
	for _, prev := range other {
		for _, next := range choices {
			if err := guard.step(); err != nil {
				return a, b, err
			}
			if placementsExactOverlap(prev, next) {
				continue
			}
			score := prev.score + next.score
			if prev.box.LabelBoxesOverlap(next.box, label.PADDING) {
				score++
			}
			// Prefer a clear pair to one with a wire behind it.
			if count := prev.conflicts + next.conflicts; count < fewest || count == fewest && score < bestScore {
				fewest = count
				bestScore, a, b = score, next, prev
			}
		}
	}
	return a, b, nil
}

// Check the footprint of a caption detour against parallel runs.
// A perpendicular crossing leaves both wires visible.
func (guard *labelPlacementWorkGuard) freeGridLane(g *layoutgraph.Graph, e *layoutgraph.Edge) (bool, error) {
	const pitch = layoutgraph.FanCornerInset
	for _, o := range g.Edges {
		if err := guard.step(); err != nil {
			return false, err
		}
		if o == e || o.IsInvisible {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			if err := guard.add(1 + int64(len(o.Points))); err != nil {
				return false, err
			}
			a, b := e.Points[i-1], e.Points[i]
			for j := 1; j < len(o.Points); j++ {
				p, q := o.Points[j-1], o.Points[j]
				if a.X == b.X && p.X == q.X && math.Abs(a.X-p.X) < pitch && max(min(a.Y, b.Y), min(p.Y, q.Y)) < min(max(a.Y, b.Y), max(p.Y, q.Y)) {
					return false, nil
				}
				if a.Y == b.Y && p.Y == q.Y && math.Abs(a.Y-p.Y) < pitch && max(min(a.X, b.X), min(p.X, q.X)) < min(max(a.X, b.X), max(p.X, q.X)) {
					return false, nil
				}
			}
		}
	}
	return true, nil
}
