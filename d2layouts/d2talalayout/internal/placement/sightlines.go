package placement

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/packing"
	"github.com/d2lang/d2/lib/geo"
)

// PlaceSightlines edits only a private candidate. Keep other components rigid
// and let the normal packer put them back around the new drawing.
func PlaceSightlines(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	return PlaceSightlinesWithMaxArea(ctx, g, 0, nil)
}

// PlaceSightlinesWithMaxArea behaves like PlaceSightlines while constraining a
// single-component mesh search to stay within maxArea when maxArea > 0.
// If parallel is provided, it either runs all trials and joins them or
// declines the entire batch by returning false.
func PlaceSightlinesWithMaxArea(ctx context.Context, g *layoutgraph.Graph, maxArea float64, parallel func(int, func(int)) bool) (bool, error) {
	if len(g.Nodes) > 64 || len(g.Edges) > 128 {
		return false, nil
	}
	parts, owners, err := g.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, nil)
	defer owners.Restore()
	if err != nil {
		return false, err
	}
	changed := false
	for _, part := range parts {
		if len(part.Nodes) < 6 || len(part.Edges) <= len(part.Nodes) {
			continue
		}
		m := newMesh(part)
		// Count distinct neighbors. A bundle of duplicate arrows cannot turn a
		// tree or an ordinary ring into a mesh.
		if m == nil || len(m.links) <= len(m.boxes) {
			continue
		}
		partMaxArea := max(m.area(), part.Area()) * 1.1
		if len(parts) == 1 && maxArea > 0 {
			partMaxArea = maxArea
		}
		ok, err := m.search(ctx, partMaxArea, parallel)
		if err != nil {
			return false, err
		}
		if ok {
			m.apply(part)
			changed = true
		}
	}
	if changed && len(parts) > 1 {
		_, err = packing.CombineSubgraphs(ctx, g, parts, nil)
	}
	return changed, err
}

const (
	meshCornerInset = 18
	meshLaneGap     = 24
	meshPortGap     = 18
	meshPortTarget  = 28
	meshBoxGap      = 20
	meshObstaclePad = 20
)

type meshBox struct {
	x, y, w, h float64 // center and half extents
}

type meshLink struct {
	a, b  int
	edges []*layoutgraph.Edge
	p, q  geo.Point
	// The center and half extents include room for all lanes. Recompute
	// only on moves so distant pairs can skip the exact geometry tests.
	cx, cy, rx, ry float64
}

type sightMesh struct {
	coarse   bool
	boxes    []meshBox
	links    []meshLink
	incident [][]int
}

func meshFaceInset(half float64) float64 {
	return max(min(meshCornerInset, 0.45*half), .1*half)
}

func newMesh(g *layoutgraph.Graph) *sightMesh {
	m := &sightMesh{incident: make([][]int, len(g.Nodes))}
	index := make(map[*layoutgraph.Node]int)
	for i, n := range g.Nodes {
		index[n] = i
		m.boxes = append(m.boxes, meshBox{n.TopLeft.X + n.Width/2, n.TopLeft.Y + n.Height/2, n.Width / 2, n.Height / 2})
	}
	pairs := make(map[[2]int]int)
	for _, e := range g.Edges {
		a, fromOK := index[e.From]
		b, toOK := index[e.To]
		if !fromOK || !toOK || a == b {
			return nil
		}
		key := [2]int{min(a, b), max(a, b)}
		i, ok := pairs[key]
		if !ok {
			i = len(m.links)
			pairs[key] = i
			m.links = append(m.links, meshLink{a: a, b: b})
			for _, v := range key {
				m.incident[v] = append(m.incident[v], i)
			}
		}
		m.links[i].edges = append(m.links[i].edges, e)
	}
	for _, l := range m.links {
		for _, v := range []int{l.a, l.b} {
			b := m.boxes[v]
			face := max(b.w, b.h)
			if face < meshFaceInset(face)+l.spread() {
				return nil
			}
		}
	}
	return m
}

// Clamp a center ray to the usable part of its face. A multi-edge reserves
// enough width for all lanes, including the 18-unit inset at each corner.
func (a meshBox) port(b meshBox, spread, offset float64) geo.Point {
	x, y := b.x-a.x, b.y-a.y
	if x == 0 && y == 0 {
		return geo.Point{X: a.x, Y: a.y}
	}
	if math.Abs(x)*a.h >= math.Abs(y)*a.w {
		limit := max(0, a.h-meshFaceInset(a.h)-spread)
		return geo.Point{X: a.x + math.Copysign(a.w, x), Y: a.y + min(limit, max(-limit, y*a.w/math.Abs(x))) + float64(math.Copysign(1, x)*offset)}
	}
	limit := max(0, a.w-meshFaceInset(a.w)-spread)
	return geo.Point{X: a.x + min(limit, max(-limit, x*a.h/math.Abs(y))) - float64(math.Copysign(1, y)*offset), Y: a.y + math.Copysign(a.h, y)}
}

func (l meshLink) spread() float64 { return (meshLaneGap / 2) * float64(len(l.edges)-1) }

func (m *sightMesh) update(i int) {
	l := &m.links[i]
	a, b := m.boxes[l.a], m.boxes[l.b]
	if m.coarse {
		l.p = geo.Point{X: a.x, Y: a.y}
		l.q = geo.Point{X: b.x, Y: b.y}
	} else {
		l.p, l.q = a.port(b, l.spread(), 0), b.port(a, l.spread(), 0)
	}
	l.cx, l.cy = (l.p.X+l.q.X)*.5, (l.p.Y+l.q.Y)*.5
	l.rx, l.ry = math.Abs(l.q.X-l.p.X)*.5+l.spread(), math.Abs(l.q.Y-l.p.Y)*.5+l.spread()
}

func (m *sightMesh) apply(g *layoutgraph.Graph) {
	for i, n := range g.Nodes {
		b := m.boxes[i]
		n.TopLeft = &geo.Point{X: b.x - b.w, Y: b.y - b.h}
	}
	for _, l := range m.links {
		a, b := m.boxes[l.a], m.boxes[l.b]
		for i, e := range l.edges {
			offset := meshLaneGap*float64(i) - l.spread()
			p, q := a.port(b, l.spread(), offset), b.port(a, l.spread(), -offset)
			if e.From != g.Nodes[l.a] {
				p, q = q, p
			}
			e.Points = []*geo.Point{&p, &q}
		}
	}
}

// Separating axes for the swept segment and the padded rectangle.
func (l *meshLink) blocked(b meshBox, pad float64) bool {
	x, y := l.q.X-l.p.X, l.q.Y-l.p.Y
	dx, dy := b.x-l.p.X, b.y-l.p.Y
	w, h := b.w+pad, b.h+pad
	return math.Abs(dx-x*.5) <= w+math.Abs(x)*.5 && math.Abs(dy-y*.5) <= h+math.Abs(y)*.5 &&
		math.Abs(float64(x*dy)-float64(y*dx)) <= float64(w*math.Abs(y))+float64(h*math.Abs(x))
}

func (l *meshLink) near(b meshBox) bool {
	return math.Abs(l.cx-b.x) <= l.rx+b.w+meshObstaclePad && math.Abs(l.cy-b.y) <= l.ry+b.h+meshObstaclePad
}

func (l *meshLink) obstruction(b meshBox) float64 {
	if !l.blocked(b, meshObstaclePad+l.spread()) {
		return 0
	}
	if l.blocked(b, 12+l.spread()) {
		return 120
	}
	return 12
}

func (l *meshLink) crosses(k *meshLink) bool {
	x, y := l.q.X-l.p.X, l.q.Y-l.p.Y
	u, v := k.q.X-k.p.X, k.q.Y-k.p.Y
	dx, dy := k.p.X-l.p.X, k.p.Y-l.p.Y
	d := float64(x*v) - float64(y*u)
	t, s := float64(dx*v)-float64(dy*u), float64(dx*y)-float64(dy*x)
	return t*(t-d) < 0 && s*(s-d) < 0
}

func (l *meshLink) sharedPorts(k *meshLink) (geo.Point, geo.Point, int, bool) {
	var p, q geo.Point
	var sharedNode int
	switch {
	case l.a == k.a:
		p, q, sharedNode = l.p, k.p, l.a
	case l.a == k.b:
		p, q, sharedNode = l.p, k.q, l.a
	case l.b == k.a:
		p, q, sharedNode = l.q, k.p, l.b
	case l.b == k.b:
		p, q, sharedNode = l.q, k.q, l.b
	default:
		return p, q, -1, false
	}
	return p, q, sharedNode, true
}

func (a meshBox) minPortGap() float64 {
	return min(meshPortGap, max(10.0, 0.6*min(a.w, a.h)))
}

func (a meshBox) portTarget() float64 {
	return min(meshPortTarget, max(14.0, min(a.w, a.h)))
}

func (m *sightMesh) pairCost(l, k *meshLink) float64 {
	p, q, sharedNode, shared := l.sharedPorts(k)
	if !shared {
		if l.crosses(k) {
			return 36 * float64(len(l.edges)*len(k.edges))
		}
		return 0
	}
	if m.coarse {
		return 0
	}
	x, y := p.X-q.X, p.Y-q.Y
	gap := m.boxes[sharedNode].portTarget() + l.spread() + k.spread()
	square := float64(x*x) + float64(y*y)
	if square >= gap*gap {
		return 0
	}
	missing := gap - math.Sqrt(square)
	return .085 * missing * missing
}

func (a meshBox) gap(b meshBox) float64 {
	return max(math.Abs(a.x-b.x)-a.w-b.w, math.Abs(a.y-b.y)-a.h-b.h)
}

func (a meshBox) facing(p geo.Point, dx, dy float64) float64 {
	if math.Abs(p.X-a.x) >= a.w-.01 {
		return math.Abs(dx)
	}
	return math.Abs(dy)
}

func (m *sightMesh) linkCost(l *meshLink, hard float64) float64 {
	a, b := m.boxes[l.a], m.boxes[l.b]
	dx, dy := l.q.X-l.p.X, l.q.Y-l.p.Y
	length := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	// Prefer horizontal, vertical and 45-degree runs, but let visibility
	// win over angle. Penalize long outliers and grazing incidence.
	if m.coarse {
		return length * length * .000045
	}
	cost := float64(length * (.014 + float64(length*.00004)))
	x, y := math.Abs(a.x-b.x), math.Abs(a.y-b.y)
	if x*y > 0 {
		cost += 3 + float64(min(x, y, math.Abs(x-y))/max(x, y)*10) + float64(.7*l.spread())
	}
	if b.y < a.y && l.edges[0].TargetArrowhead != layoutgraph.NoArrowhead {
		cost += 2
	}
	short := max(0, 42-length)
	normal := min(a.facing(l.p, dx, dy), b.facing(l.q, dx, dy))
	required := .55
	if l.spread() > 0 {
		required = .85
	}
	return cost + float64(hard*(float64(.03*short*short)+float64(28*max(0, required-normal/max(1, length)))))
}

// Only the moved rectangle and its incident segments change. All other
// segment pairs cancel, keeping the common move linear in graph size.
func (m *sightMesh) localCost(i int, hard float64) float64 {
	boxes := m.boxes
	links := m.links
	a := boxes[i]
	penalty := 0.
	for j := range boxes {
		if i == j {
			continue
		}
		if gap := a.gap(boxes[j]); gap < 32 {
			penalty += float64(.04 * (32 - gap) * (32 - gap))
			if gap < meshBoxGap {
				penalty += 50
			}
		}
	}
	for j := range links {
		l := &links[j]
		if l.near(a) && l.a != i && l.b != i {
			penalty += l.obstruction(a)
		}
	}
	cost := m.footprint()
	for _, j := range m.incident[i] {
		l := &links[j]
		cost += m.linkCost(l, hard)
		la, lb := l.a, l.b
		for k := range boxes {
			if l.near(boxes[k]) && k != la && k != lb {
				penalty += l.obstruction(boxes[k])
			}
		}
		lcx, lcy := l.cx, l.cy
		lrx, lry := l.rx, l.ry
		for k := range links {
			other := &links[k]
			// Even two segments that miss can compete for the same port.
			if math.Abs(lcx-other.cx) > lrx+other.rx+meshPortTarget || math.Abs(lcy-other.cy) > lry+other.ry+meshPortTarget {
				continue
			}
			if k < j || other.a != i && other.b != i {
				penalty += m.pairCost(l, other)
			}
		}
	}
	return cost + float64(hard*penalty)
}

func (m *sightMesh) move(i int, b meshBox) {
	m.boxes[i] = b
	for _, j := range m.incident[i] {
		m.update(j)
	}
}

// Start a fresh trial from topology, without importing the rank and port
// choices of the orthogonal layout. Repulsion spreads unrelated nodes while
// each adjacent pair acts as one spring regardless of its multiplicity.
func (m *sightMesh) spring(rng *rand.Rand) {
	shift := make([]geo.Point, len(m.boxes))
	for i := range m.boxes {
		m.boxes[i].x = rng.Float64() * 1500
		m.boxes[i].y = rng.Float64() * 1500
	}
	for round := range 100 {
		clear(shift)
		for i, a := range m.boxes {
			for j, b := range m.boxes[:i] {
				x, y := a.x-b.x, a.y-b.y
				f := 160 * 160 / max(1, float64(x*x)+float64(y*y))
				x, y = float64(x*f), float64(y*f)
				shift[i].X += x
				shift[i].Y += y
				shift[j].X -= x
				shift[j].Y -= y
			}
		}
		for _, l := range m.links {
			a, b := m.boxes[l.a], m.boxes[l.b]
			x, y := a.x-b.x, a.y-b.y
			f := geo.Hypot(x, y) / 160
			x, y = float64(x*f), float64(y*f)
			shift[l.a].X -= x
			shift[l.a].Y -= y
			shift[l.b].X += x
			shift[l.b].Y += y
		}
		for i, d := range shift {
			f := min(.1, float64(100-round)/max(1, geo.Hypot(d.X, d.Y)))
			m.boxes[i].x += float64(d.X * f)
			m.boxes[i].y += float64(d.Y * f)
		}
	}
}

// A fixed work budget and a private random stream keep the choice independent
// of worker scheduling. Early moves can pass through obstructions. Only fully
// separated drawings compete at the end of each cooling pass.
func (m *sightMesh) crossings() int {
	n := 0
	for i := range m.links {
		for j := range i {
			if m.links[i].crosses(&m.links[j]) {
				n += len(m.links[i].edges) * len(m.links[j].edges)
			}
		}
	}
	return n
}

func (m *sightMesh) search(ctx context.Context, maxArea float64, parallel func(int, func(int)) bool) (bool, error) {
	start := slices.Clone(m.boxes)
	var best []meshBox
	bestCrossings := math.MaxInt
	bestCost := math.Inf(1)
	steps := min(18000, len(m.boxes)*410)
	// Spend the remaining work on alternative spacings on small graphs.
	// On larger meshes the cost of a move grows with the incident edge set.
	if maxArea <= 0 {
		maxArea = m.area() * 1.1
	}
	pitches := [...]float64{40, 48, 54, 38, 44, 36, 50, 42}
	n := len(pitches)
	for n > 4 && (n-1)*steps > 65000 {
		n--
	}

	// The topology and incident lists are read-only. Cooling moves boxes
	// and rewrites the segment geometry in links. Give each trial its own
	// copy of those two slices, then compare every scale in the original
	// order so ties are independent of when the workers finish.
	type trial struct {
		boxes      []meshBox
		err        error
		panicValue any
	}
	var trials [len(pitches)]trial
	concurrent := parallel != nil && parallel(n, func(run int) {
		out := &trials[run]
		// Let the optional refinement's recovery run on the calling goroutine.
		defer func() { out.panicValue = recover() }()
		local := *m
		local.boxes = slices.Clone(start)
		local.links = slices.Clone(m.links)
		out.err = local.coolTrial(ctx, run, pitches[run], steps, maxArea)
		out.boxes = local.boxes
	})
	for run, pitch := range pitches[:n] {
		var placed []meshBox
		if concurrent {
			t := trials[run]
			if t.panicValue != nil {
				panic(t.panicValue)
			}
			if t.err != nil {
				return false, t.err
			}
			placed = t.boxes
			m.coarse = false
		} else {
			copy(m.boxes, start)
			if err := m.coolTrial(ctx, run, pitch, steps, maxArea); err != nil {
				return false, err
			}
			placed = slices.Clone(m.boxes)
		}
		// Tighten spare space when the actual lanes still fit. Try a
		// little extra room too, for a near miss at a large junction.

		for _, scale := range []float64{1, .96, .92, .88, .84, .80, .76, .72, 1.05, 1.10} {
			for i, b := range placed {
				m.boxes[i].x = b.x * scale
				m.boxes[i].y = b.y * scale
			}
			for i := range m.links {
				m.update(i)
			}
			if m.area() > maxArea {
				continue
			}
			if cost := m.validCost(); !math.IsInf(cost, 1) {
				if crs := m.crossings(); crs < bestCrossings || (crs == bestCrossings && cost < bestCost) {
					bestCrossings = crs
					bestCost = cost
					best = slices.Clone(m.boxes)
				}
			}
		}
	}
	copy(m.boxes, best)
	for i := range m.links {
		m.update(i)
	}
	if best != nil {
		if err := m.align(ctx, maxArea); err != nil {
			return false, err
		}
	}
	return best != nil, nil
}

func (m *sightMesh) coolTrial(ctx context.Context, run int, pitch float64, steps int, maxArea float64) error {
	// Seed each trial independently so an upstream layout difference in
	// run 0 cannot scramble the fresh topology starts in runs 1..7.
	rng := rand.New(rand.NewPCG(uint64(run+1), 2))

	if run > 0 {
		m.spring(rng)
	}

	for i, b := range m.boxes {
		b.x = math.Round(b.x/pitch) * pitch
		b.y = math.Round(b.y/pitch) * pitch
		m.boxes[i] = b
	}
	// First solve the topology with center rays. Then open room for the
	// separate ports and refine the actual segments at a finer pitch.
	m.coarse = true
	if err := m.cool(ctx, rng, pitch, steps, 0); err != nil {
		return err
	}
	for i := range m.boxes {
		m.boxes[i].x *= 1.25
		m.boxes[i].y *= 1.25
	}
	m.coarse = false
	// The first passes can slide off the initial grid. The extra passes
	// use half of the expanded pitch to retain exact rows and columns.
	if run >= 4 {
		pitch *= .625
	} else {
		pitch *= .95
	}
	return m.cool(ctx, rng, pitch, steps, maxArea)
}

// Cooling gradually prioritizes clearance over wire length. Swaps are
// scored as two successive moves so shared costs are counted just once.
func (m *sightMesh) cool(ctx context.Context, rng *rand.Rand, pitch float64, steps int, maxArea float64) error {
	dirs := [8][2]float64{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	for i := range m.links {
		m.update(i)
	}
	areaPenalty := func(hard float64) float64 {
		if maxArea <= 0 || m.coarse {
			return 0
		}
		if over := m.area() - maxArea; over > 0 {
			return float64(over * .0002 * hard)
		}
		return 0
	}
	for step := range steps {
		if step%64 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		f := float64(step) / float64(steps)
		hard := .25 + float64(2*f*f)
		temp := 18.
		if !m.coarse {
			// Retain low-crossing topology discovered in the coarse pass while
			// still allowing local port and clearance adjustments.
			hard = .60 + float64(6*f*f)
			temp = 10
		}
		i := rng.IntN(len(m.boxes))
		old := m.boxes[i]
		b := old
		k := rng.IntN(10)
		dist := pitch
		if k < 3 {
			l := m.links[m.incident[i][rng.IntN(len(m.incident[i]))]]
			anchor := m.boxes[l.a+l.b-i]
			b.x, b.y = anchor.x, anchor.y
			dist *= float64(2 + rng.IntN(4))
		} else if k == 3 {
			dist *= 2
		}
		dir := dirs[rng.IntN(8)]
		b.x += float64(dir[0] * dist)
		b.y += float64(dir[1] * dist)
		j := rng.IntN(len(m.boxes))
		other := m.boxes[j]
		swap := k >= 8 && i != j
		if swap {
			b.x, b.y = other.x, other.y
		}
		before := m.localCost(i, hard) + areaPenalty(hard)
		m.move(i, b)
		delta := m.localCost(i, hard) + areaPenalty(hard) - before
		if swap {
			next := other
			next.x, next.y = old.x, old.y
			delta -= m.localCost(j, hard) + areaPenalty(hard)
			m.move(j, next)
			delta += m.localCost(j, hard) + areaPenalty(hard)
		}
		if delta > 0 && rng.Float64() > math.Exp(-delta/(temp*math.Exp(-6*f))) {
			m.move(i, old)
			if swap {
				m.move(j, other)
			}
		}
	}

	return nil
}

// The two grids can leave nearly horizontal or vertical links. Snap to a
// neighbor's exact axis only if the entire drawing remains clear and improves.
func (m *sightMesh) align(ctx context.Context, maxArea float64) error {
	cost := m.validCost()
	bestCrossings := m.crossings()
	for i, links := range m.incident {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, j := range links {
			l := m.links[j]
			a := m.boxes[i]
			b := m.boxes[l.a+l.b-i]
			x, y := math.Abs(a.x-b.x), math.Abs(a.y-b.y)
			if min(x, y) == 0 || min(x, y) > max(x, y)*.26 {
				continue
			}
			trial := a
			if x < y {
				trial.x = b.x
			} else {
				trial.y = b.y
			}
			m.move(i, trial)
			if next := m.validCost(); !math.IsInf(next, 1) && m.area() <= maxArea {
				if crs := m.crossings(); crs < bestCrossings || (crs == bestCrossings && next < cost) {
					bestCrossings = crs
					cost = next
					continue
				}
			}
			m.move(i, a)
		}
	}
	return nil
}

func (m *sightMesh) bounds() (float64, float64) {
	x, y, r, b := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, v := range m.boxes {
		x = min(x, v.x-v.w)
		y = min(y, v.y-v.h)
		r = max(r, v.x+v.w)
		b = max(b, v.y+v.h)
	}
	return r - x, b - y
}
func (m *sightMesh) area() float64 { w, h := m.bounds(); return float64(w * h) }
func (m *sightMesh) footprint() float64 {
	w, h := m.bounds()
	return float64(w*h*.000055) + float64(math.Abs(w-h)*.024)
}

// Validate the individual lanes after expanding each bundle. The search
// uses a padded centerline so its inner loop does not depend on multiplicity.
func (a meshBox) accepts(p, q geo.Point, length float64) bool {
	x, y := p.X-a.x, p.Y-a.y
	if math.Abs(x) >= a.w-.01 {
		return math.Abs(y) <= a.h-meshFaceInset(a.h)+.001 && (q.X-p.X)*math.Copysign(1, x) >= .45*length
	}
	return math.Abs(x) <= a.w-meshFaceInset(a.w)+.001 && (q.Y-p.Y)*math.Copysign(1, y) >= .45*length
}

func (l *meshLink) clearOf(k *meshLink) bool {
	return l.clearOfMinGap(k, 14)
}

func (l *meshLink) clearOfMinGap(k *meshLink, minGap float64) bool {
	if l.crosses(k) {
		if l.a == k.a || l.b == k.b || l.b == k.a || l.a == k.b {
			return false
		}
		x, y := l.q.X-l.p.X, l.q.Y-l.p.Y
		u, v := k.q.X-k.p.X, k.q.Y-k.p.Y
		return math.Abs(float64(x*v)-float64(y*u)) >= .5*geo.Hypot(x, y)*geo.Hypot(u, v)
	}
	return min(l.p.DistanceToLine(&k.p, &k.q), l.q.DistanceToLine(&k.p, &k.q), k.p.DistanceToLine(&l.p, &l.q), k.q.DistanceToLine(&l.p, &l.q)) >= minGap
}

func (m *sightMesh) validCost() float64 {
	cost := m.footprint()
	for i, a := range m.boxes {
		for _, b := range m.boxes[:i] {
			if a.gap(b) < meshBoxGap {
				return math.Inf(1)
			}
		}
	}
	lanes := make([]meshLink, 0, len(m.links))
	for i := range m.links {
		l := &m.links[i]
		a, b := m.boxes[l.a], m.boxes[l.b]
		cost += m.linkCost(l, 8)
		for j := range i {
			k := &m.links[j]
			if p, q, sharedNode, shared := l.sharedPorts(k); shared && geo.Hypot(p.X-q.X, p.Y-q.Y) < m.boxes[sharedNode].minPortGap()+l.spread()+k.spread() {
				return math.Inf(1)
			}
			cost += float64(8 * m.pairCost(l, k))
		}
		for lane := range l.edges {
			offset := meshLaneGap*float64(lane) - l.spread()
			p, q := a.port(b, l.spread(), offset), b.port(a, l.spread(), -offset)
			length := geo.Hypot(q.X-p.X, q.Y-p.Y)
			if length < 32 || !a.accepts(p, q, length) || !b.accepts(q, p, length) {
				return math.Inf(1)
			}
			line := meshLink{a: l.a, b: l.b, p: p, q: q}
			for k, v := range m.boxes {
				if k != l.a && k != l.b && line.blocked(v, 16) {
					return math.Inf(1)
				}
			}
			for j := range lanes {
				minGap := 14.0
				if _, _, sharedNode, shared := line.sharedPorts(&lanes[j]); shared {
					minGap = min(minGap, m.boxes[sharedNode].minPortGap())
				}
				if !line.clearOfMinGap(&lanes[j], minGap) {
					return math.Inf(1)
				}
			}
			lanes = append(lanes, line)
		}
	}
	return cost
}
