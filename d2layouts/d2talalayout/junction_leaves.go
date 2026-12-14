package d2talalayout

import (
	"context"
	"errors"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A node with a single incident branch can wait for the real path. Reserve
// space along its host in TALA's spacing pass. Keep both ends of the host
// and all their other neighbors in the ordinary placement graph.
type junctionLeaf struct {
	node               *d2graph.Object
	host               *d2graph.Edge
	pitch, stem        float64
	incoming, opposite bool
	caption            float64
	before             float64
}

var errJunctionSpace = errors.New("no clear run for the attached nodes")

func freeJunctionLeaves(g *d2graph.Graph) []junctionLeaf {
	if !g.IsWholeLayout() || g.Root.IsGridDiagram() || g.Root.IsSequenceDiagram() {
		return nil
	}
	degree := make(map[*d2graph.Object]int, len(g.Objects))
	for _, o := range g.Objects {
		if o.IsGridDiagram() || o.IsSequenceDiagram() {
			return nil
		}
	}
	for _, e := range g.Edges {
		degree[e.Src]++
		degree[e.Dst]++
	}
	var leaves []junctionLeaf
	horizontal := g.Root.Direction.Value == "left" || g.Root.Direction.Value == "right"
	for _, e := range g.Edges {
		if (e.SrcEdge == nil) == (e.DstEdge == nil) {
			continue
		}
		h, o := e.SrcEdge, e.Dst
		if h == nil {
			h, o = e.DstEdge, e.Src
		}
		// A leaf or host with its own interface still needs port routing.
		// Unrelated interfaces elsewhere on the board are harmless.
		if o.Port != nil || len(o.ChildrenArray) > 0 || degree[o] != 1 || o.ELKLayerConstraint != "" || o.HasIcon() || o.HasOutsideBottomLabel() ||
			o.Attributes.LabelPosition != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			continue
		}
		if h.Src.Port != nil || h.Dst.Port != nil || len(h.Src.ChildrenArray) > 0 || len(h.Dst.ChildrenArray) > 0 ||
			h.Src == h.Dst || h.SrcTableColumnIndex != nil || h.DstTableColumnIndex != nil || h.Attributes.LabelPosition != nil {
			continue
		}
		span, depth := o.Height, o.Width
		caption, reach := e.LabelDimensions.Height, e.LabelDimensions.Width
		if horizontal {
			span, depth = o.Width, o.Height
			caption, reach = reach, caption
		}
		leaves = append(leaves, junctionLeaf{
			node: o, host: h, caption: float64(caption),
			incoming: (e.DstEdge != nil) != (e.SrcArrow && !e.DstArrow),
			pitch:    max(span+30, float64(caption)+32),
			stem:     max(84, float64(reach)+56) + depth/2,
		})
	}
	return leaves
}

// With a single linear spine there are no competing attachment sides.
// A disconnected cycle also has degree two, so walk the entire path.
func isJunctionChain(g *d2graph.Graph, leaves []junctionLeaf) bool {
	if len(g.Objects) != len(g.Edges)+1 {
		return false
	}
	next := map[*d2graph.Object]*d2graph.Object{}
	in := map[*d2graph.Object]bool{}
	for _, e := range g.Edges {
		if e.IsBranch() {
			continue
		}
		a, b := e.Src, e.Dst
		if e.SrcArrow && !e.DstArrow {
			a, b = b, a
		}
		if next[a] != nil || in[b] {
			return false
		}
		next[a], in[b] = b, true
	}
	if len(next)+len(leaves) != len(g.Edges) {
		return false
	}
	for start := range next {
		if !in[start] {
			count := 0
			for n := start; next[n] != nil; n = next[n] {
				count++
			}
			return count == len(next)
		}
	}
	return false
}

type junctionRow struct {
	host   *d2graph.Edge
	leaves []junctionLeaf
	room   int64
}

// Measure each row on the authored board. Reject an unprofitable fold
// before copying the board or projecting any placement dependencies.
func junctionRows(g *d2graph.Graph, leaves []junctionLeaf, fold bool) []junctionRow {
	index := make(map[*d2graph.Edge]int)
	var rows []junctionRow
	for _, l := range leaves {
		i, ok := index[l.host]
		if !ok {
			i = len(rows)
			index[l.host] = i
			rows = append(rows, junctionRow{host: l.host})
		}
		rows[i].leaves = append(rows[i].leaves, l)
	}
	horizontal := g.Root.Direction.Value == "left" || g.Root.Direction.Value == "right"
	changed := false
	for i := range rows {
		row := &rows[i]
		if fold {
			extra, folded := foldJunctionRow(row.host, row.leaves, horizontal)
			row.room = int64(math.Ceil(extra))
			changed = changed || folded
		}
		for _, l := range row.leaves {
			row.room += int64(math.Ceil(l.pitch + l.before))
		}
	}
	if fold && !changed {
		return nil
	}
	return rows
}

// The port pass owns this short-lived projection. Leaves and their
// provisional dependencies are omitted only from the ordinary solver.
func placeJunctionLeaves(ctx context.Context, g *d2graph.Graph, rows []junctionRow, fold bool) error {
	byID := make(map[string]*d2graph.Object, len(g.Objects))
	for _, o := range g.Objects {
		byID[o.AbsID()] = o
	}
	hosts := make(map[string]*d2graph.Edge, len(g.Edges))
	for _, e := range g.Edges {
		hosts[e.AbsID()] = e
	}
	deferred := map[*d2graph.Object]bool{}
	room := map[string]int64{}
	for i := range rows {
		row := &rows[i]
		id := row.host.AbsID()
		row.host = hosts[id]
		if row.host == nil {
			return errJunctionSpace
		}
		room[id] = row.room
		for j := range row.leaves {
			l := &row.leaves[j]
			l.node = byID[l.node.AbsID()]
			if l.node == nil {
				return errJunctionSpace
			}
			deferred[l.node] = true
		}
	}
	objects, children, edges := g.Objects, g.Root.ChildrenArray, g.Edges
	byName := g.Root.Children
	defer func() {
		g.Objects, g.Root.Children, g.Root.ChildrenArray, g.Edges = objects, byName, children, edges
	}()
	g.Root.Children = make(map[string]*d2graph.Object, len(byName))
	g.Objects = nil
	g.Root.ChildrenArray = nil
	g.Edges = nil
	for key, o := range byName {
		if !deferred[o] {
			g.Root.Children[key] = o
		}
	}
	for _, o := range objects {
		if !deferred[o] {
			g.Objects = append(g.Objects, o)
		}
	}
	for _, o := range children {
		if !deferred[o] {
			g.Root.ChildrenArray = append(g.Root.ChildrenArray, o)
		}
	}
	for _, e := range edges {
		if !deferred[e.Src] && !deferred[e.Dst] {
			g.Edges = append(g.Edges, e)
		}
	}
	if g.Root.Direction.Value == "" {
		g.Root.Direction.Value = "down"
	}
	if fold {
		p := planJunctionTracks(g, room)
		if p == nil {
			return errJunctionSpace
		}
		if err := p.place(ctx, g); err != nil {
			return err
		}
	} else if err := directedJunctionLayout(ctx, g, room); err != nil {
		return err
	}
	horizontal := g.Root.Direction.Value == "left" || g.Root.Direction.Value == "right"
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, row := r.host, r.leaves
		if !placeAlongHost(g, h, row, horizontal, 1) && !placeAlongHost(g, h, row, horizontal, -1) {
			return errJunctionSpace
		}
		for _, leaf := range row {
			g.Objects = append(g.Objects, leaf.node)
		}
	}
	return nil
}

// On a long fan, stagger the two sides by half a slot so every branch
// has a distinct tap. Put writers above (or left of) the wire and readers
// across from them. A one-way fan can alternate in declaration order.
func foldJunctionRow(h *d2graph.Edge, row []junctionLeaf, horizontal bool) (float64, bool) {
	n := len(row)
	if n < 4 {
		return 0, false
	}
	var incoming int
	step, length, caption := 72., 0., 0.
	for _, l := range row {
		if l.incoming {
			incoming++
		}
		caption = max(caption, l.caption)
		step = max(step, math.Ceil(l.pitch/2), caption+16)
		length += l.pitch
	}
	oneWay := incoming == 0 || incoming == n
	if (oneWay && n < 6) || (!oneWay && max(incoming, n-incoming) > (n+1)/2) {
		return 0, false
	}
	span, depth := h.LabelDimensions.Height, h.LabelDimensions.Width
	end := max(h.Src.Width, h.Dst.Width)
	if horizontal {
		span, depth = depth, span
		end = max(h.Src.Height, h.Dst.Height)
	}
	// The original 84px stem leaves room for most labels. A deep
	// caption needs its own slot. A tall terminal needs a full margin.
	gap := max(0., float64(span)+40-step)
	if !horizontal && span > 0 {
		gap = max(gap, float64(span)+2*caption+28-step)
	}
	if depth+16 > 84 {
		gap = step + float64(span) + 16
	}
	extra := max(0., 2*caption+24-step)
	if end/2+16 > 84 {
		extra = max(extra, step)
	}
	// A second row is worthwhile only if it saves at least a fifth of
	// the run once the caption and both end margins are included.
	if float64(n)*step+gap+extra > .8*length {
		return 0, false
	}
	if !oneWay {
		ordered := make([]junctionLeaf, n)
		a, b := 0, 1
		if incoming < n-incoming {
			a, b = b, a
		}
		for _, l := range row {
			if l.incoming {
				ordered[a] = l
				a += 2
			} else {
				ordered[b] = l
				b += 2
			}
		}
		copy(row, ordered)
	}
	// Folding adds a second row. Recover some height if the host
	// caption and both terminal boxes leave enough headroom.
	shorten := max(0, min(16, 68-end/2, 68-float64(depth)))
	if horizontal && span > 0 {
		shorten = min(shorten, 8)
	}
	for i := range row {
		row[i].stem -= shorten
		row[i].opposite = row[i].incoming
		if oneWay {
			row[i].opposite = i%2 == 0
		}
		row[i].pitch = step
	}
	row[n/2].before = gap
	return extra, true
}

// Distribute the leaves by measured size, reserving the opposite side for
// the host caption. A bend or an occupied row can disqualify this trial.
func placeAlongHost(g *d2graph.Graph, h *d2graph.Edge, row []junctionLeaf, horizontal bool, side float64) bool {
	if len(h.Route) < 2 || h.IsCurve {
		return false
	}
	axes := func(x, y float64) (float64, float64) {
		if horizontal {
			return x, y
		}
		return y, x
	}
	var length, stem float64
	for _, l := range row {
		length += l.pitch + l.before
		stem = max(stem, l.stem)
	}
	var start, across, longest float64
	for i, a := range h.Route[1:] {
		b := h.Route[i]
		x, y := axes(a.X, a.Y)
		u, v := axes(b.X, b.Y)
		if span := math.Abs(x - u); math.Abs(v-y) < .01 && span > longest {
			longest, start, across = span, min(x, u), y
		}
	}
	if longest+1 < length-30 {
		return false
	}
	cursor := start + (longest-length)/2
	for _, l := range row {
		o := l.node
		offset := side * stem
		if l.opposite {
			offset = -offset
		}
		cursor += l.before
		x, y := axes(cursor+l.pitch/2, across+offset)
		cursor += l.pitch
		o.TopLeft = geo.NewPoint(x-o.Width/2, y-o.Height/2)
		if o.HasLabel() {
			o.LabelPosition = new(label.InsideMiddleCenter.String())
		}
		// A free row must also clear wires between other objects.
		for _, e := range g.Edges {
			if len(e.Route) < 2 {
				continue
			}
			for i, p := range e.Route[1:] {
				if o.Contains(p) || o.Intersects(geo.Segment{Start: e.Route[i], End: p}, 8) {
					return false
				}
			}
			if e != h && e.Label.Value != "" && e.LabelPosition != nil {
				w, height := float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height)
				var fraction float64
				if e.LabelPercentage != nil {
					fraction = *e.LabelPercentage
				}
				if pt, _ := label.FromString(*e.LabelPosition).GetPointOnRoute(e.Route, e.StrokeWidth(), fraction, w, height); pt != nil && o.Overlaps(geo.Box{TopLeft: pt, Width: w, Height: height}) {
					return false
				}
			}
		}
		for _, other := range g.Objects {
			if o.TopLeft.X < other.TopLeft.X+other.Width+12 && o.TopLeft.X+o.Width+12 > other.TopLeft.X && o.TopLeft.Y < other.TopLeft.Y+other.Height+12 && o.TopLeft.Y+o.Height+12 > other.TopLeft.Y {
				return false
			}
		}
	}
	if h.Label.Value != "" {
		pos := label.OutsideTopCenter
		a, b := h.Route[0], h.Route[len(h.Route)-1]
		if (horizontal && a.X > b.X || !horizontal && a.Y < b.Y) != (side < 0) {
			pos = label.OutsideBottomCenter
		}
		// Center the label in its reserved gap between the staggered taps.
		if len(h.Route) == 2 && len(row) > 1 && row[0].opposite != row[1].opposite {
			if len(row)%2 == 1 {
				if pos == label.OutsideTopCenter {
					pos = label.UnlockedTop
				} else {
					pos = label.UnlockedBottom
				}
				along, _ := axes(b.X-a.X, b.Y-a.Y)
				h.LabelPercentage = new(.5 - row[0].pitch/2/along)
			}
		} else if len(h.Route) == 2 {
			// On a single row keep the caption centered when possible.
			// Otherwise slide it between taps in the host's own direction.
			// Keep 12px around the text and 10px around its background
			// for the 8px tap clearance and rounding at export.
			caption := d2target.Connection{Text: d2target.Text{
				Language:    h.Language,
				LabelWidth:  h.LabelDimensions.Width,
				LabelHeight: h.LabelDimensions.Height,
			}}
			_, _, width, height := caption.LabelFillBounds(0, 0)
			paint, _ := axes(width, height)
			text, _ := axes(float64(caption.LabelWidth), float64(caption.LabelHeight))
			needed := max(text/2+12, paint/2+10)
			nearest, shift := math.Inf(1), math.Inf(1)
			prev := 0.
			for i := 0; i <= len(row); i++ {
				next := longest
				if i < len(row) {
					c := row[i].node.Center()
					at, _ := axes(c.X, c.Y)
					next = at - start
					nearest = min(nearest, math.Abs(next-longest/2))
				}
				mid := (prev + next) / 2
				if next-prev >= 2*needed && math.Abs(mid-longest/2) < math.Abs(shift) {
					shift = mid - longest/2
				}
				prev = next
			}
			if nearest < needed && !math.IsInf(shift, 1) {
				if pos == label.OutsideTopCenter {
					pos = label.UnlockedTop
				} else {
					pos = label.UnlockedBottom
				}
				along, _ := axes(b.X-a.X, b.Y-a.Y)
				h.LabelPercentage = new(.5 + shift/along)
			}
		}
		h.LabelPosition = new(pos.String())
	}
	return true
}
