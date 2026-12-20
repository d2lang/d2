package routing

import (
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// RouteNestedChannels assigns separate ports and tracks to handoffs between
// adjacent sibling ranks. The middle leg stays between the enclosing frames,
// so it crosses each endpoint's ancestral boundaries exactly once.
func RouteNestedChannels(ctx context.Context, g *layoutgraph.Graph, frames map[*layoutgraph.Node]bool, alignPorts bool) error {
	// runAtomicRouteStage journals the wires. Restore any relocated titles
	// as well if cancellation or a work limit interrupts a later boundary.
	labels := nestedLabelObstacles{original: make(map[*layoutgraph.Label]label.Position), frames: make(map[int]*layoutgraph.Node)}
	committed := false
	defer func() {
		if !committed {
			for title, pos := range labels.original {
				title.Position = pos
			}
		}
	}()
	err := runAtomicRouteStage(ctx, "Nested channels", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		var err error
		labels.boxes, err = shortcutLabelBoxes(g, guard, true, labels.frames)
		if err != nil {
			return err
		}
		for i, n := range labels.frames {
			if !frames[n] {
				delete(labels.frames, i)
			}
		}
		type boundary struct {
			parent *layoutgraph.Node
			h      *layoutgraph.Hierarchy
			level  int
		}
		sets := map[boundary][]*nestedTrack{}
		var order []boundary
		for _, e := range g.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			if e.IsCurve || e.IsInvisible || e.HasTableColumn() || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.From.Container == e.To.Container || !automaticFanFace(e.From) || !automaticFanFace(e.To) {
				continue
			}
			left, right := fanRankBlocks(e)
			parent := left.Container
			a, b, ok := fanTraversal(e, left, right)
			if !ok {
				continue
			}
			if a != e.From {
				left, right = right, left
			}
			if left.Hierarchy == nil || left.Hierarchy != right.Hierarchy || right.HierarchyLevel() != left.HierarchyLevel()+1 {
				continue
			}
			dir := g.Direction(parent)
			for n := parent; dir == geo.NONE && n != nil; n = n.Container {
				dir = g.Direction(n.Container)
			}
			if dir == geo.NONE {
				dir = geo.Bottom
			}
			k := boundary{parent, left.Hierarchy, left.HierarchyLevel()}
			if len(sets[k]) == 0 {
				order = append(order, k)
			}
			t := &nestedTrack{edge: e, from: a, to: b, dir: dir}
			t.start = t.face(left, true, 0.5)
			t.end = t.face(right, false, 0.5)
			sets[k] = append(sets[k], t)
		}
		for _, k := range order {
			if err := allocateNestedTracks(g, sets[k], &labels, alignPorts, guard); err != nil {
				return err
			}
		}
		return nil
	})
	committed = err == nil
	return err
}

// A nested branch takes its rank from the two blocks in the common drawn
// frame. Follow direct containers throughout, even if placement has grouped
// an endpoint into a temporary vessel.
func fanRankBlocks(e *layoutgraph.Edge) (left, right *layoutgraph.Node) {
	left, right = e.From, e.To
	if left.Container == right.Container {
		return left, right
	}
	depth := func(n *layoutgraph.Node) int {
		d := 0
		for n.Container != nil {
			n = n.Container
			d++
		}
		return d
	}
	l, r := depth(left), depth(right)
	for ; l > r; l-- {
		left = left.Container
	}
	for ; r > l; r-- {
		right = right.Container
	}
	for left.Container != right.Container {
		left, right = left.Container, right.Container
	}
	return left, right
}

// Two-way and undirected branches still occupy ports in a ranked fan. If
// neither arrowhead establishes a unique direction, traverse the branch
// from the earlier adjacent rank. fromBlock and toBlock are the ranked
// owners of the authored endpoints: the shapes themselves, or their frames.
func fanTraversal(e *layoutgraph.Edge, fromBlock, toBlock *layoutgraph.Node) (*layoutgraph.Node, *layoutgraph.Node, bool) {
	if a, b, ok := e.DirectedEndpoints(); ok {
		return a, b, true
	}
	if fromBlock.Hierarchy != nil && fromBlock.Hierarchy == toBlock.Hierarchy {
		switch toBlock.HierarchyLevel() - fromBlock.HierarchyLevel() {
		case 1:
			return e.From, e.To, true
		case -1:
			return e.To, e.From, true
		}
	}
	return nil, nil, false
}

// How near a corner a port may normally slide for its connection to run straight.
// A standard arrowhead is 12px across, so it clears the corner by half its width.
const nestedCornerInset = 12

type nestedTrack struct {
	edge                         *layoutgraph.Edge
	from, to                     *layoutgraph.Node
	dir                          geo.Orientation
	start, end, fromPort, toPort geo.Point // flow-axis x, transverse y
	fromSlot, toSlot             [2]float64
	fromReach, toReach           [2]float64 // slots widened toward a corner
	channel                      float64
	sharedFace                   bool
}

// In the local coordinate system all connections advance toward positive X.
// Keep one copy of this transform across the port and channel planners.
//
//go:noinline
func (t *nestedTrack) face(n *layoutgraph.Node, outgoing bool, fraction float64) geo.Point {
	x, y, w, h := n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height
	if t.dir.IsVertical() {
		x, y, w, h = y, x, h, w
	}
	if t.dir == geo.Left || t.dir == geo.Top {
		x = -x - w
	}
	if outgoing {
		x += w
	}
	return geo.Point{X: x, Y: y + fraction*h}
}

func (t *nestedTrack) route() []*geo.Point {
	return t.branchRoute(t.fromPort, t.toPort, t.channel, t.edge.From != t.from)
}

// In flow coordinates, the transverse leg lies at x=channel. A side
// exit begins on the channel itself, so its first corner drops out.
func (t *nestedTrack) branchRoute(start, end geo.Point, channel float64, reverse bool) []*geo.Point {
	if start.Y == end.Y {
		return fromFlowCoordinates([]geo.Point{start, end}, t.dir, reverse)
	}
	points := []geo.Point{start, {X: channel, Y: start.Y}, {X: channel, Y: end.Y}, end}
	if start.X == channel {
		points = points[1:]
	}
	return fromFlowCoordinates(points, t.dir, reverse)
}

// Map a polyline with flow along +X into its orientation on the diagram.
func fromFlowCoordinates(points []geo.Point, dir geo.Orientation, reverse bool) []*geo.Point {
	route := make([]*geo.Point, len(points))
	for i, p := range points {
		if dir == geo.Top || dir == geo.Left {
			p.X = -p.X
		}
		if dir.IsVertical() {
			p.X, p.Y = p.Y, p.X
		}
		route[i] = geo.NewPoint(p.X, p.Y)
	}
	if reverse {
		slices.Reverse(route)
	}
	return route
}

type nestedLabelObstacles struct {
	boxes    []geo.Box
	frames   map[int]*layoutgraph.Node // indexes of movable titles in boxes
	original map[*layoutgraph.Label]label.Position
}

func allocateNestedTracks(g *layoutgraph.Graph, tracks []*nestedTrack, labels *nestedLabelObstacles, alignPorts bool, guard *routeWorkGuard) error {
	// Sort ports by the transverse coordinate of the opposite endpoint. A
	// shared source fans in the same order as its destination rank.
	for _, out := range []bool{true, false} {
		byNode := map[*layoutgraph.Node][]*nestedTrack{}
		for _, t := range tracks {
			n := t.to
			if out {
				n = t.from
			}
			byNode[n] = append(byNode[n], t)
		}
		for n, group := range byNode {
			sort.SliceStable(group, func(i, j int) bool {
				a, b := group[i], group[j]
				if out {
					return a.face(a.to, false, 0.5).Y < b.face(b.to, false, 0.5).Y
				}
				return a.face(a.from, true, 0.5).Y < b.face(b.from, true, 0.5).Y
			})
			faceLo := group[0].face(n, out, 0).Y
			faceHi := group[0].face(n, out, 1).Y
			span := faceHi - faceLo
			step := 1.0 / float64(len(group)+1)
			slotMargin := layoutgraph.MinPortClearance / 4
			if len(group) > 1 && step*span < fanMarkerPitch && span >= float64(len(group))*fanMarkerPitch &&
				slices.ContainsFunc(group, func(t *nestedTrack) bool { return t.edge.HasArrowTo(n) }) {
				// Arrowheads need a full pitch between ports, which leaves at
				// least half a pitch at either end.
				step = max(step, fanMarkerPitch/span)
				slotMargin = fanMarkerPitch / 2
			}
			cornerMargin := faceCornerMargin(span, nestedCornerInset)
			nearMargin := faceCornerMargin(span, min(fanMarkerPitch/2, span/3))
			for i, t := range group {
				t.sharedFace = t.sharedFace || len(group) > 1
				center := .5 + (float64(i)-float64(len(group)-1)/2)*step
				p := t.face(n, out, center)
				// Slot edges are halfway to the adjacent default ports; inset
				// each by slotMargin so separated arrivals stay visible, and the
				// outer ends by cornerMargin.
				l, h := t.face(n, out, center-step/2).Y, t.face(n, out, center+step/2).Y
				loMargin, hiMargin := slotMargin, slotMargin
				loNear, hiNear := slotMargin, slotMargin
				if i == 0 {
					l = faceLo
					loMargin, loNear = cornerMargin, nearMargin
				}
				if i == len(group)-1 {
					h = faceHi
					hiMargin, hiNear = cornerMargin, nearMargin
				}
				slotLo := l + min((h-l)/2, loMargin)
				slotHi := h - min((h-l)/2, hiMargin)
				if slotLo > slotHi {
					mid := (l + h) / 2
					slotLo, slotHi = mid, mid
				}
				slot := [2]float64{slotLo, slotHi}
				reach := [2]float64{l + min((h-l)/2, loNear), h - min((h-l)/2, hiNear)}
				p.Y = min(slot[1], max(slot[0], p.Y))
				if out {
					t.fromPort, t.fromSlot, t.fromReach = p, slot, reach
				} else {
					t.toPort, t.toSlot, t.toReach = p, slot, reach
				}
			}
		}
	}
	// A straight shaft is possible whenever the allowed source and target
	// slots intersect, even if their node centers lie on different coordinates.
	for _, t := range tracks {
		lo, hi := max(t.fromSlot[0], t.toSlot[0]), min(t.fromSlot[1], t.toSlot[1])
		if lo > hi && math.Abs(t.fromPort.Y-t.toPort.Y) < fanMarkerPitch {
			// So small a bend looks like a mistake. Come nearer a corner instead.
			lo, hi = max(t.fromReach[0], t.toReach[0]), min(t.fromReach[1], t.toReach[1])
		}
		if lo <= hi {
			y := min(hi, max(lo, (t.fromPort.Y+t.toPort.Y)/2))
			t.fromPort.Y, t.toPort.Y = y, y
		}
	}
	if alignPorts {
		if err := alignNestedPorts(tracks, guard); err != nil {
			return err
		}
	}
	low, high := math.Inf(-1), math.Inf(1)
	for _, t := range tracks {
		low = max(low, t.start.X)
		high = min(high, t.end.X)
	}
	if high-low < 2*layoutgraph.MinPortClearance {
		return nil
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		return tracks[i].toPort.Y-tracks[i].fromPort.Y < tracks[j].toPort.Y-tracks[j].fromPort.Y
	})
	for i, t := range tracks {
		t.channel = low + (high-low)*float64(i+1)/float64(len(tracks)+1)
	}
	// Adjacent channel swaps only affect the intersections between that pair.
	// Take strict improvements and keep declaration order on a geometric tie.
	for i := 1; i < len(tracks); i++ {
		for j := i; j > 0; j-- {
			a, b := tracks[j-1], tracks[j]
			if err := guard.step(); err != nil {
				return err
			}
			before := nestedPairCrossings(a, b)
			a.channel, b.channel = b.channel, a.channel
			if nestedPairCrossings(a, b) >= before {
				a.channel, b.channel = b.channel, a.channel
				break
			}
			tracks[j-1], tracks[j] = b, a
		}
	}
	if ok, err := compactNestedChannels(tracks, low, high, guard); !ok || err != nil {
		return err
	}
	// Reserve the rendered arrowheads as a set. In a dense fan the face
	// may simply have insufficient room for independent arrowheads.
	var markers []geo.Box
	planned := make(map[*layoutgraph.Edge]bool, len(tracks))
	for _, t := range tracks {
		planned[t.edge] = true
	}
	blocked := make(map[int]*layoutgraph.Node)
	for _, t := range tracks {
		p := t.route()
		for _, n := range []*layoutgraph.Node{t.from, t.to} {
			tip, next := routeEndpoint(p, t.edge.From == n)
			marker, ok := hierarchyMarkerBox(t.edge, n, tip, next)
			if !ok {
				return nil
			}
			if marker != nil {
				for _, other := range markers {
					if marker.Overlaps(other) {
						return nil
					}
				}
				markers = append(markers, *marker)
			}
			// Other scope boundaries and fixed/labelled edges keep their ports.
			if clear, err := fanPortAvailable(n, tip, planned, guard); err != nil || !clear {
				return err
			}
		}
		for _, n := range g.Nodes {
			if err := guard.step(); err != nil {
				return err
			}
			if n == t.from || n == t.to || t.from.IsDescendantOf(n) || t.to.IsDescendantOf(n) {
				continue
			}
			obstacle := n
			if dx, dy := n.ModifierElementAdjustments(); (dx != 0 || dy != 0) && n.TopLeft != nil {
				obstacle = &layoutgraph.Node{
					Box: geo.Box{
						TopLeft: geo.NewPoint(n.TopLeft.X, n.TopLeft.Y-dy),
						Width:   n.Width + dx,
						Height:  n.Height + dy,
					},
				}
			}
			for j := 1; j < len(p); j++ {
				if orthogonalSegmentEntersNode(obstacle, p[j-1], p[j]) {
					return nil
				}
			}
		}
		for i, box := range labels.boxes {
			if err := guard.step(); err != nil {
				return err
			}
			for j := 1; j < len(p); j++ {
				if orthogonalSegmentEntersNode(&layoutgraph.Node{Box: box}, p[j-1], p[j]) {
					// Moving an automatic title is worthwhile when it frees an
					// ordered group of ports. A solitary wire can keep its existing
					// clear approach while the frame keeps its established title.
					if n := labels.frames[i]; n != nil && t.sharedFace {
						blocked[i] = n
						break
					}
					return nil
				}
			}
		}
	}
	return labels.installTracks(g, tracks, blocked, guard)
}

func fanPortAvailable(n *layoutgraph.Node, tip *geo.Point, planned map[*layoutgraph.Edge]bool, guard *routeWorkGuard) (bool, error) {
	for _, other := range n.Edges {
		if err := guard.step(); err != nil {
			return false, err
		}
		if planned[other] || len(other.Points) < 2 {
			continue
		}
		if other.From == n {
			port := other.Points[0]
			if math.Hypot(tip.X-port.X, tip.Y-port.Y) < layoutgraph.MinPortClearance/2 {
				return false, nil
			}
		}
		if other.To == n {
			port := other.Points[len(other.Points)-1]
			if math.Hypot(tip.X-port.X, tip.Y-port.Y) < layoutgraph.MinPortClearance/2 {
				return false, nil
			}
		}
	}
	return true, nil
}

func (labels *nestedLabelObstacles) installTracks(g *layoutgraph.Graph, tracks []*nestedTrack, blocked map[int]*layoutgraph.Node, guard *routeWorkGuard) error {
	var previous [][]*geo.Point
	if len(blocked) != 0 {
		previous = make([][]*geo.Point, len(tracks))
	}
	for i, t := range tracks {
		if previous != nil {
			previous[i] = t.edge.Points
		}
		t.edge.Points = t.route()
	}
	if len(blocked) == 0 {
		return nil
	}
	// A new wire may pass through a centered title on the entry side of its
	// frame. Plan replacement title slots against all the proposed wires.
	// If any title cannot move safely, retain this boundary's original wires.
	env, err := hierarchyRouteObstacles(g, guard)
	if err != nil {
		return err
	}
	moves := make(map[int]label.Position, len(blocked))
	for i := range labels.boxes {
		if n := blocked[i]; n != nil && env != nil {
			pos, err := chooseNestedHeader(env, n)
			if err != nil {
				return err
			}
			if pos == label.Unset {
				break
			}
			moves[i] = pos
		}
	}
	if len(moves) != len(blocked) {
		for i, t := range tracks {
			t.edge.Points = previous[i]
		}
		return nil
	}
	for i, pos := range moves {
		n := blocked[i]
		if _, saved := labels.original[n.Label]; !saved {
			labels.original[n.Label] = n.Label.Position
		}
		n.Label.Position = pos
		labels.boxes[i].TopLeft = n.LabelTopLeft(pos, n.Label.Width, n.Label.Height)
	}
	return nil
}

// Only overlapping transverse runs need distinct channels. Preserve the
// crossing-minimized order between every such pair. The longest chain of
// constraints determines how many channels are required. Center each jog
// between its earliest and latest feasible channel, so either end of an
// independent fan can use the same bend positions as its reflected counterpart.
func compactNestedChannels(tracks []*nestedTrack, low, high float64, guard *routeWorkGuard) (bool, error) {
	const strokeClearance = 2.0
	overlap := func(a, b *nestedTrack) bool {
		alo, ahi := min(a.fromPort.Y, a.toPort.Y), max(a.fromPort.Y, a.toPort.Y)
		blo, bhi := min(b.fromPort.Y, b.toPort.Y), max(b.fromPort.Y, b.toPort.Y)
		return alo < ahi && blo < bhi && max(alo, blo)-min(ahi, bhi) < strokeClearance
	}
	lower := make([]int, len(tracks))
	upper := make([]int, len(tracks))
	channels := 1
	for i, t := range tracks {
		for j := 0; j < i; j++ {
			if err := guard.step(); err != nil {
				return false, err
			}
			if overlap(t, tracks[j]) {
				lower[i] = max(lower[i], lower[j]+1)
			}
		}
		channels = max(channels, lower[i]+1)
	}
	step := (high - low) / float64(channels+1)
	if step < strokeClearance {
		return false, nil
	}
	for i := len(tracks) - 1; i >= 0; i-- {
		upper[i] = channels - 1
		for j := i + 1; j < len(tracks); j++ {
			if err := guard.step(); err != nil {
				return false, err
			}
			if overlap(tracks[i], tracks[j]) {
				upper[i] = min(upper[i], upper[j]-1)
			}
		}
		tracks[i].channel = low + (1+float64(lower[i]+upper[i])/2)*step
	}
	return true, nil
}

func nestedPairCrossings(a, b *nestedTrack) int {
	between := func(v, l, r float64) bool { return v > min(l, r) && v < max(l, r) }
	hits := 0
	for i := 0; i < 2; i++ {
		if between(a.fromPort.Y, b.fromPort.Y, b.toPort.Y) && between(b.channel, a.fromPort.X, a.channel) {
			hits++
		}
		if between(a.toPort.Y, b.fromPort.Y, b.toPort.Y) && between(b.channel, a.channel, a.toPort.X) {
			hits++
		}
		a, b = b, a
	}
	return hits
}

// UnrelatedSharedPairs counts distinct edge pairs with a coincident shaft that
// cannot be explained by a common terminal. Count each pair once even when
// rounding or extra waypoints subdivide its shared interval.
func UnrelatedSharedPairs(ctx context.Context, g *layoutgraph.Graph) (int, error) {
	guard, err := newRouteWorkGuard(ctx, "Unrelated shared pairs", maxRouteStageWorkUnits)
	if err != nil {
		return 0, err
	}
	count := 0
	for i, a := range g.Edges {
		for _, b := range g.Edges[i+1:] {
			if err := guard.step(); err != nil {
				return 0, err
			}
			if a.IsInvisible || b.IsInvisible || a.IsCurve || b.IsCurve || a.From == b.From || a.From == b.To || a.To == b.From || a.To == b.To {
				continue
			}
			shared := false
			for i := 1; i < len(a.Points) && !shared; i++ {
				for j := 1; j < len(b.Points); j++ {
					if err := guard.step(); err != nil {
						return 0, err
					}
					if balanceCollinearOverlap(a.Points[i-1], a.Points[i], b.Points[j-1], b.Points[j]) >= layoutgraph.MinPortClearance {
						shared = true
						break
					}
				}
			}
			if shared {
				count++
			}
		}
	}
	return count, nil
}

// NestedWireCost measures physical wire plus the port-clearance distance per
// corner. This prevents a small footprint reduction from buying many new bends.
func NestedWireCost(g *layoutgraph.Graph) float64 {
	var total float64
	for _, e := range g.Edges {
		if !e.IsInvisible {
			total += e.Length() + float64(shortcutBends(e.Points))*layoutgraph.MinPortClearance
		}
	}
	return total
}

// PreferNestedHeaders uses the title band reserved by compound placement when
// there is room between the finished wires, their markers and other labels.
// A crowded frame keeps the general labeler's readable location.
func PreferNestedHeaders(ctx context.Context, g *layoutgraph.Graph, frames map[*layoutgraph.Node]bool) error {
	top := func(pos label.Position) bool {
		return pos == label.InsideTopCenter || pos == label.InsideTopLeft || pos == label.InsideTopRight
	}
	if !slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return frames[n] && !top(n.Label.Position) }) {
		return ctx.Err()
	}
	guard, err := newRouteWorkGuard(ctx, "Nested headers", maxRouteStageWorkUnits)
	if err != nil {
		return err
	}
	env, err := hierarchyRouteObstacles(g, guard)
	if env == nil || err != nil {
		return err
	}
	for _, n := range g.Nodes {
		if !frames[n] || top(n.Label.Position) {
			continue
		}
		pos, err := chooseNestedHeader(env, n)
		if err != nil {
			return err
		}
		if pos != label.Unset {
			n.Label.Position = pos
		}
	}
	return nil
}

// Update the label obstacle inventory as if the chosen slot were occupied.
// The caller can then commit a group of title moves together.
func chooseNestedHeader(env *fanObstacles, n *layoutgraph.Node) (label.Position, error) {
	title := n.Label
	boxAt := func(pos label.Position) geo.Box {
		return geo.Box{TopLeft: n.LabelTopLeft(pos, title.Width, title.Height), Width: title.Width, Height: title.Height}
	}
	old := boxAt(title.Position)
	index := slices.IndexFunc(env.labels, func(b geo.Box) bool {
		return *b.TopLeft == *old.TopLeft && b.Width == old.Width && b.Height == old.Height
	})
	if index < 0 {
		return label.Unset, nil
	}
	// Remove exactly this label from the obstacle inventory during its
	// trial. All other labels, including coincident ones, remain present.
	last := len(env.labels) - 1
	env.labels[index] = env.labels[last]
	env.labels = env.labels[:last]
	chosen, position := old, label.Unset
	for _, pos := range []label.Position{label.InsideTopCenter, label.InsideTopLeft, label.InsideTopRight} {
		b := boxAt(pos)
		clear, err := env.clear(&b, n, nil, nil)
		if err != nil {
			return label.Unset, err
		}
		if clear {
			position = pos
			chosen = b
			break
		}
	}
	env.labels = append(env.labels, chosen)
	return position, nil
}
