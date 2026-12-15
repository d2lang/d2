package d2talalayout

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type junctionScore struct {
	collisions, crowded, crossings, bends int
	wire, branches, area                  float64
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
				if rect.gap(other.rect) < 0 && junctionStraddles(a, b, other.a, other.b) &&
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
				if box.rect.gap(l.rect) >= 0 {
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
