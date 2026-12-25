package d2lib

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Bound the geometry used in intersection checks.
const (
	maxTweenRoutePoints     = 128
	maxTweenDetourTemplates = 8  // Native samples to try per obstruction.
	maxTweenFrameChoices    = 12 // Bounds the comparison with the next frame.
)

// Layout engines choose routes for individual graphs. Two equally good static
// routes can be far apart on screen. Choose a path through the sampled layouts
// while both authored endpoints and each frame's obstacle geometry are known.
type tweenRouteFrame struct {
	board  *d2target.Diagram
	shapes map[string]*d2target.Shape
	edges  map[string]*d2target.Connection
	// Wires that another wire starts or ends on.
	joined map[string]bool
}

func indexTweenRoutes(board *d2target.Diagram) tweenRouteFrame {
	f := tweenRouteFrame{
		board:  board,
		shapes: gridEdgeShapeMap(board.Shapes),
		edges:  make(map[string]*d2target.Connection, len(board.Connections)),
		joined: make(map[string]bool),
	}
	for i := range board.Connections {
		c := &board.Connections[i]
		f.edges[c.ID] = c
		if c.SrcIsConnection {
			f.joined[c.Src] = true
		}
		if c.DstIsConnection {
			f.joined[c.Dst] = true
		}
	}
	return f
}

type tweenRouteSample struct {
	frame *d2target.Diagram
	edge  *d2target.Connection
	nodes tweenRouteShapePair
}

func (s tweenRouteSample) setRoute(route []*geo.Point) {
	s.setRouteWithLabel(route, "", 0)
}

func (s tweenRouteSample) setRouteWithLabel(route []*geo.Point, labelPos string, labelPct float64) {
	if slices.EqualFunc(s.edge.Route, route, (*geo.Point).Equals) {
		if labelPos != "" {
			s.edge.LabelPosition = labelPos
			s.edge.LabelPercentage = labelPct
		}
		return
	}
	// Preserve authored BorderRadius on interior bends; MotionCorners clamps
	// only short terminal legs during path emission.
	if tweenRouteNeedsMotionCorners(s.edge, route, s.nodes) {
		s.edge.MotionCorners = true
	}
	s.edge.Route = make([]*geo.Point, len(route))
	for i, p := range route {
		s.edge.Route[i] = p.Copy()
	}
	if labelPos != "" {
		s.edge.LabelPosition = labelPos
		s.edge.LabelPercentage = labelPct
	}
}

func (f tweenRouteFrame) sample(c *d2target.Connection) (tweenRouteSample, bool) {
	e := f.edges[c.ID]
	if e == nil || e.Src != c.Src || e.Dst != c.Dst || e.IsCurve || e.MotionClip != nil || e.MotionTip != "" {
		return tweenRouteSample{}, false
	}
	if !validTweenRoute(e.Route) {
		return tweenRouteSample{}, false
	}
	src, dst := f.shapes[e.Src], f.shapes[e.Dst]
	if src == dst || !tweenRoutableShape(src) || !tweenRoutableShape(dst) {
		return tweenRouteSample{}, false
	}
	return tweenRouteSample{f.board, e, tweenRouteShapePair{src, dst}}, true
}

// Evenly spaced landmarks distinguish both port jumps and changes in
// interior bends, independent of how many vertices a layout engine emitted.
type routeLandmarks [13]geo.Point

func measureTweenRoute(route []*geo.Point) (p routeLandmarks) {
	p[0], p[len(p)-1] = *route[0], *route[len(route)-1]
	length := geo.Route(route).Length()
	segment, start := 1, 0.0
	for i := 1; i < len(p)-1; i++ {
		at := length * float64(i) / float64(len(p)-1)
		for segment < len(route) {
			a, b := route[segment-1], route[segment]
			l := math.Hypot(b.X-a.X, b.Y-a.Y)
			if l > 0 && (start+l >= at || segment == len(route)-1) {
				t := (at - start) / l
				p[i] = geo.Point{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)}
				break
			}
			start += l
			segment++
		}
		if segment == len(route) {
			p[i] = p[len(p)-1]
		}
	}
	return p
}

func (a routeLandmarks) displacement2(b routeLandmarks) float64 {
	d := 0.0
	for i, p := range a {
		x, y := p.X-b[i].X, p.Y-b[i].Y
		d = max(d, x*x+y*y)
	}
	return d
}

func tweenNodeMotion(a, b *d2target.Shape) float64 {
	pa, pb := a.RenderedPosition(), b.RenderedPosition()
	x, y := pb.X-pa.X, pb.Y-pa.Y
	return math.Hypot(max(math.Abs(x), math.Abs(x+float64(b.Width-a.Width))), max(math.Abs(y), math.Abs(y+float64(b.Height-a.Height))))
}

func stabilizeTweenRoutes(ctx context.Context, previous, board *d2target.Diagram, budget *int, planned bool) error {
	if len(board.Connections) == 0 || len(board.TweenFrames) == 0 || *budget <= 0 {
		return nil
	}
	indexCost := gridFrameElements(board)
	if previous != nil {
		indexCost += gridFrameElements(previous)
	}
	for _, f := range board.TweenFrames {
		indexCost += gridFrameElements(f)
	}
	if indexCost > *budget {
		return ctx.Err()
	}
	*budget -= indexCost
	frames := make([]tweenRouteFrame, 0, len(board.TweenFrames)+1)
	for _, f := range board.TweenFrames {
		frames = append(frames, indexTweenRoutes(f))
	}
	frames = append(frames, indexTweenRoutes(board))
	var prev tweenRouteFrame
	var heldCaptions map[string]label.Position
	if previous != nil {
		prev = indexTweenRoutes(previous)
		for id, endShape := range frames[len(frames)-1].shapes {
			prevShape := prev.shapes[id]
			if prevShape == nil || endShape.Label == "" || prevShape.Label != endShape.Label || prevShape.LabelPosition != endShape.LabelPosition {
				continue
			}
			pos := label.FromString(endShape.LabelPosition)
			if pos >= label.InsideTopLeft && pos <= label.InsideBottomRight {
				if heldCaptions == nil {
					heldCaptions = make(map[string]label.Position)
				}
				heldCaptions[id] = pos
			}
		}
	}
	// LayoutTweens (e.g. TALA TweenResize) already planned complete,
	// obstacle-checked lanes including parallel wires. Preserve that plan.
	if !planned {
		// Group connections by unordered endpoint pair so parallel and
		// reciprocal wires choose template handoffs together without merging.
		var groupOrder [][2]string
		groups := make(map[[2]string][]*d2target.Connection)
		for i := range board.Connections {
			c := &board.Connections[i]
			key := [2]string{min(c.Src, c.Dst), max(c.Src, c.Dst)}
			if _, ok := groups[key]; !ok {
				groupOrder = append(groupOrder, key)
			}
			groups[key] = append(groups[key], c)
		}
		for _, key := range groupOrder {
			if err := ctx.Err(); err != nil {
				return err
			}
			conns := groups[key]
			tracks := make([][]tweenRouteSample, 0, len(conns))
			complete := true
			for _, c := range conns {
				track := make([]tweenRouteSample, 0, len(frames))
				for _, f := range frames {
					s, ok := f.sample(c)
					// A wire joined by another stays on its native routes,
					// where the other wire's end was placed.
					if !ok || f.joined[c.ID] || (len(track) > 0 && (s.nodes.src.Type != track[0].nodes.src.Type || s.nodes.dst.Type != track[0].nodes.dst.Type)) {
						break
					}
					track = append(track, s)
				}
				if len(track) != len(frames) {
					complete = false
					break
				}
				tracks = append(tracks, track)
			}
			if !complete {
				continue
			}
			// Check whether every edge in the group existed on previous (or all are incoming).
			priors := make([]tweenRouteSample, len(conns))
			hasAllPrior, allIncoming := previous != nil, previous != nil
			for idx, c := range conns {
				p, ok := prev.sample(c)
				if ok {
					priors[idx] = p
					allIncoming = false
				} else {
					hasAllPrior = false
					if prev.edges[c.ID] != nil {
						allIncoming = false
					}
				}
			}
			stabilizeTweenEdgeGroup(tracks, priors, hasAllPrior, allIncoming, heldCaptions, budget)
			if *budget <= 0 {
				break
			}
		}
	}
	// Keep moving terminal bends inside their shortening approaches. The
	// first sample and either authored wire retain their ordinary rendering.
	for _, frame := range frames[1 : len(frames)-1] {
		for id, e := range frame.edges {
			if e.MotionClip != nil || e.MotionTip != "" || e.IsCurve || len(e.Route) < 3 || !validTweenRoute(e.Route) {
				continue
			}
			s, t := frame.shapes[e.Src], frame.shapes[e.Dst]
			if s == nil || t == nil {
				continue
			}
			if !tweenRouteNeedsMotionCorners(e, e.Route, tweenRouteShapePair{s, t}) {
				continue
			}
			from, to := prev.edges[id], frames[len(frames)-1].edges[id]
			if from != nil && slices.EqualFunc(e.Route, from.Route, (*geo.Point).Equals) ||
				to != nil && slices.EqualFunc(e.Route, to.Route, (*geo.Point).Equals) {
				continue
			}
			e.MotionCorners = true
		}
	}
	return ctx.Err()
}

// A choice carries one router-produced lane set for an endpoint-pair group.
// Switching templates is discrete: there is no intermediate geometry between lanes.
type tweenRouteGroupChoice struct {
	routes                                     [][]*geo.Point
	labelPositions                             []string
	labelPercentages                           []float64
	template                                   int
	switches, portChanges, captionHits, parent int
	faces                                      [][2]byte
	deviation                                  float64
}

func stabilizeTweenEdgeGroup(tracks [][]tweenRouteSample, priors []tweenRouteSample, hasPrior, incoming bool, heldCaptions map[string]label.Position, budget *int) {
	m := len(tracks)
	nFrames := len(tracks[0])
	last := nFrames - 1

	start := make([]tweenRouteSample, m)
	end := make([]tweenRouteSample, m)
	for g := range m {
		end[g] = tracks[g][last]
		if incoming {
			start[g] = end[g]
		} else if hasPrior {
			start[g] = priors[g]
		} else {
			start[g] = tracks[g][0]
		}
	}

	// Leave stable native motion alone. A changing path between stationary
	// endpoints merits a check even when its drift is small in every frame.
	unstable := false
	for g := range m {
		prev := start[g]
		for _, s := range tracks[g] {
			if slices.EqualFunc(prev.edge.Route, s.edge.Route, (*geo.Point).Equals) {
				prev = s
				continue
			}
			a, b := measureTweenRoute(prev.edge.Route), measureTweenRoute(s.edge.Route)
			src := tweenNodeMotion(prev.nodes.src, s.nodes.src)
			dst := tweenNodeMotion(prev.nodes.dst, s.nodes.dst)
			n := len(a) - 1
			if src == 0 && dst == 0 || math.Hypot(a[0].X-b[0].X, a[0].Y-b[0].Y) > 4+1.5*src ||
				math.Hypot(a[n].X-b[n].X, a[n].Y-b[n].Y) > 4+1.5*dst || a.displacement2(b) > math.Pow(4+1.5*max(src, dst), 2) {
				unstable = true
				break
			}
			prev = s
		}
		if unstable {
			break
		}
	}
	if !unstable {
		return
	}

	frameSamples := func(i int) []tweenRouteSample {
		out := make([]tweenRouteSample, m)
		for g := range m {
			out[g] = tracks[g][i]
		}
		return out
	}

	const startID, endID = -2, -1
	choices := make([][]tweenRouteGroupChoice, nFrames)
	// Zero means neither authored lane set is clear at this sample.
	heldChoices := make([]int, last)
	pinnedFirst := false
	for i := range last {
		cur := frameSamples(i)
		startClear := !incoming && addTweenGroupChoice(&choices[i], startID, start, cur, heldCaptions, budget)
		sameFirst := i == 0 && startClear
		for g := 0; sameFirst && g < m; g++ {
			sameFirst = sameTweenOutline(start[g].nodes.src, cur[g].nodes.src) && sameTweenOutline(start[g].nodes.dst, cur[g].nodes.dst)
		}
		if sameFirst {
			pinnedFirst = true
		} else {
			addTweenGroupChoice(&choices[i], endID, end, cur, heldCaptions, budget)
		}
		if *budget <= 0 {
			return
		}
		heldChoices[i] = len(choices[i])
	}

	// A moving obstacle sometimes blocks both held lanes. Sample native
	// detours across the interval: later lanes may already be clear at entry.
	// Allow them to continue on each side as long as their geometry is clear.
	for i := 0; i < last; {
		if heldChoices[i] > 0 {
			i++
			continue
		}
		j := i + 1
		for j < last && heldChoices[j] == 0 {
			j++
		}
		project := func(k int) {
			tmpl := frameSamples(k)
			for _, dir := range []int{-1, 1} {
				first := k
				if dir < 0 {
					first--
				}
				for f := first; f >= 0 && f < last && !(f == 0 && pinnedFirst); f += dir {
					if len(choices[f]) >= maxTweenFrameChoices || !addTweenGroupChoice(&choices[f], k, tmpl, frameSamples(f), heldCaptions, budget) {
						break
					}
				}
			}
		}
		n := min(maxTweenDetourTemplates, j-i)
		for k := 0; k < n; k++ {
			project(i + k*(j-i-1)/max(1, n-1))
		}
		for k := i; k < j; k++ {
			if len(choices[k]) == 0 {
				project(k)
			}
			// Always retain the frame's own native routes as a legal fallback
			// when projection or clearance rejects every candidate.
			if len(choices[k]) == 0 && *budget > 0 {
				cur := frameSamples(k)
				routes := make([][]*geo.Point, m)
				faces := make([][2]byte, m)
				captionHits := 0
				for g := range m {
					routes[g] = cur[g].edge.Route
					faces[g] = tweenRouteFaces(routes[g])
					if len(heldCaptions) > 0 {
						captionHits += tweenRouteHeldCaptionHits(cur[g].frame, cur[g].edge, routes[g], cur[g].nodes, heldCaptions)
					}
				}
				choices[k] = append(choices[k], tweenRouteGroupChoice{routes: routes, template: k, captionHits: captionHits, faces: faces})
			}
		}
		if *budget <= 0 {
			return
		}
		i = j
	}
	for i := range last {
		if len(choices[i]) == 0 {
			return
		}
	}
	endRoutes := make([][]*geo.Point, m)
	endFaces := make([][2]byte, m)
	for g := range m {
		endRoutes[g] = end[g].edge.Route
		endFaces[g] = tweenRouteFaces(end[g].edge.Route)
	}
	choices[last] = []tweenRouteGroupChoice{{routes: endRoutes, template: endID, faces: endFaces}}

	var priorFaces [][2]byte
	if hasPrior && !incoming {
		priorFaces = make([][2]byte, m)
		for g := range m {
			priorFaces[g] = tweenRouteFaces(priors[g].edge.Route)
		}
	}
	chooseTweenGroupRoutes(tracks, choices, startID, priorFaces)
}

// Among paths with the fewest switches, prefer stable attachment sides, then
// the switch timing that most closely follows the native intermediate layouts.
func chooseTweenGroupRoutes(tracks [][]tweenRouteSample, choices [][]tweenRouteGroupChoice, startID int, priorFaces [][2]byte) {
	last := len(choices) - 1
	// When an authored predecessor was on screen, charge an immediate frame-0
	// snap fairly against switching at any later frame.
	if len(priorFaces) > 0 && len(choices) > 1 {
		for j := range choices[0] {
			c := &choices[0][j]
			if c.template != startID {
				c.switches = 1
			}
			for g, faces := range c.faces {
				for end, face := range faces {
					if face != 0 && priorFaces[g][end] != 0 && face != priorFaces[g][end] {
						c.portChanges++
					}
				}
			}
		}
	}
	for i := 1; i < len(choices); i++ {
		for j := range choices[i] {
			c := &choices[i][j]
			capCost, cost := c.captionHits, c.deviation
			for k, p := range choices[i-1] {
				changes := p.switches
				if c.template != p.template {
					changes++
				}
				ports := p.portChanges
				for g, faces := range c.faces {
					for end, face := range faces {
						if face != 0 && p.faces[g][end] != 0 && face != p.faces[g][end] {
							ports++
						}
					}
				}
				caps := p.captionHits + capCost
				d := p.deviation + cost
				betterCaps := caps < c.captionHits || caps == c.captionHits && d < c.deviation
				betterPorts := ports < c.portChanges || ports == c.portChanges && betterCaps
				if k == 0 || changes < c.switches || changes == c.switches && betterPorts {
					c.parent, c.switches, c.portChanges, c.captionHits, c.deviation = k, changes, ports, caps, d
				}
			}
		}
	}
	selected := choices[last][0].parent
	for i := last - 1; i >= 0; i-- {
		c := choices[i][selected]
		for g := range tracks {
			var lp string
			var pct float64
			if g < len(c.labelPositions) {
				lp, pct = c.labelPositions[g], c.labelPercentages[g]
			}
			tracks[g][i].setRouteWithLabel(c.routes[g], lp, pct)
		}
		selected = c.parent
	}
}

func addTweenGroupChoice(choices *[]tweenRouteGroupChoice, id int, from, cur []tweenRouteSample, heldCaptions map[string]label.Position, budget *int) bool {
	m := len(cur)
	routes := make([][]*geo.Point, m)
	var labelPositions []string
	var labelPercentages []float64
	for g := range m {
		cost := len(from[g].edge.Route) * (1 + len(cur[g].frame.Shapes) + len(cur[g].frame.Connections))
		if cost > *budget {
			*budget = 0
			return false
		}
		*budget -= cost
		r := transportTweenRoute(from[g], cur[g])
		if r == nil {
			return false
		}
		routes[g] = r
		if cur[g].edge.Label != "" && from[g].edge.Label == cur[g].edge.Label && from[g].edge.LabelPosition != "" {
			if labelPositions == nil {
				labelPositions = make([]string, m)
				labelPercentages = make([]float64, m)
			}
			labelPositions[g] = from[g].edge.LabelPosition
			labelPercentages[g] = from[g].edge.LabelPercentage
		}
	}
	allNative := true
	for g := range m {
		if !slices.EqualFunc(routes[g], cur[g].edge.Route, (*geo.Point).Equals) {
			allNative = false
			break
		}
		if labelPositions != nil && labelPositions[g] != "" &&
			(labelPositions[g] != cur[g].edge.LabelPosition || labelPercentages[g] != cur[g].edge.LabelPercentage) {
			allNative = false
			break
		}
	}
	var peers map[string]*d2target.Connection
	if m > 1 && !allNative {
		if !tweenParallelRoutesSeparated(routes) {
			return false
		}
		peers = make(map[string]*d2target.Connection, m)
		for g := range m {
			cand := *cur[g].edge
			cand.Route = routes[g]
			if labelPositions != nil && labelPositions[g] != "" {
				cand.LabelPosition = labelPositions[g]
				cand.LabelPercentage = labelPercentages[g]
			}
			if tweenRouteNeedsMotionCorners(&cand, routes[g], cur[g].nodes) {
				cand.MotionCorners = true
			}
			peers[cand.ID] = &cand
		}
	}
	faces := make([][2]byte, m)
	captionHits := 0
	deviation := 0.0
	for g := range m {
		var lp string
		var pct float64
		if labelPositions != nil {
			lp, pct = labelPositions[g], labelPercentages[g]
		}
		if !allNative && !tweenRouteClearWithPeers(cur[g].frame, cur[g].edge, routes[g], lp, pct, cur[g].nodes, peers) {
			return false
		}
		if len(heldCaptions) > 0 {
			captionHits += tweenRouteHeldCaptionHits(cur[g].frame, cur[g].edge, routes[g], cur[g].nodes, heldCaptions)
		}
		faces[g] = tweenRouteFaces(routes[g])
		deviation += measureTweenRoute(cur[g].edge.Route).displacement2(measureTweenRoute(routes[g]))
	}
	*choices = append(*choices, tweenRouteGroupChoice{
		routes:           routes,
		labelPositions:   labelPositions,
		labelPercentages: labelPercentages,
		template:         id,
		captionHits:      captionHits,
		faces:            faces,
		deviation:        deviation,
	})
	return true
}

// tweenRouteHeldCaptionHits counts endpoint/ancestor containers whose held
// automatic caption was displaced by the native intermediate route and would
// still be obstructed by this candidate route. Avoiding those overlaps lets
// stabilizeTweenCaptions keep stationary container headings steady.
func tweenRouteHeldCaptionHits(frame *d2target.Diagram, edge *d2target.Connection, route []*geo.Point, endpoints tweenRouteShapePair, held map[string]label.Position) int {
	var ink *tweenRouteInk
	hits := 0
	for i := range frame.Shapes {
		s := &frame.Shapes[i]
		if s.Opacity <= 0 || s.Label == "" {
			continue
		}
		pos, ok := held[s.ID]
		if !ok || s.LabelPosition == pos.String() {
			continue
		}
		if s.ID != edge.Src && s.ID != edge.Dst && !strings.HasPrefix(edge.Src, s.ID+".") && !strings.HasPrefix(edge.Dst, s.ID+".") {
			continue
		}
		box := tweenCaptionBox(s, pos)
		if box.Empty() {
			continue
		}
		box = tweenRouteClip(box.Inset(-label.PADDING), s.MotionClip)
		if box.Empty() {
			continue
		}
		if ink == nil {
			cand := *edge
			cand.Route = route
			if tweenRouteNeedsMotionCorners(&cand, route, endpoints) {
				cand.MotionCorners = true
			}
			built := tweenRouteInkFor(&cand, endpoints)
			ink = &built
		}
		if stroke, dec := ink.overlap(box, -1); stroke > 0 || dec > 0 {
			hits++
		}
	}
	return hits
}

// Orthogonal approach directions distinguish which side of a node a wire
// uses. Native oblique ports have no comparable cardinal direction.
func tweenRouteFaces(r []*geo.Point) [2]byte {
	side := func(a, b *geo.Point) byte {
		switch {
		case math.Abs(a.X-b.X) < 1e-7:
			if b.Y < a.Y {
				return 'T'
			}
			return 'B'
		case math.Abs(a.Y-b.Y) < 1e-7:
			if b.X < a.X {
				return 'L'
			}
			return 'R'
		}
		return 0
	}
	n := len(r) - 1
	return [2]byte{side(r[0], r[1]), side(r[n], r[n-1])}
}
