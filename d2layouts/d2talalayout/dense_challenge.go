package d2talalayout

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// The dense layered layout draws a diagram that writes
// layout: hierarchical {orthogonal: false} on itself and on every container,
// when nothing else keeps that layout out. Its drawing is compact, but it can
// cross connections or put a label in the way where the regular hierarchical
// layout, its connections curved, would not. When the dense drawing has any
// flaw that drawnFlaws counts, the diagram is small enough
// (regularMayChallenge) and its height can be measured (drawnHeight), the
// regular layout draws the diagram too, without growing any shape past its
// own size (placement.KeepShapeSizes), and Layout keeps that drawing, or that
// drawing ranked along the written direction, only if it is better
// (challengeDense): no kind of flaw more often, fewer in all, and no taller.
// The regular layout's drawing is finished only if it comes near the dense
// one before the passes that finish it (worthFinishing).

// regularMayChallenge reports whether the regular hierarchical layout draws
// the diagram to challenge the dense drawing of it. It does not from 40
// connections or 100 shapes, or on a mesh of 30 connections or more with at
// least two per shape: there the regular layout takes up to seconds, can run
// out of its limits, and its drawing bends more than the dense one nearly
// always, so it cannot replace it.
func regularMayChallenge(g *layoutgraph.Graph) bool {
	if len(g.Nodes) >= denseChallengeMaxShapes {
		return false
	}
	stats := analyzeDenseComponents(g)
	return !stats.tightMesh && stats.nonLoopEdges < denseChallengeMaxEdges
}

// drawnFlaws counts what is wrong with a drawing whose connections are
// curved, and measures its size: its area, its height as d2 renders it
// (drawnHeight), and the length of its connections (wire).
type drawnFlaws struct {
	// Main flaws: connections crossing, shapes overlapping, connection labels
	// whose text is on a shape, a label or a connection (CurveLabelCollisions),
	// connections through shapes, arrows against the written direction, and
	// bends: the turns of the connections that are not curved, such as those
	// of table columns, and the corners of curved ones (routeBends).
	crossings, overlaps             int64
	labels, through, against, bends int
	// Minor flaws: what else covers a label, as CurveLabelCollisions counts
	// it: a shape or label on the icon of a connection label (icons), a
	// connection through such an icon (struckIcons), through a container
	// label (titles), through an arrowhead label (ends), or through a label
	// or icon outside a shape, another (outside) or its own end (ownOutside);
	// and text over text or shapes, or a straight connection through it, as
	// quality.Inspect sees it.
	titles, text                                  int64
	icons, struckIcons, ends, outside, ownOutside int
	area, height, wire                            float64
}

// measureDrawn measures the drawing g: its flaws, its area and its wire, but
// not its height (measureResult).
func measureDrawn(ctx context.Context, g *layoutgraph.Graph, way geo.Orientation) (f drawnFlaws, err error) {
	defer recoverAsError("drawing measure", &err)
	for _, e := range g.Edges {
		// CurveLabelCollisions cannot check a label without a place.
		if l := e.Label; l != nil && l.Text != "" && (len(e.Points) == 0 || l.Position == label.Unset) {
			return drawnFlaws{}, errors.New("TALA drawing has a connection label without a place")
		}
	}
	m, err := quality.Inspect(ctx, g)
	if err != nil {
		return drawnFlaws{}, err
	}
	f.overlaps, f.text = m.NodeOverlaps, m.TextOcclusions
	// Nobody sees an invisible connection. quality.Inspect and
	// CurveLabelCollisions leave them out themselves.
	shown := &layoutgraph.Graph{Nodes: g.Nodes}
	for _, e := range g.Edges {
		if !e.IsInvisible {
			shown.Edges = append(shown.Edges, e)
		}
	}
	f.crossings, _, f.through, f.wire = hierarchy.CurveClearance(shown)
	hits := hierarchy.CurveLabelCollisions(g)
	f.labels, f.icons, f.struckIcons, f.titles = hits.Text, hits.Icons, hits.StruckIcons, int64(hits.Titles)
	f.ends, f.outside, f.ownOutside = hits.Ends, hits.Outside, hits.OwnOutside
	f.area, _ = layoutGraphAreas(g)
	// A route of one repeated point leaves the drawing without a size.
	if !(f.area > 0) || math.IsInf(f.area, 0) || math.IsNaN(f.wire) {
		return drawnFlaws{}, errors.New("TALA drawing has no finite size")
	}
	f.against = arrowsAgainstFlow(shown, way)
	f.bends = routeBends(shown)
	return f, nil
}

// measureResult measures the drawing r of source as measureDrawn does, and
// its height as d2 draws it (drawnHeight).
func measureResult(ctx context.Context, source *d2graph.Graph, r seedResult, way geo.Orientation) (f drawnFlaws, err error) {
	defer recoverAsError("drawing measure", &err)
	height, ok := drawnHeight(ctx, source, r)
	if !ok {
		return drawnFlaws{}, errors.New("TALA cannot measure the height of the drawing")
	}
	if f, err = measureDrawn(ctx, r.graph, way); err != nil {
		return drawnFlaws{}, err
	}
	f.height = height
	return f, nil
}

// drawnHeight is the height d2 draws the drawing r of source at: it applies r
// to source, moves source as d2 moves a step or scenario to line it up with
// the board it follows (nestedhints.WithPreviousBoard, ContinueBoard),
// exports source as d2 does after the layout, and puts source back as it was.
// d2 rounds some labels and route points by where they land, so the move can
// draw a board a pixel taller or shorter. ok is false for a drawing that does
// not apply; for one that d2 draws otherwise than source
// (nestedhints.WithChangedDrawing): a board that d2 projects to place its
// ports, junctions or cycles, a layout with room for arrowhead labels that no
// board draws, a board of an animation, or a layout that d2 draws on another
// board too, under other notes, marks, captions, label backgrounds,
// arrowhead-label outlines or 3D or multiple shapes; and for a diagram with a
// tooltip or link pinned near a shape, whose box d2 sizes with the font it
// draws with, which the layout does not know.
func drawnHeight(ctx context.Context, source *d2graph.Graph, r seedResult) (height float64, ok bool) {
	if changesDrawing(ctx) || source == nil || source.Root == nil || r.graph == nil ||
		r.bindings.objectIDs == nil || r.bindings.edgeIDs == nil || r.bindings.edgeDestinations == nil {
		return 0, false
	}
	for _, o := range source.Objects {
		if o.TooltipPosition != nil && (o.Tooltip != nil && o.Tooltip.Value != "" || o.Link != nil && o.Link.Value != "") {
			return 0, false
		}
	}
	patch, err := buildLayoutPatch(ctx, source, r.graph, r.bindings, r.sequenceEdges)
	if err != nil {
		return 0, false
	}
	restore := patch.snapshot()
	defer restore()
	patch.apply()
	if previous, shadow := previousBoard(ctx); previous != nil {
		if undo := moveAsContinued(previous, shadow, source); undo != nil {
			defer undo()
		}
	}
	return boardHeight(ctx, source)
}

// boardShadow holds, by lowercased AbsID, where d2 would draw the shapes of a
// board with its dense drawing. A layout that replaces the dense drawing of a
// board leaves its shadow to the boards that follow (nestedhints.BoardNote),
// which line up with it (ContinueBoard): d2 then moves them as it would were
// the board drawn densely, and draws a board that keeps its dense drawing
// exactly as it would without the challenge.
type boardShadow map[string]*geo.Box

// denseShadow is the shadow of source drawn with dense: dense applied to
// source and moved as ContinueBoard moves it to line it up with the board it
// follows.
func denseShadow(ctx context.Context, source *d2graph.Graph, dense seedResult) boardShadow {
	patch, err := buildLayoutPatch(ctx, source, dense.graph, dense.bindings, dense.sequenceEdges)
	if err != nil {
		return nil
	}
	restore := patch.snapshot()
	defer restore()
	patch.apply()
	if previous, shadow := previousBoard(ctx); previous != nil {
		if undo := moveAsContinued(previous, shadow, source); undo != nil {
			defer undo()
		}
	}
	s := make(boardShadow, len(source.Objects))
	for _, o := range source.Objects {
		topLeft := *o.TopLeft
		s[strings.ToLower(o.AbsID())] = geo.NewBox(&topLeft, o.Width, o.Height)
	}
	return s
}

// boardHeight is the height d2 draws g at as g is laid out now: the height of
// the bounding box of g exported as d2 exports it after the layout.
func boardHeight(ctx context.Context, g *d2graph.Graph) (height float64, ok bool) {
	var d d2target.Diagram
	if err := d2exporter.ExportInto(ctx, &d, g, nil, nil); err != nil {
		return 0, false
	}
	top, bottom := d.BoundingBox()
	return float64(bottom.Y - top.Y), bottom.Y > top.Y
}

func (f drawnFlaws) main() int64 {
	return f.crossings + f.overlaps + int64(f.labels+f.through+f.against+f.bends)
}

func (f drawnFlaws) minor() int64 {
	return f.titles + f.text + int64(f.icons+f.struckIcons+f.ends+f.outside+f.ownOutside)
}

// improvesOn reports whether a drawing with flaws f is better than one with
// flaws b: no kind of flaw more often, no taller, at most four times the
// area, and fewer main flaws, or fewer minor ones at about the same size.
func (f drawnFlaws) improvesOn(b drawnFlaws) bool {
	if f.exceeds(b, 0, 0) || f.height > b.height || f.area > 4*b.area {
		return false
	}
	return f.main() < b.main() || f.minor() < b.minor() && f.area <= 1.1*b.area && f.wire <= 1.15*b.wire
}

// exceeds reports whether f has some kind of flaw more than slack more often
// than b, or bends or arrows against the flow more than loose more often.
func (f drawnFlaws) exceeds(b drawnFlaws, slack, loose int) bool {
	s := int64(slack)
	return f.crossings > b.crossings+s || f.overlaps > b.overlaps+s || f.labels > b.labels+slack ||
		f.through > b.through+slack || f.against > b.against+loose || f.bends > b.bends+loose ||
		f.titles > b.titles+s || f.text > b.text+s || f.icons > b.icons+slack ||
		f.struckIcons > b.struckIcons+slack || f.ends > b.ends+slack || f.outside > b.outside+slack ||
		f.ownOutside > b.ownOutside+slack
}

// beats orders two drawings that both improve on a third.
func (f drawnFlaws) beats(b drawnFlaws) bool {
	if f.main() != b.main() {
		return f.main() < b.main()
	}
	if f.minor() != b.minor() {
		return f.minor() < b.minor()
	}
	return f.area < b.area
}

// writtenFlow is the way a diagram that the dense layout draws runs: the
// direction it writes, which its containers share, or down.
func writtenFlow(g *layoutgraph.Graph) geo.Orientation {
	if dir := g.Direction(nil); dir != geo.NONE {
		return dir
	}
	return geo.Bottom
}

// challengeDense returns the best of the dense drawing, whose flaws are
// denseFlaws, the regular layout's drawing of the same diagram, its
// connections curved, and that drawing ranked along the written direction
// (rankedDrawing), which can take out an arrow that the regular layout leaves
// against that direction. A drawing replaces the dense one only if it
// improves on it and can be applied to source.
func challengeDense(ctx context.Context, source *d2graph.Graph, input seedInput, dense seedResult, denseFlaws drawnFlaws, regular seedResult) (seedResult, error) {
	way := writtenFlow(input.graph)
	best, bestFlaws, improved := dense, denseFlaws, false
	probe, _ := ctx.Value(challengeProbeKey{}).(*challengeProbe)
	if probe != nil {
		probe.dense, probe.candidates, probe.kept = denseFlaws, nil, -1
	}
	consider := func(r seedResult) {
		f, err := measureResult(ctx, source, r, way)
		if err != nil {
			return
		}
		if probe != nil {
			probe.candidates = append(probe.candidates, f)
		}
		if f.improvesOn(denseFlaws) && (!improved || f.beats(bestFlaws)) {
			best, bestFlaws, improved = r, f, true
			if probe != nil {
				probe.kept = len(probe.candidates) - 1
			}
		}
	}
	consider(regular)
	if r, ok := rankedDrawing(ctx, source, input, regular.graph); ok {
		consider(r)
	}
	if note := nestedhints.NoteOf(ctx); improved && note != nil {
		note.Value = denseShadow(ctx, source, dense)
	}
	return best, ctx.Err()
}

// rankedDrawing is the dense layout's drawing of the diagram, its shapes
// ranked along the written direction from where g puts them. In a challenge,
// it keeps the shapes' sizes (placement.KeepShapeSizes), which
// considerCurvePlacement's ranking of the dense drawing does not.
func rankedDrawing(ctx context.Context, source *d2graph.Graph, input seedInput, g *layoutgraph.Graph) (seedResult, bool) {
	base, err := drawnBase(ctx, input, g)
	if err != nil || base == nil {
		return seedResult{}, false
	}
	order, nears, fixed := directedScopeInputs(source, input)
	ranked, err := engine.DirectedScopeCandidate(ctx, base, input.graph, order, nears, engine.DirectedCandidateOptions{
		Compact: true, LatestRanks: true, AlignEndpoints: true, FixedSize: fixed,
	})
	if err != nil || ranked == nil || ranked == base {
		return seedResult{}, false
	}
	applyNonOrthogonalHierarchyContainers(source, input, ranked)
	restoreWrittenDirection(input, ranked)
	r, err := evaluateSeedResult(ctx, input, ranked)
	return r, err == nil
}

// worthFinishing reports whether the regular layout's drawing regular,
// before the passes that finish it, comes near enough to the dense drawing,
// whose flaws are denseFlaws, for the challenge to go on. Finishing takes
// most of a challenge's time, and seldom turns a drawing that is not near
// into a better one. A drawing is near if, curved as the option asks, it has
// at most two more of each kind of flaw than the dense drawing, and of bends
// and arrows against the flow, which finishing often takes out, two plus a
// quarter of the connections more, up to five; or if, ranked as
// challengeDense ranks it, it has at most two more of each kind, bends and
// arrows against the flow included.
func worthFinishing(ctx context.Context, source *d2graph.Graph, input seedInput, regular seedResult, denseFlaws drawnFlaws) (near bool) {
	probe, _ := ctx.Value(challengeProbeKey{}).(*challengeProbe)
	if probe != nil {
		probe.dense, probe.previews = denseFlaws, nil
	}
	defer func() {
		if recover() != nil {
			near = false
		}
		if probe != nil && near {
			probe.finished++
		}
	}()
	way := writtenFlow(input.graph)
	nearDense := func(g *layoutgraph.Graph, loose int) bool {
		f, err := measureDrawn(ctx, g, way)
		if err != nil {
			return false
		}
		if probe != nil {
			probe.previews = append(probe.previews, f)
		}
		return !f.exceeds(denseFlaws, 2, loose)
	}
	if curved, err := layoutgraph.Clone(ctx, regular.graph); err == nil {
		applyNonOrthogonalHierarchyContainers(source, input, curved)
		if nearDense(curved, 2+min(len(input.graph.Edges)/4, 3)) {
			return true
		}
	}
	r, ok := rankedDrawing(ctx, source, input, regular.graph)
	return ok && nearDense(r.graph, 2)
}

// challengeOrKeep curves the regular layout's drawing regular as the option
// asks and runs challengeDense as a trial: if it panics or fails, and the
// caller has not stopped, the dense drawing stands.
func challengeOrKeep(ctx context.Context, source *d2graph.Graph, input seedInput, dense seedResult, denseFlaws drawnFlaws, regular seedResult) (seedResult, error) {
	return refineSeedResult(ctx, dense, func() (seedResult, error) {
		applyNonOrthogonalHierarchyContainers(source, input, regular.graph)
		return challengeDense(ctx, source, input, dense, denseFlaws, regular)
	})
}

// challengeProbeKey marks a context (tests only) whose Layout reports to the
// *challengeProbe it carries.
type challengeProbeKey struct{}

// challengeProbe observes the Layouts run in a context that carries it (tests
// only): challenges counts the dense drawings that the regular hierarchical
// layout drew to challenge, and fail, if set, stands for that layout's error;
// finished counts those whose regular drawing came near enough to be
// finished (worthFinishing). Of the last challenge, it keeps the flaws of the
// dense drawing, of each preview of the regular drawing worthFinishing
// measured, in order, and, if the regular drawing was finished, of each
// candidate challengeDense measured, in order, and the index of the
// candidate Layout kept, or -1 for the dense drawing. open names a pass
// that placement.KeepShapeSizes keeps from growing shapes and that the
// challenge lets grow them, so that a test can see its diagram reaches the
// pass: "fans" (routing.RefineSiblingFans), "visibility" or "bands" (the
// parallel-band trial that grows shapes).
type challengeProbe struct {
	challenges int
	fail       error
	finished   int
	previews   []drawnFlaws
	dense      drawnFlaws
	candidates []drawnFlaws
	kept       int
	open       string
	unmarked   bool // measure drawings that d2 changes after the layout
	inPlace    bool // measure drawings where TALA lays them out
	unshadowed bool // line boards up with the boards they follow as drawn
}

// previousBoard is the board d2 moves the board laid out in ctx to follow,
// if any (nestedhints.WithPreviousBoard), and its shadow (shadowOf), unless a
// challengeProbe in ctx measures drawings where TALA lays them out (tests
// only).
func previousBoard(ctx context.Context) (*d2graph.Graph, boardShadow) {
	if probe, ok := ctx.Value(challengeProbeKey{}).(*challengeProbe); ok && probe.inPlace {
		return nil, nil
	}
	previous, _ := nestedhints.PreviousBoard(ctx)
	return previous, shadowOf(ctx, previous)
}

// shadowOf is the shadow that the layout of previous left (boardShadow), if
// ctx carries it and no challengeProbe in ctx lines boards up with the boards
// they follow as drawn (tests only).
func shadowOf(ctx context.Context, previous *d2graph.Graph) boardShadow {
	if probe, ok := ctx.Value(challengeProbeKey{}).(*challengeProbe); ok && probe.unshadowed {
		return nil
	}
	if followed, note := nestedhints.PreviousBoard(ctx); followed == previous {
		shadow, _ := note.(boardShadow)
		return shadow
	}
	return nil
}

// changesDrawing reports whether ctx is marked by
// nestedhints.WithChangedDrawing and no challengeProbe in ctx measures such
// drawings anyway (tests only).
func changesDrawing(ctx context.Context) bool {
	if probe, ok := ctx.Value(challengeProbeKey{}).(*challengeProbe); ok && probe.unmarked {
		return false
	}
	return nestedhints.ChangesDrawing(ctx)
}

// gateOpen reports whether a challengeProbe in ctx lets the pass named gate
// grow shapes (tests only).
func gateOpen(ctx context.Context, gate string) bool {
	probe, ok := ctx.Value(challengeProbeKey{}).(*challengeProbe)
	return ok && probe.open == gate
}

// noteChallenge tells a challengeProbe in ctx that the regular layout has
// drawn a diagram to challenge the dense drawing of it, ending with err.
func noteChallenge(ctx context.Context, err error) error {
	if probe, ok := ctx.Value(challengeProbeKey{}).(*challengeProbe); ok {
		probe.challenges++
		probe.previews, probe.candidates, probe.kept = nil, nil, -1
		if probe.fail != nil {
			return probe.fail
		}
	}
	return err
}

// arrowsAgainstFlow counts the one-way connections that do not run along way
// in their scope, the lowest container holding both ends. A connection runs
// along way if its target starts where its source ends, or later, or if the
// children of the scope holding them do. Connections between children in a
// cycle in the scope do not count: one of them must run against the others.
func arrowsAgainstFlow(g *layoutgraph.Graph, way geo.Orientation) int {
	type conn struct{ from, to, a, b *layoutgraph.Node }
	byScope := map[*layoutgraph.Node][]conn{}
	var scopes []*layoutgraph.Node
	for _, e := range g.Edges {
		from, to, directed := e.DirectedEndpoints()
		if !directed || e.IsLoop() || from == to {
			continue
		}
		scope := from.NearestSharedAncestor(to)
		if scope == from || scope == to {
			continue
		}
		a, b := childInScope(from, scope), childInScope(to, scope)
		if a == nil || b == nil || a == b {
			continue
		}
		if _, ok := byScope[scope]; !ok {
			scopes = append(scopes, scope)
		}
		byScope[scope] = append(byScope[scope], conn{from, to, a, b})
	}
	along := func(u, v *layoutgraph.Node) bool {
		switch way {
		case geo.Top:
			return v.TopLeft.Y+v.Height <= u.TopLeft.Y+1
		case geo.Right:
			return v.TopLeft.X >= u.TopLeft.X+u.Width-1
		case geo.Left:
			return v.TopLeft.X+v.Width <= u.TopLeft.X+1
		}
		return v.TopLeft.Y >= u.TopLeft.Y+u.Height-1
	}
	against := 0
	for _, scope := range scopes {
		conns := byScope[scope]
		next := map[*layoutgraph.Node][]*layoutgraph.Node{}
		var children []*layoutgraph.Node
		for _, c := range conns {
			for _, n := range [2]*layoutgraph.Node{c.a, c.b} {
				if _, ok := next[n]; !ok {
					next[n] = nil
					children = append(children, n)
				}
			}
			next[c.a] = append(next[c.a], c.b)
		}
		cycle := cycleComponents(children, next)
		for _, c := range conns {
			if cycle[c.a] != cycle[c.b] && !along(c.from, c.to) && !along(c.a, c.b) {
				against++
			}
		}
	}
	return against
}

// cycleComponents numbers the strongly connected components of the graph
// that next describes (Tarjan), each by the index of its first node.
func cycleComponents(nodes []*layoutgraph.Node, next map[*layoutgraph.Node][]*layoutgraph.Node) map[*layoutgraph.Node]int {
	index, low, comp := map[*layoutgraph.Node]int{}, map[*layoutgraph.Node]int{}, map[*layoutgraph.Node]int{}
	onStack := map[*layoutgraph.Node]bool{}
	var stack []*layoutgraph.Node
	var visit func(v *layoutgraph.Node)
	visit = func(v *layoutgraph.Node) {
		index[v], low[v] = len(index), len(index)
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range next[v] {
			if _, seen := index[w]; !seen {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			comp[w] = index[v]
			if w == v {
				return
			}
		}
	}
	for _, v := range nodes {
		if _, seen := index[v]; !seen {
			visit(v)
		}
	}
	return comp
}

// routeBends counts the corners of the routes: every turn of a route that is
// not curved, and the corners of a curved one (curveCorners), such as those
// of a route that a curve falls back to, its corners rounded. Loops do not
// count: every drawing routes them alike, around their shape.
func routeBends(g *layoutgraph.Graph) int {
	bends := 0
	for _, e := range g.Edges {
		if e.IsLoop() {
			continue
		}
		if e.IsCurve {
			bends += curveCorners(e.Points)
			continue
		}
		var dx0, dy0 float64
		for i := 1; i < len(e.Points); i++ {
			dx, dy := e.Points[i].X-e.Points[i-1].X, e.Points[i].Y-e.Points[i-1].Y
			if math.Abs(dx)+math.Abs(dy) <= 1e-9 {
				continue
			}
			if cross := dx0*dy - dy0*dx; math.Abs(cross) > 1e-6*(math.Abs(dx0)+math.Abs(dy0))*(math.Abs(dx)+math.Abs(dy)) {
				bends++
			}
			dx0, dy0 = dx, dy
		}
	}
	return bends
}

// curveCorners counts the corners of a chain of cubics p0 c c p1 c c p2 ...:
// each join where the chain turns by 30 degrees or more, and each cubic whose
// ends turn by as much while both its control points sit near the corner
// where its two legs meet, at most a quarter of each leg's length from it.
// That cubic rounds a corner off, as roundedRoute does with the control
// points 95% of the way to the corner; a smooth curve keeps them about
// halfway or farther.
func curveCorners(pts []*geo.Point) int {
	if len(pts) < 4 || (len(pts)-1)%3 != 0 {
		return 0
	}
	type vec struct{ x, y float64 }
	sub := func(p, q *geo.Point) vec { return vec{p.X - q.X, p.Y - q.Y} }
	length := func(v vec) float64 { return math.Hypot(v.x, v.y) }
	turns := func(u, v vec) bool {
		lu, lv := length(u), length(v)
		return lu > 1e-9 && lv > 1e-9 && u.x*v.x+u.y*v.y <= math.Cos(math.Pi/6)*lu*lv
	}
	corners := 0
	var out vec
	for k := 0; k+3 < len(pts); k += 3 {
		a, c1, c2, b := pts[k], pts[k+1], pts[k+2], pts[k+3]
		in, end := sub(c1, a), sub(b, c2)
		if length(in) <= 1e-9 {
			in = sub(c2, a)
		}
		if length(end) <= 1e-9 {
			end = sub(b, c1)
		}
		if turns(out, in) {
			corners++
		}
		if turns(in, end) {
			// The legs meet at a + s*in = b - r*end.
			if den := in.x*end.y - in.y*end.x; math.Abs(den) > 1e-12 {
				w := sub(b, a)
				s := (w.x*end.y - w.y*end.x) / den
				corner := geo.NewPoint(a.X+s*in.x, a.Y+s*in.y)
				if length(sub(c1, corner)) <= 0.25*length(sub(a, corner)) && length(sub(c2, corner)) <= 0.25*length(sub(b, corner)) {
					corners++
				}
			}
		}
		if length(end) > 1e-9 {
			out = end
		}
	}
	return corners
}
