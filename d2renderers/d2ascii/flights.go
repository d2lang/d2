package d2ascii

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

type gridGaps map[float64]int

// Use a prefix sum to move wires and their attached shapes together.
func (g gridGaps) offsets() func(float64) int {
	var keys []float64
	for k := range g {
		keys = append(keys, k)
	}
	sort.Float64s(keys)
	for i := 1; i < len(keys); i++ {
		g[keys[i]] += g[keys[i-1]]
	}
	return func(v float64) int {
		i := sort.Search(len(keys), func(i int) bool { return keys[i] > v })
		if i == 0 {
			return 0
		}
		return g[keys[i-1]]
	}
}

type flight struct {
	index    int
	from, to *geo.Point
}

type flightBend struct {
	elbow, caption    float64 // insets from the receiver and caption center
	advance, at, lead float64 // optional extra step to reuse columns on long pipelines
}

func (a *ASCIIartist) planFlights(yOffset int, br *d2target.Point) map[int]flightBend {
	type stop struct {
		actor string
		row   int
	}
	type arrival struct {
		tip      geo.Point
		fromLeft bool
	}
	arrivals := make(map[arrival]bool)
	first := make(map[stop]float64)
	rows, cols := gridGaps{}, gridGaps{}
	var flights []flight
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.Opacity <= 0 || !c.IsSlantedMessage() || c.SequenceLost {
			continue
		}
		from, to := c.Route[0], c.Route[1]
		if from.Y > to.Y {
			from, to = to, from
		}
		flights = append(flights, flight{i, from, to})
		arrivals[arrival{*to, from.X < to.X}] = true
		// Distinct sends and deliveries can round to one cell. Keep true
		// ties intact and reserve one row for every later instant.
		for j, p := range c.Route {
			actor := c.Src
			if j == 1 {
				actor = c.Dst
			}
			_, row := a.calibrateXY(0, p.Y+float64(yOffset))
			key := stop{actor, int(row)}
			if old, ok := first[key]; ok && old != p.Y {
				rows[max(old, p.Y)] = int(a.fh / a.scale)
				first[key] = min(old, p.Y)
			} else {
				first[key] = p.Y
			}
		}
	}
	if len(flights) == 0 {
		return nil
	}
	// Group pipelines in send order regardless of connection paint order.
	sort.Slice(flights, func(i, j int) bool {
		p, q := flights[i], flights[j]
		if p.from.X != q.from.X {
			return p.from.X < q.from.X
		}
		if p.to.X != q.to.X {
			return p.to.X < q.to.X
		}
		return p.from.Y < q.from.Y
	})
	bends := make(map[int]flightBend)
	for len(flights) > 0 {
		n := 1
		p := flights[0]
		for n < len(flights) && flights[n].from.X == p.from.X && flights[n].to.X == p.to.X && flights[n-1].to.Y > flights[n].from.Y {
			n++
		}
		if n > 1 {
			a.pipeline(flights[:n], rows, cols, bends)
		}
		flights = flights[n:]
	}
	// At a turnaround, give the outgoing leg its own row. When
	// separating flights, reserve that row before any later delivery
	// or closing frame can claim it.
	turns := make(map[int]float64)
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.SequenceRole != "message" || c.Opacity <= 0 || len(c.Route) != 2 {
			continue
		}
		p, q := c.Route[0], c.Route[1]
		if p.Y > q.Y || p.Y == q.Y && c.SrcArrow != d2target.NoArrowhead {
			p, q = q, p
		}
		if arrivals[arrival{*p, q.X < p.X}] {
			turns[i] = p.Y
			if len(rows) > 0 || len(bends) > 0 {
				rows[math.Nextafter(p.Y, math.Inf(1))] = int(a.fh / a.scale)
			}
		}
	}
	if len(rows) == 0 && len(cols) == 0 && len(turns) == 0 {
		return bends
	}
	// Keep the render target immutable for later SVG or text exports.
	dx, dy := cols.offsets(), rows.offsets()
	br.X += dx(math.Inf(1))
	br.Y += dy(math.Inf(1))
	a.diagram.Shapes = slices.Clone(a.diagram.Shapes)
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		x, y := dx(float64(s.Pos.X)), dy(float64(s.Pos.Y))
		s.Width += dx(float64(s.Pos.X+s.Width)) - x
		s.Height += dy(float64(s.Pos.Y+s.Height)) - y
		s.Pos.X += x
		s.Pos.Y += y
	}
	a.diagram.Connections = slices.Clone(a.diagram.Connections)
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		c.Route = slices.Clone(c.Route)
		for j, p := range c.Route {
			y := p.Y + float64(dy(p.Y))
			if t, ok := turns[i]; ok {
				y = max(y, t+float64(dy(t))+a.fh/a.scale)
			}
			c.Route[j] = geo.NewPoint(p.X+float64(dx(p.X)), y)
		}
		if b := bends[i]; b.advance != 0 {
			b.at += float64(dy(b.at)+yOffset) - b.lead
			bends[i] = b
		}
	}
	return bends
}

// The first part turns closest to the receiver. Each subsequent part
// passes beside it. Peak concurrency bounds the width.
func (a *ASCIIartist) pipeline(run []flight, rows, cols gridGaps, bends map[int]flightBend) {
	depth := 0
	var width float64
	for i, first := 0, 0; i < len(run); i++ {
		for run[first].to.Y <= run[i].from.Y {
			first++
		}
		depth = max(depth, i-first+1)
		c := &a.diagram.Connections[run[i].index]
		w := float64(c.LabelWidth)
		if c.Language != "markdown" {
			w, _ = a.labelGridSize(c.PlainCaption())
		}
		width = max(width, w)
	}
	// A batch of 'depth' sends needs at most depth-1 additional columns
	// for the previous batch's remaining deliveries.
	lanes := min(len(run), 2*depth-1)
	if lanes == len(run) {
		depth = lanes
	}
	p := run[0]
	cell := math.Copysign(a.fw/a.scale, p.to.X-p.from.X)
	inset := float64(1+2*lanes) * cell
	gap := width + math.Abs(inset) + 3*math.Abs(cell) - math.Abs(p.to.X-p.from.X)
	if gap > 0 {
		mid := (p.to.X + p.from.X) / 2
		cols[mid] = max(cols[mid], int(math.Ceil(gap)))
	}
	for i, f := range run {
		elbow := float64(3+2*(lanes-depth+i%depth)) * cell
		bends[f.index] = flightBend{elbow: elbow, caption: inset / 2}
		if i == 0 || i%depth != 0 {
			continue
		}
		// Before reusing the columns, advance any unfinished wires toward
		// the receiver in delivery order, one per row to avoid crossings.
		for j := i - 1; j >= 0 && run[j].to.Y > f.from.Y; j-- {
			b := bends[run[j].index]
			b.advance = float64(2*depth) * cell
			b.at = f.from.Y
			b.lead = float64(i-j) * a.fh / a.scale
			rows[b.at] = max(rows[b.at], int(b.lead+2*a.fh/a.scale))
			bends[run[j].index] = b
		}
	}
}

// Use the ordinary centered step for a single slanted message.
func (b flightBend) route(p, q *geo.Point) []*geo.Point {
	left, right := (p.X+q.X)/2, (p.X+q.X)/2
	if b.elbow != 0 {
		if p.Y < q.Y {
			left = q.X - b.elbow
			right = left + b.advance
		} else {
			right = p.X - b.elbow
			left = right + b.advance
		}
	}
	route := []*geo.Point{p, geo.NewPoint(left, p.Y)}
	if b.advance != 0 {
		route = append(route, geo.NewPoint(left, b.at), geo.NewPoint(right, b.at))
	}
	return append(route, geo.NewPoint(right, q.Y), q)
}
