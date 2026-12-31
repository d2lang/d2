package d2talalayout

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

type junctionScore struct {
	collisions, crowded, crossings, bends, nearMisses int
	wire, branches, area, shared                      float64
}

func (s junctionScore) clear() bool {
	return s.collisions == 0 && s.crossings == 0 && s.crowded == 0
}

func (s junctionScore) betterThan(base junctionScore) bool {
	if s.collisions > base.collisions || s.crowded > base.crowded || s.crossings > base.crossings {
		return false
	}
	// Measure in pixels. Use the branch router's 36px per turn, count the
	// newly routed branches twice, and convert area to a comparable length.
	// A tie (including subpixel variations) keeps the original placement.
	cost := func(m junctionScore) float64 {
		return m.wire + m.branches + math.Sqrt(m.area) + 36*float64(m.bends+2*m.collisions+4*m.crossings+4*m.crowded)
	}
	// A modestly longer clear route can be preferable to a tightly
	// packed drawing with both detours and collisions.
	if s.clear() && !base.clear() && s.bends < base.bends && s.area <= base.area {
		return cost(s) < 1.15*cost(base)
	}
	return cost(s)+1 < cost(base)
}

func (s *junctionScore) obstructed(junction bool) {
	if junction {
		s.crowded++
	} else {
		s.collisions++
	}
}

// A proper crossing straddles both lines. Ignore endpoint contacts, allowing
// the same subpixel slack as the branch router when it snaps a projection.
func junctionStraddles(a, b, p, q *geo.Point) bool {
	dx, dy := b.X-a.X, b.Y-a.Y
	u := dx*(p.Y-a.Y) - dy*(p.X-a.X)
	v := dx*(q.Y-a.Y) - dy*(q.X-a.X)
	tol := .001 * max(math.Abs(dx), math.Abs(dy))
	return min(u, v) < -tol && max(u, v) > tol
}

// Measure the completed drawing. Placement edges can disappear entirely
// when the real wires are restored, and one branch may join two such wires.
func scoreJunctions(ctx context.Context, g *d2graph.Graph) (junctionScore, error) {
	if err := ctx.Err(); err != nil {
		return junctionScore{}, err
	}
	var s junctionScore
	type obstacle struct {
		rect       finishRect
		node       *d2graph.Object
		edge, host *d2graph.Edge
	}
	boxes := make([]obstacle, 0, len(g.Objects)+2*len(g.Edges))
	inf := math.Inf(1)
	bounds := finishRect{inf, inf, -inf, -inf}
	visible := talapaint.New(g)
	for _, o := range g.Objects {
		if o.Style.Opacity != nil {
			if v, err := strconv.ParseFloat(o.Style.Opacity.Value, 64); err == nil && v == 0 {
				continue
			}
		}
		if o.Port != nil || visible.Spacer(o) {
			continue
		}
		body := finishBox(o.TopLeft, o.Width, o.Height)
		bounds = bounds.union(body)
		if !o.IsContainer() {
			boxes = append(boxes, obstacle{rect: body, node: o})
		}
		// A leaf already covers its interior caption.
		if o.HasLabel() && o.LabelPosition != nil {
			pos := label.FromString(*o.LabelPosition)
			if o.IsContainer() || pos.IsOutside() || pos.IsBorder() {
				r := finishBox(o.GetLabelTopLeft(), float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height))
				boxes = append(boxes, obstacle{rect: r, node: o})
			}
		}
	}
	segments := 0
	paths := make(map[*d2graph.Edge]d2target.IconMotionPath, len(g.Edges))
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return junctionScore{}, err
		}
		if len(e.Route) < 2 {
			continue
		}
		c := d2exporter.ToConnection(e, g.Theme)
		if c.Opacity == 0 || strings.EqualFold(c.Stroke, "transparent") {
			continue
		}
		path := c.EndpointMotionPath(e.EndpointStrokeWidths())
		paths[e] = path
		segments += max(0, len(path.Points)-1)
		s.wire += path.Length()
		if e.IsBranch() {
			s.branches += path.Length()
		}
		s.bends += len(e.Route) - 2
		// A marker painted over the first turn can point away from its
		// intended endpoint even if the centerline is unobstructed.
		if !e.IsCurve && len(c.Route) > 2 {
			for i, run := range d2ports.MarkerRuns(e) {
				k := i * (len(c.Route) - 1)
				tip, prev := c.Route[k], c.Route[k+1-2*i]
				if math.Hypot(prev.X-tip.X, prev.Y-tip.Y) < run-1 {
					s.crowded++
				}
			}
		}
		if c.HasLabel() {
			if p := c.GetLabelTopLeft(); p != nil {
				x, y, w, h := math.Round(p.X), math.Round(p.Y), float64(c.LabelWidth), float64(c.LabelHeight)
				if c.Fill != "" {
					x, y, w, h = c.LabelFillBounds(x, y)
				}
				boxes = append(boxes, obstacle{rect: finishRect{x, y, x + w, y + h}, edge: e})
			}
		}
		if p := c.GetIconPosition(); p != nil {
			size := float64(c.IconSize())
			boxes = append(boxes, obstacle{rect: finishBox(p, size, size), edge: e})
		}
		for i, l := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
			if l != nil {
				boxes = append(boxes, obstacle{rect: finishBox(c.GetArrowheadLabelPosition(i == 1), float64(l.LabelWidth), float64(l.LabelHeight)), edge: e})
			}
		}
	}
	// A junction must stay clear of every other wire, label and junction.
	// Use the painted centerline, including its rounded bends and arrow gaps.
	for _, e := range g.Edges {
		if !e.IsBranch() || len(paths[e].Points) == 0 {
			continue
		}
		for i, host := range [2]*d2graph.Edge{e.SrcEdge, e.DstEdge} {
			path, ok := paths[host]
			if !ok {
				continue
			}
			d := [2]float64{e.SrcEdgePosition, e.DstEdgePosition}[i] * path.Length()
			p := path.PointAt(d)
			boxes = append(boxes, obstacle{rect: finishRect{p.X - 8, p.Y - 8, p.X + 8, p.Y + 8}, edge: e, host: host})
			src, dst := host.Arrowheads()
			a, _ := src.Dimensions(host.StrokeWidth())
			b, _ := dst.Dimensions(host.StrokeWidth())
			if d < a+10 || path.Length()-d < b+10 {
				s.crowded++
			}
		}
	}
	for i, a := range boxes {
		bounds = bounds.union(a.rect)
		for _, b := range boxes[:i] {
			if a.node != nil && a.node == b.node || a.rect.gap(b.rect) >= 0 {
				continue
			}
			s.obstructed(a.host != nil || b.host != nil)
		}
	}
	type segment struct {
		a, b *geo.Point
		rect finishRect
	}
	lines := make([]segment, 0, segments)
	for _, e := range g.Edges {
		points := paths[e].Points
		start := len(lines)
		for i := 1; i < len(points); i++ {
			if err := ctx.Err(); err != nil {
				return junctionScore{}, err
			}
			a, b := &points[i-1], &points[i]
			rect := finishBox(a, 0, 0).union(finishBox(b, 0, 0))
			bounds = bounds.union(rect)
			for _, other := range lines[:start] {
				// A common endpoint is intentional. Count only the
				// distance that the two painted tracks run together.
				gap := rect.gap(other.rect)
				if gap == 0 {
					if a.X == b.X && other.a.X == other.b.X {
						s.shared += min(rect[3], other.rect[3]) - max(rect[1], other.rect[1])
					} else if a.Y == b.Y && other.a.Y == other.b.Y {
						s.shared += min(rect[2], other.rect[2]) - max(rect[0], other.rect[0])
					}
				}
				if gap < 0 && junctionStraddles(a, b, other.a, other.b) &&
					junctionStraddles(other.a, other.b, a, b) {
					s.crossings++
				}
			}
			lines = append(lines, segment{a, b, rect})
		}
		for _, box := range boxes {
			if box.edge == e || box.host == e || box.node == e.Src || box.node == e.Dst {
				continue
			}
			for _, l := range lines[start:] {
				if gap := box.rect.gap(l.rect); gap >= 0 {
					// The centerline can miss a label while the
					// branch stroke still touches it.
					if gap <= 2 && e.IsBranch() {
						s.nearMisses++
					}
					continue
				}
				// For a diagonal, overlapping axis-aligned bounds alone
				// do not imply that the actual stroke enters the box.
				if l.a.X != l.b.X && l.a.Y != l.b.Y {
					r := box.rect
					b := geo.Box{TopLeft: &geo.Point{X: r[0], Y: r[1]}, Width: r[2] - r[0], Height: r[3] - r[1]}
					if !b.Contains(l.a) && !b.Intersects(geo.Segment{Start: l.a, End: l.b}, 0) {
						continue
					}
				}
				s.obstructed(box.host != nil)
				break
			}
		}
	}
	if bounds[0] != inf {
		s.area = (bounds[2] - bounds[0]) * (bounds[3] - bounds[1])
	}
	return s, ctx.Err()
}

// Give a marker room by sliding the segment adjacent to the first
// turn. An L-shaped route also needs a new contact on the opposite
// face. Never move a named socket or change the direction of approach.
func openJunctionTurn(e *d2graph.Edge, i int, run float64) []*geo.Point {
	route := e.Route
	k, step := i*(len(route)-1), 1-2*i
	tip, bend, other := route[k], *route[k+step], *route[k+2*step]
	dx, dy := bend.X-tip.X, bend.Y-tip.Y
	if run <= 1+math.Abs(dx)+math.Abs(dy) {
		return nil
	}
	if dx != 0 && dy == 0 && bend.X == other.X {
		bend.X = tip.X + math.Copysign(math.Ceil(run), dx)
		other.X = bend.X
	} else if dy != 0 && dx == 0 && bend.Y == other.Y {
		bend.Y = tip.Y + math.Copysign(math.Ceil(run), dy)
		other.Y = bend.Y
	} else {
		return nil
	}
	pt := &other
	if len(route) == 3 {
		o := [2]*d2graph.Object{e.Dst, e.Src}[i]
		if len(o.ChildrenArray) > 0 || o.Style.BorderRadius != nil || o.Is3D() || o.IsMultiple() {
			return nil
		}
		const corner = 6
		if dx != 0 && (bend.X < o.TopLeft.X+corner || bend.X > o.TopLeft.X+o.Width-corner) ||
			dy != 0 && (bend.Y < o.TopLeft.Y+corner || bend.Y > o.TopLeft.Y+o.Height-corner) {
			return nil
		}
		var ok bool
		pt, ok = shape.TraceBorderHit(o.ToShape(), &other, &bend)
		if !ok || pt.X != bend.X && pt.Y != bend.Y || (pt.X-bend.X)*(other.X-bend.X)+(pt.Y-bend.Y)*(other.Y-bend.Y) <= 0 {
			return nil
		}
	} else {
		next, prev := route[k+3*step], route[k+2*step]
		if len(route) == 4 && (prev.X-next.X)*(other.X-next.X)+(prev.Y-next.Y)*(other.Y-next.Y) <= 0 {
			return nil // do not reverse the other terminal
		}
		for _, o := range [2]*d2graph.Object{e.Src, e.Dst} {
			if o.Contains(&other) || o.Contains(&bend) || o.Intersects(geo.Segment{Start: &bend, End: &other}, 0) {
				return nil
			}
		}
		if dx != 0 && (next.Y != other.Y || next.X == other.X) || dy != 0 && (next.X != other.X || next.Y == other.Y) {
			return nil
		}
	}
	out := slices.Clone(route)
	out[k+step], out[k+2*step] = &bend, pt
	return out
}

// Ordinary hosts are routed before branches. Check the full board once
// for all proposed adjustments, while the taps are still free to move.
func clearJunctionElbows(ctx context.Context, g *d2graph.Graph) error {
	var saved map[*d2graph.Edge][]*geo.Point
	var before junctionScore
	for _, e := range g.Edges {
		if e.IsCurve || e.IsBranch() || len(e.Route) < 3 || e.Src == e.Dst ||
			e.Src.Port != nil || e.Dst.Port != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil ||
			e.MemberAddress != nil || e.Attributes.LabelPosition != nil || junctionEndLabels(e) || e.HasIcon() {
			continue
		}
		for i, run := range d2ports.MarkerRuns(e) {
			trial := openJunctionTurn(e, i, run)
			if trial == nil {
				continue
			}
			if saved == nil {
				var err error
				before, err = scoreJunctions(ctx, g)
				if err != nil {
					return err
				}
				saved = make(map[*d2graph.Edge][]*geo.Point)
			}
			if saved[e] == nil {
				saved[e] = e.Route
			}
			e.Route = trial
		}
	}
	if saved == nil {
		return nil
	}
	after, err := scoreJunctions(ctx, g)
	if err != nil || !after.betterThan(before) {
		for e, r := range saved {
			e.Route = r
		}
	}
	return err
}
