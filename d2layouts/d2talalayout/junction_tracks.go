package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// In a set of parallel paths the events that must line up are the gaps
// between nodes. A path with an extra step can consume an extra column
// without putting a bend in either the other paths or their bridges.
type junctionTrack struct {
	nodes                       []*d2graph.Object
	edges                       []*d2graph.Edge
	neighbors                   []*junctionTrack
	row                         int
	depth, caption, gap, center float64
}

type junctionColumn struct {
	width, caption, branch, room, inset float64
	tapped, shared                      bool
	center, tap, text                   float64
}

// A cell identifies a node by its row and column. For a bridge it
// identifies the gap before that column, between this row and the next.
type junctionCell struct{ row, column int }

type junctionTracks struct {
	rows                 []*junctionTrack
	owner                map[*d2graph.Edge]*junctionTrack
	bridges              []*d2graph.Edge
	rank                 map[*d2graph.Edge]int
	columns              []junctionColumn
	cells                map[string]junctionCell
	horizontal, reversed bool
	length               float64
}

func layoutJunctionTracks(ctx context.Context, g *d2graph.Graph, flat bool) bool {
	// A branch ending on a node belongs to a different placement.
	for _, e := range g.Edges {
		if (e.SrcEdge == nil) != (e.DstEdge == nil) {
			return false
		}
	}
	// An unbroken stack of ordinary containers leaves the same parallel
	// paths and bridges as a flat board. Fit their walls after placement.
	view := g
	if !flat {
		scope := junctionTrackScope(g)
		if scope == g.Root || g.Root.Layout != nil || g.Root.Shape.Value != "" {
			return false
		}
		for _, o := range g.Objects {
			if !plainJunctionObject(o, scope) || !o.IsContainer() && o.Parent != scope {
				return false
			}
		}
		for _, e := range g.Edges {
			if !e.IsBranch() && (e.Src.Parent != scope || e.Dst.Parent != scope) {
				return false
			}
		}
		view = &d2graph.Graph{Root: scope, Objects: scope.ChildrenArray, Edges: g.Edges}
	}
	p := planJunctionTracks(view, nil)
	if p == nil {
		return false
	}
	return tryDirectJunctions(ctx, g, func() error {
		place := p.place
		if !flat {
			place = func(ctx context.Context, part *d2graph.Graph) error {
				scope := junctionTrackScope(part)
				parent := scope.Parent
				defer projectJunctionScope(part, scope, func(*d2graph.Object) bool { return true })()
				if err := p.place(ctx, part); err != nil {
					return err
				}
				fitJunctionScopes(scope, parent, junctionContentBounds(part), nil, p.horizontal)
				return nil
			}
		}
		return d2ports.LayoutWithBranches(ctx, g, "tala", place, p.route)
	})
}

func junctionTrackScope(g *d2graph.Graph) *d2graph.Object {
	scope := g.Root
	for len(scope.ChildrenArray) == 1 && scope.ChildrenArray[0].IsContainer() {
		scope = scope.ChildrenArray[0]
	}
	return scope
}

// A folded fan reserves room on a single path. For parallel paths the
// bridge endpoints and captions determine the distance between nodes.
func planJunctionTracks(g *d2graph.Graph, room map[string]int64) *junctionTracks {
	dir := junctionDirection(g.Root)
	p := &junctionTracks{horizontal: dir == "left" || dir == "right", reversed: dir == "up" || dir == "left"}
	if !p.collect(g, room != nil) {
		return nil
	}
	single := room != nil
	if single != (len(p.rows) == 1) || !p.align() || !p.measure(room) {
		return nil
	}
	return p
}

// Find disjoint directed paths. Their adjacency must itself be a single
// path, so no bridge has to cross an intervening row of nodes.
func (p *junctionTracks) collect(g *d2graph.Graph, single bool) bool {
	next := make(map[*d2graph.Object]*d2graph.Edge)
	prev := make(map[*d2graph.Object]bool)
	var bridges []*d2graph.Edge
	for _, e := range g.Edges {
		if !single && (e.SrcArrowhead != nil || e.DstArrowhead != nil || e.StrokeWidth() > 5) {
			return false
		}
		if e.HasIcon() || junctionEndLabels(e) || e.Attributes.LabelPosition != nil || e.Language != "" || continuityHidden(e.Style) ||
			e.Style.Stroke != nil && e.Style.Stroke.Value == "transparent" {
			return false
		}
		if e.IsBranch() {
			if e.SrcEdge == nil || e.DstEdge == nil {
				return false
			}
			bridges = append(bridges, e)
			continue
		}
		a, b := e.Src, e.Dst
		if e.SrcArrow && !e.DstArrow {
			a, b = b, a
		}
		if next[a] != nil || prev[b] || a == b || !single && e.SrcArrow == e.DstArrow {
			return false
		}
		next[a], prev[b] = e, true
	}
	var paths []*junctionTrack
	owner := make(map[*d2graph.Edge]*junctionTrack, len(next))
	for _, o := range g.Objects {
		if o.Port != nil || o.Shape.Value != "" && o.Shape.Value != d2target.ShapeRectangle ||
			o.HasIcon() || o.Is3D() || o.IsMultiple() || o.ELKLayerConstraint != "" || o.Attributes.LabelPosition != nil ||
			o.Direction.Value != "" || o.Language != "" || continuityHidden(o.Style) ||
			o.Box == nil || o.Width < 1 || o.Height < 1 || o.StrokeWidth() > 5 ||
			float64(o.LabelDimensions.Width) > o.Width || float64(o.LabelDimensions.Height) > o.Height {
			return false
		}
		if prev[o] {
			continue
		}
		if next[o] == nil {
			return false
		}
		t := &junctionTrack{row: -1}
		for {
			t.nodes = append(t.nodes, o)
			e := next[o]
			if e == nil {
				break
			}
			t.edges = append(t.edges, e)
			owner[e] = t
			if o == e.Src {
				o = e.Dst
			} else {
				o = e.Src
			}
		}
		paths = append(paths, t)
	}
	if len(owner) != len(next) || len(paths) == 0 {
		return false
	}
	p.owner, p.bridges = owner, bridges
	if len(paths) == 1 {
		paths[0].row = 0
		p.rows = paths
		return len(bridges) == 0
	}
	for _, e := range bridges {
		a, b := owner[e.SrcEdge], owner[e.DstEdge]
		if a == nil || b == nil || a == b {
			return false
		}
		if slices.Contains(a.neighbors, b) {
			continue
		}
		a.neighbors = append(a.neighbors, b)
		b.neighbors = append(b.neighbors, a)
		if len(a.neighbors) > 2 || len(b.neighbors) > 2 {
			return false
		}
	}
	var first *junctionTrack
	for _, t := range paths {
		if len(t.neighbors) == 1 {
			first = t
			break
		}
	}
	for t := first; t != nil; {
		t.row = len(p.rows)
		p.rows = append(p.rows, t)
		var next *junctionTrack
		for _, u := range t.neighbors {
			if u.row < 0 {
				next = u
			}
		}
		t = next
	}
	return len(p.rows) == len(paths)
}

// Propagate strict order within each path and equality across bridges.
// At most one column per host is possible. A greater rank implies a
// contradictory cycle, for which the ordinary search can bend a path.
func (p *junctionTracks) align() bool {
	rank := make(map[*d2graph.Edge]int, len(p.owner))
	for {
		for _, t := range p.rows {
			at := 0
			for _, e := range t.edges {
				at = max(at, rank[e])
				if at >= len(p.owner) {
					return false
				}
				rank[e] = at
				at++
			}
		}
		changed := false
		for _, b := range p.bridges {
			x, y := rank[b.SrcEdge], rank[b.DstEdge]
			if x != y {
				changed = true
				rank[b.SrcEdge], rank[b.DstEdge] = max(x, y), max(x, y)
			}
		}
		if !changed {
			p.rank = rank
			p.tightenStarts()
			return true
		}
	}
}

// A path can start later if its first bridge waits on another path.
// Pull the preceding steps up to that event instead of stretching the
// incoming wire all the way back to column zero.
func (p *junctionTracks) tightenStarts() {
	if len(p.bridges) == 0 {
		return
	}
	linked := make(map[*d2graph.Edge]bool, 2*len(p.bridges))
	for _, b := range p.bridges {
		linked[b.SrcEdge], linked[b.DstEdge] = true, true
	}
	for _, t := range p.rows {
		for i, e := range t.edges {
			if !linked[e] {
				continue
			}
			for j, before := range t.edges[:i] {
				p.rank[before] = p.rank[e] - (i - j)
			}
			break
		}
	}
}

func (p *junctionTracks) axes(x, y float64) (float64, float64) {
	if p.horizontal {
		return x, y
	}
	return y, x
}

func (p *junctionTracks) point(along, across float64) *geo.Point {
	if p.reversed {
		along = p.length - along
	}
	x, y := p.axes(along, across)
	return geo.NewPoint(x, y)
}

func (p *junctionTracks) slot(e *d2graph.Edge) junctionCell {
	row := min(p.owner[e.SrcEdge].row, p.owner[e.DstEdge].row)
	return junctionCell{row, p.rank[e.SrcEdge] + 1}
}

const junctionStagger = 16

func (p *junctionTracks) measure(room map[string]int64) bool {
	p.columns = make([]junctionColumn, len(p.owner)+1)
	p.cells = make(map[string]junctionCell, len(p.owner)+len(p.rows))
	last := 0
	for _, t := range p.rows {
		col := p.rank[t.edges[0]]
		for i, o := range t.nodes {
			if i > 0 {
				e := t.edges[i-1]
				col = p.rank[e] + 1
				w, h := p.axes(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))
				p.columns[col].caption = max(p.columns[col].caption, w)
				// Include the renderer's end inset before reserving room
				// for the arrow and its junction marker on thick wires.
				stroke := e.StrokeWidth()
				tip, _ := d2target.DefaultArrowhead.Dimensions(stroke)
				p.columns[col].inset = max(p.columns[col].inset, 12+tip+stroke+(stroke+o.StrokeWidth())/2)
				if room != nil {
					span := room[e.AbsID()]
					if span == 0 {
						// Untapped links on a measured path still need enough
						// space for custom tips on both sides of their label.
						span = int64(math.Ceil(junctionCaptionSpan(e, p.horizontal) + 2*junctionEndMargin(e) + 10))
					}
					if span > maxResultCoordinate {
						return false
					}
					p.columns[col].room = float64(span)
				}
				t.caption = max(t.caption, h)
			}
			w, h := p.axes(o.Width, o.Height)
			t.depth = max(t.depth, h)
			p.columns[col].width = max(p.columns[col].width, w)
			p.cells[o.AbsID()] = junctionCell{t.row, col}
			last = max(last, col)
		}
	}
	// Each bridge uses a distinct gap on this pair of rows. A second
	// bridge on the other side of the same host needs a separate marker.
	used := make(map[junctionCell]bool, len(p.bridges))
	for _, e := range p.bridges {
		k := p.slot(e)
		if used[k] {
			return false
		}
		used[k] = true
		c := &p.columns[k.column]
		c.tapped = true
		c.shared = c.shared || used[junctionCell{k.row - 1, k.column}] || used[junctionCell{k.row + 1, k.column}]
		w, h := p.axes(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))
		c.branch = max(c.branch, w)
		// The captions on parallel hosts all face the same side.
		// They can occupy the space between boxes in a neighboring
		// row. Only reserve space on the occupied side.
		a, b := p.rows[k.row], p.rows[k.row+1]
		a.gap = max(a.gap, (a.depth+b.depth)/2+30, max(a.caption, b.caption)+20, h+40)
		// Long bridge captions can extend over the adjacent boxes.
		if p.horizontal && w > 24 {
			depth := max(a.depth, b.depth, 2*(max(a.caption, b.caption)+12))
			a.gap = max(a.gap, depth+h+22)
		}
	}
	p.rows[0].center = p.rows[0].depth / 2
	for i := 1; i < len(p.rows); i++ {
		p.rows[i].center = p.rows[i-1].center + p.rows[i-1].gap
	}
	p.spaceColumns(last)
	return true
}

func (p *junctionTracks) spaceColumns(last int) {
	// Columns reserve space for the caption and the taps independently.
	// Keep at least 36px from either box for the arrow and approach.
	along := 0.
	for i := 0; i <= last; i++ {
		c := &p.columns[i]
		if c.tapped {
			before, after := 36., max(36, c.inset)
			if c.caption > 0 {
				c.text = along + 18 + c.caption/2
				before += c.caption + 4
			}
			if !p.horizontal {
				// Horizontal bridges can put their captions after the
				// junctions, leaving the host caption before them.
				after = max(after, c.branch+18)
			}
			if c.shared {
				before += junctionStagger
				after += junctionStagger
			}
			c.tap = along + before
			along += before + after
		} else if i > 0 {
			gap := max(54, c.caption+40, c.room)
			c.text = along + gap/2
			along += gap
		}
		c.center = along + c.width/2
		along += c.width
	}
	p.length = along
}

func (p *junctionTracks) place(ctx context.Context, part *d2graph.Graph) error {
	// Provisional cross-path dependencies have been satisfied by the
	// common gaps. Commit only the original hosts via TALA's adapter.
	original := part.Edges
	defer func() { part.Edges = original }()
	part.Edges = nil
	for _, e := range original {
		if p.cells[e.Src.AbsID()].row == p.cells[e.Dst.AbsID()].row {
			part.Edges = append(part.Edges, e)
		}
	}
	if len(part.Edges) != len(p.owner) {
		return errJunctionSpace
	}
	input, err := newSeedInput(ctx, part)
	if err != nil {
		return err
	}
	for _, n := range input.graph.Nodes {
		if n.D2ID == nil || n.IsInvisible {
			return errJunctionSpace
		}
		k, ok := p.cells[*n.D2ID]
		if !ok {
			return errJunctionSpace
		}
		center := p.point(p.columns[k.column].center, p.rows[k.row].center)
		n.TopLeft = geo.NewPoint(center.X-n.Width/2, center.Y-n.Height/2)
		if n.Label != nil {
			n.Label.Position = label.InsideMiddleCenter
		}
	}
	for _, e := range input.graph.Edges {
		a, b := p.cells[*e.From.D2ID], p.cells[*e.To.D2ID]
		if a.row != b.row || a.column >= b.column {
			return errJunctionSpace
		}
		y := p.rows[a.row].center
		u, _ := p.axes(e.From.Width, e.From.Height)
		v, _ := p.axes(e.To.Width, e.To.Height)
		l, r := p.columns[a.column].center+u/2, p.columns[b.column].center-v/2
		e.Points = []*geo.Point{p.point(l, y), p.point(r, y)}
		if e.Label != nil {
			e.Label.Position = label.UnlockedTop
			e.LabelPercentage = (p.columns[b.column].text - l) / (r - l)
		}
	}
	return applySeedResult(ctx, part, seedResult{graph: input.graph, bindings: input.bindings})
}

func (p *junctionTracks) route(branches []*d2graph.Edge, route d2ports.BranchRouter) error {
	err := route(branches, func(b d2ports.BranchGeometry) *geo.Point {
		k := p.slot(b.Edge)
		c := p.columns[k.column]
		v := c.tap
		if c.shared {
			// Alternate offsets to give bridges on opposite sides of
			// one host distinct tap positions, even across four rows.
			if k.row%2 == 0 {
				v -= junctionStagger
			} else {
				v += junctionStagger
			}
		}
		return p.point(v, 0)
	})
	if err != nil || p.horizontal {
		return err
	}
	for _, e := range branches {
		if e.Label.Value == "" || len(e.Route) != 2 {
			continue
		}
		// Put all captions below their bridges (above for direction: up),
		// including on reverse-spelled arrows.
		pos := label.UnlockedBottom
		if (e.Route[0].X > e.Route[1].X) != p.reversed {
			pos = label.UnlockedTop
		}
		e.LabelPosition = new(pos.String())
		e.LabelPercentage = new(.5)
	}
	return nil
}
