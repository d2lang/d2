package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func captionBox(c *d2target.Connection) geo.Box {
	if p := c.GetLabelTopLeft(); p != nil {
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
	}
	return geo.Box{}
}

type captionMove struct {
	edge     *d2graph.Edge
	original geo.Box
	side     string
	at       float64
}

// A panel can stretch a line or change its angle. Text and marker sizes
// stay fixed, and the label background rounds to whole pixels. Check
// the final positions of automatically placed captions in small panels.
func (p *Placement) checkCaptions(container *d2graph.Object) {
	if len(p.direct) == 0 || len(p.direct) > 64 || len(p.gd.objects) > 128 || len(p.children) > 0 || len(p.cross) > 0 {
		return
	}
	count := 0
	for _, e := range p.direct {
		if len(e.Route) < 2 || len(e.Route) > 64 || e.IsCurve {
			return
		}
		if e.Label.Value != "" && e.LabelPosition != nil {
			count++
		}
	}
	if count == 0 {
		return
	}
	occupied := make([]geo.Box, 0, len(p.gd.objects)+2*len(p.direct)+count+1)
	for _, o := range p.gd.objects {
		occupied = append(occupied, *o.Box)
	}
	if container.HasLabel() && container.LabelPosition != nil {
		if pt := container.GetLabelTopLeft(); pt != nil {
			occupied = append(occupied, geo.Box{TopLeft: pt, Width: float64(container.LabelDimensions.Width), Height: float64(container.LabelDimensions.Height)})
		}
	}
	labels := make([]captionMove, 0, count)
	var c d2target.Connection
	for _, e := range p.direct {
		if e.Label.Value != "" && e.LabelPosition != nil {
			d2exporter.ExportConnectionForLayout(&c, e, nil)
			if box := captionBox(&c); box.TopLeft != nil {
				labels = append(labels, captionMove{edge: e, original: box})
			}
		}
		src, dst := e.Arrowheads()
		if src != d2target.NoArrowhead {
			occupied = append(occupied, markerBox(e, e.Src, src, e.Route[0], e.Route[1]))
		}
		if dst != d2target.NoArrowhead {
			n := len(e.Route) - 1
			occupied = append(occupied, markerBox(e, e.Dst, dst, e.Route[n], e.Route[n-1]))
		}
	}

	var moves []captionMove
	for _, l := range labels {
		if l.edge.Attributes.LabelPosition == nil && !l.edge.HasIcon() && captionBlocked(l.edge, l.original, occupied, labels) {
			moves = append(moves, l)
		} else {
			occupied = append(occupied, l.original)
		}
	}
	if len(moves) == 0 {
		return
	}
	inner := container.LayoutInnerBox()
	for i := range moves {
		box := moves[i].place(inner, occupied, moves[i+1:], p.direct)
		if box.TopLeft == nil {
			return
		}
		occupied = append(occupied, box)
	}
	// Two captions may have to move together. Commit only a complete set.
	for i := range moves {
		m := &moves[i]
		m.edge.LabelPosition, m.edge.LabelPercentage = &m.side, &m.at
	}
}

func captionBlocked(e *d2graph.Edge, b geo.Box, occupied []geo.Box, remaining []captionMove) bool {
	for _, o := range occupied {
		if b.Overlaps(o) {
			return true
		}
	}
	for _, l := range remaining {
		if l.edge != e && b.Overlaps(l.original) {
			return true
		}
	}
	return false
}

func (m *captionMove) place(inner *geo.Box, occupied []geo.Box, remaining []captionMove, edges []*d2graph.Edge) geo.Box {
	var c d2target.Connection
	d2exporter.ExportConnectionForLayout(&c, m.edge, nil)
	side, at := label.FromString(c.LabelPosition).RouteFraction(c.LabelPercentage)
	length := geo.Route(c.Route).Length()
	if length <= 0 {
		return geo.Box{}
	}

	// Prefer a small shift along the wire. First leave the other captions
	// where they are, then allow the ones still to be placed to move away.
	for {
		for _, s := range [...]label.Position{side, label.UnlockedTop, label.UnlockedBottom, label.UnlockedMiddle} {
			c.LabelPosition = s.String()
			for _, delta := range [...]float64{0, 2, -2, 5, -5, 10, -10, 16, -16, 24, -24, 40, -40, 64, -64} {
				v := float64(float32(at + delta/length))
				if v < 0 || v > 1 {
					continue
				}
				c.LabelPercentage = v
				b := captionBox(&c)
				if b.TopLeft == nil || !inner.Contains(b.TopLeft) || !inner.Contains(&geo.Point{X: b.TopLeft.X + b.Width, Y: b.TopLeft.Y + b.Height}) || captionBlocked(m.edge, b, occupied, remaining) {
					continue
				}
				if m.coversWire(b, edges) {
					continue
				}
				m.side, m.at = c.LabelPosition, v
				return b
			}
		}
		if len(remaining) == 0 {
			return geo.Box{}
		}
		remaining = nil
	}
}

func (m *captionMove) coversWire(b geo.Box, edges []*d2graph.Edge) bool {
	for _, e := range edges {
		if e == m.edge {
			continue
		}
		for j, q := range e.Route[1:] {
			if hitsLoopStrip(b, geo.Segment{Start: e.Route[j], End: q}) {
				return true
			}
		}
	}
	return false
}
