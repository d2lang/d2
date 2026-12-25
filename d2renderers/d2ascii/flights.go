package d2ascii

import (
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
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
	track             int     // One-based column of an out-of-order run, counted from the receiver.
	separate          bool    // A simultaneous receipt crosses the dispatch on this column.
	elbow, caption    float64 // insets from the receiver and caption center
	advance, at, lead float64 // optional extra step to reuse columns on long pipelines
}

// Use a fixed-width terminal's own measurements. Reserve the extra cells
// inside the original extents, keeping lifelines, wire tips and frames in
// the same coordinate system. Shared positions take the largest request.
func (a *ASCIIartist) reserveTextCells(rows, cols gridGaps) {
	frames := make(map[string]*d2target.Shape)
	var stops []float64
	var spans []*d2target.Shape
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		if s.SequenceRole == "span" && s.Opacity > 0 {
			spans = append(spans, s)
		}
		if s.SequenceRole == "group" {
			frames[s.ID] = s
			if s.Opacity > 0 {
				stops = append(stops, float64(s.Pos.Y+s.Height))
			}
		}
	}
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		note := s.SequenceRole == "note"
		span := s.SequenceRole == "span"
		text := a.sequenceText(s)
		guard := s.SequenceRole == "branch"
		frame := s.SequenceRole == "group"
		if s.Opacity <= 0 || !(text || span || note || guard || frame || s.IsSequenceHeader() || s.SequenceRole == "event") || s.Label == "" {
			continue
		}
		w, h := (asciicanvas.Caption{Text: s.VisualLabel(), DisplayWidth: true}).Size()
		if frame {
			// Actor and message groups can have much narrower graphical
			// titles than their terminal text. Keep both walls intact.
			if !label.FromString(s.LabelPosition).IsOutside() {
				left, right := float64(s.Pos.X), float64(s.Pos.X+s.Width)
				a.reserveRun(cols, left, right, float64(w+2)*a.fw/a.scale-(right-left))
			}
			continue
		}
		if guard {
			// The branch box measures only its caption. The available
			// space ends at the first live activation or the frame wall.
			// A quoted branch ID may itself contain dots.
			for dot := strings.LastIndexByte(s.ID, '.'); dot >= 0; dot = strings.LastIndexByte(s.ID[:dot], '.') {
				frame := frames[s.ID[:dot]]
				if frame == nil || frame.Level+1 != s.Level {
					continue
				}
				left, right := float64(s.Pos.X)+label.PADDING, float64(frame.Pos.X+frame.Width)
				for _, bar := range spans {
					x := float64(bar.Pos.X)
					// Preserve deliberate masks where a tight requested width
					// already put the graphical guard across an activation.
					if x >= left+float64(s.LabelWidth) && x < right && bar.Pos.Y < s.Pos.Y+s.Height && s.Pos.Y < bar.Pos.Y+bar.Height {
						right = x
					}
				}
				a.reserveRun(cols, left, right, float64(w+2)*a.fw/a.scale-(right-left))
				break
			}
			continue
		}
		if sequenceOutsideLabel(s) {
			// A pinned side caption must fit between the body and
			// the neighboring lane, including a gap next to the outline.
			extra := int(math.Ceil(float64(w+1)*a.fw/a.scale)) - s.LabelWidth
			if extra > 0 {
				x := float64(s.Pos.X)
				switch {
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_LEFT_"):
					cols[x] = max(cols[x], extra)
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_RIGHT_"):
					x += float64(s.Width) + 1
					cols[x] = max(cols[x], extra)
				}
			}
			continue
		}
		// A rectangle uses both endpoints. A page excludes its final
		// column and row and needs an extra cell for the folded corner.
		if !text {
			w, h = w+2, h+1
		}
		if span {
			// Keep a clear cell between an inside caption and each wall.
			w++
		} else if note {
			w++
			h++
		} else if s.Type == d2target.ShapeDiamond {
			// A diamond's first and last text rows occupy less than
			// the full width. Leave space for both sloping sides.
			w += max(2, w/3)
			h++
		}
		if extra := int(math.Ceil((float64(w)*a.fw/a.scale - float64(s.Width)) / 2)); !text && extra > 0 {
			inset := 1.0
			if span {
				// Widen the body without stretching a nested activation
				// that straddles either side of the parent bar.
				inset = min(float64(s.Width)/4, a.fw/a.scale)
			}
			left, right := float64(s.Pos.X)+inset, float64(s.Pos.X+s.Width)-inset
			cols[left], cols[right] = max(cols[left], extra), max(cols[right], extra)
		}
		_, height := a.calibrateXY(0, float64(s.Height))
		if extra := h - int(height); extra > 0 {
			y := float64(s.Pos.Y+s.Height) - 1
			rows[y] = max(rows[y], int(math.Ceil(float64(extra)*a.fh/a.scale)))
		}
	}
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.SequenceRole != "message" || c.Opacity <= 0 || len(c.Route) < 2 {
			continue
		}
		if len(stops) > 0 {
			for _, p := range c.Route {
				stops = append(stops, p.Y)
			}
		}
		w := 0
		if c.Language != "markdown" && c.HasLabel() {
			w, _ = (asciicanvas.Caption{Text: c.PlainCaption(), DisplayWidth: true}).Size()
		}
		ends := 0
		for _, end := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
			if end != nil {
				columns, _ := (asciicanvas.Caption{Text: end.Label, DisplayWidth: true}).Size()
				ends += columns + 1
			}
		}
		w = max(w, ends)
		if w == 0 {
			continue
		}
		left, right := c.Route[0].X, c.Route[1].X
		// Even above a dotted rule the text belongs inside its endpoints.
		// Keep one blank cell between the wait and each lifeline.
		if isDottedSeparator(c) {
			w++
		}
		gap := float64(w+2)*a.fw/a.scale - math.Abs(right-left)
		if gap > 0 && isDottedSeparator(c) && c.Src == c.Dst {
			// A local wait straddles one lifeline. Add space at both
			// ends of the rule so the actor stays under its own header.
			half := int(math.Ceil(gap / 2))
			lo, hi := min(left, right)+1, max(left, right)
			cols[lo], cols[hi] = max(cols[lo], half), max(cols[hi], half)
			continue
		}
		a.reserveRun(cols, left, right, gap)
	}
	// A note, an event or a repeated header can start in the text row where
	// the frame above it closes. Start it a row lower instead.
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		if s.Opacity <= 0 || s.SequenceRole != "note" && s.SequenceRole != "event" && s.SequenceRole != "repeat" {
			continue
		}
		top := float64(s.Pos.Y)
		for _, frame := range frames {
			gap := top - float64(frame.Pos.Y+frame.Height)
			if frame.Opacity > 0 && gap >= 0 && gap < a.fh/a.scale {
				rows[top] = max(rows[top], int(math.Ceil(a.fh/a.scale-gap)))
			}
		}
	}
	// The last arrow and nested frames can end in a single text
	// row. Reserve space before each closing border so later
	// borders and messages shift with it.
	sort.Float64s(stops)
	for _, frame := range frames {
		end := float64(frame.Pos.Y + frame.Height)
		i := sort.SearchFloat64s(stops, end)
		if frame.Opacity <= 0 || i == 0 {
			continue
		}
		if extra := int(math.Ceil(a.fh/a.scale - (end - stops[i-1]))); extra > 0 {
			rows[end] = max(rows[end], extra)
		}
	}
}

// Widen a lane gap rather than splitting an intervening participant's
// header when a long message passes through its center.
func (a *ASCIIartist) reserveRun(cols gridGaps, x1, x2, gap float64) {
	if gap <= 0 || x1 == x2 {
		return
	}
	mid := (x1 + x2) / 2
	for i := range a.diagram.Shapes {
		actor := &a.diagram.Shapes[i]
		if actor.SequenceRole != "actor" {
			continue
		}
		left, right := float64(actor.Pos.X), float64(actor.Pos.X+actor.Width)
		if mid > left && mid <= right {
			if left > min(x1, x2) {
				mid = left
			} else if right+1 < max(x1, x2) {
				mid = right + 1
			}
			break
		}
	}
	cols[mid] = max(cols[mid], int(math.Ceil(gap)))
}

func (a *ASCIIartist) planSequenceGrid(yOffset int, br *d2target.Point) map[int]flightBend {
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
	flat := make(map[int][]flight)
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.Opacity <= 0 || c.SequenceRole != "message" || len(c.Route) != 2 || c.SequenceLost || isDottedSeparator(c) {
			continue
		}
		from, to := c.Route[0], c.Route[1]
		if from.Y == to.Y {
			// Flat wires can overlap even with four distinct endpoints.
			// Keep disjoint calls on the same row.
			if from.X > to.X {
				from, to = to, from
			}
			_, row := a.calibrateXY(0, from.Y+float64(yOffset))
			for _, other := range flat[int(row)] {
				if from.Y != other.from.Y && from.X < other.to.X && to.X > other.from.X {
					rows[max(from.Y, other.from.Y)] = int(a.fh / a.scale)
				}
			}
			flat[int(row)] = append(flat[int(row)], flight{i, from, to})
		} else if c.IsSlantedMessage() {
			if from.Y > to.Y {
				from, to = to, from
			}
			flights = append(flights, flight{i, from, to})
			arrivals[arrival{*to, from.X < to.X}] = true
		}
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
	a.reserveTextCells(rows, cols)
	if len(flights) == 0 && len(rows) == 0 && len(cols) == 0 {
		return nil
	}
	// A horizontal message can pass an earlier diagonal. Include it in
	// the run so its caption doesn't cover a still-live vertical leg.
	if len(flights) > 0 {
		for _, row := range flat {
			for _, f := range row {
				c := &a.diagram.Connections[f.index]
				if (c.SrcArrow == d2target.NoArrowhead) == (c.DstArrow == d2target.NoArrowhead) {
					continue
				}
				f.from, f.to = c.Route[0], c.Route[1]
				if c.SrcArrow != d2target.NoArrowhead {
					f.from, f.to = f.to, f.from
				}
				flights = append(flights, f)
			}
		}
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
	// Opposite sends on the same two lanes need separate vertical legs.
	// The centered steps would otherwise merge throughout their overlap.
	runs := map[[2]float64][]flight{}
	for len(flights) > 0 {
		n := 1
		p := flights[0]
		latest := p.to.Y
		unordered := false
		for n < len(flights) && flights[n].from.X == p.from.X && flights[n].to.X == p.to.X && latest > flights[n].from.Y {
			unordered = unordered || flights[n].to.Y < latest
			latest = max(latest, flights[n].to.Y)
			n++
		}
		if n > 1 {
			a.pipeline(flights[:n], unordered, rows, cols, bends)
		}
		runs[[2]float64{p.from.X, p.to.X}] = append(runs[[2]float64{p.from.X, p.to.X}], flights[:n]...)
		flights = flights[n:]
	}
	for endpoints, forward := range runs {
		if endpoints[0] >= endpoints[1] {
			continue
		}
		backward := runs[[2]float64{endpoints[1], endpoints[0]}]
		if len(backward) == 0 {
			continue
		}
		a.crossedFlights(forward, backward, rows, cols, bends)
	}
	// At a turnaround, give the outgoing leg its own row. When
	// separating flights, reserve that row before any later delivery
	// or closing frame can claim it.
	turns := make(map[int]float64)
	reserveTurns := len(rows) > 0 || len(bends) > 0
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.SequenceRole != "message" || c.Opacity <= 0 || len(c.Route) != 2 {
			continue
		}
		p, q := c.Route[0], c.Route[1]
		sender := c.Src
		if p.Y > q.Y || p.Y == q.Y && c.SrcArrow != d2target.NoArrowhead {
			p, q = q, p
			sender = c.Dst
		}
		if bends[i].separate || arrivals[arrival{*p, q.X < p.X}] {
			turns[i] = p.Y
			// The outgoing leg will occupy the next row. Keep a later
			// arrival there from looking simultaneous with the response.
			_, row := a.calibrateXY(0, p.Y+float64(yOffset))
			if _, busy := first[stop{sender, int(row) + 1}]; busy {
				reserveTurns = true
			}
		}
	}
	// A short reply can fit entirely in its predecessor's rounded row.
	// Keep the same separation through every immediate return in a chain.
	if len(turns) > 1 || reserveTurns {
		for _, y := range turns {
			rows[math.Nextafter(y, math.Inf(1))] = int(a.fh / a.scale)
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

func (a *ASCIIartist) flightCaptionWidth(f flight) float64 {
	c := &a.diagram.Connections[f.index]
	if c.Language == "markdown" {
		return float64(c.LabelWidth)
	}
	columns, _ := (asciicanvas.Caption{Text: c.PlainCaption(), DisplayWidth: true}).Size()
	return float64(columns) * a.fw
}

// A diagonal can clear an event even when its terminal step runs
// through the box. Keep the bend on the same side of each event as
// the original diagonal at that instant, using the expanded grid.
func (a *ASCIIartist) avoidFlightEvents(bends map[int]flightBend) {
	var events []*d2target.Shape
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		if s.SequenceRole == "event" && s.Opacity > 0 {
			events = append(events, s)
		}
	}
	if len(events) == 0 {
		return
	}
	pad := 2 * a.fw / a.scale
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if !c.IsSlantedMessage() || c.SequenceLost || c.Opacity <= 0 {
			continue
		}
		p, q := c.Route[0], c.Route[1]
		if p.Y > q.Y {
			p, q = q, p
		}
		left, right := min(p.X, q.X), max(p.X, q.X)
		lo, hi := left+pad, right-pad
		b := bends[i]
		// Move adjacent vertical legs together past a receiver event.
		offset := float64(max(0, b.track-1)) * pad
		for _, s := range events {
			x, y := float64(s.Pos.X)+float64(s.Width)/2, float64(s.Pos.Y)+float64(s.Height)/2
			if y <= p.Y || y >= q.Y || x < left-1 || x > right+1 {
				continue
			}
			if p.X+(q.X-p.X)*(y-p.Y)/(q.Y-p.Y) < x {
				x0 := float64(s.Pos.X) - pad
				if p.X < q.X {
					x0 -= offset
				}
				hi = min(hi, x0)
			} else {
				x1 := float64(s.Pos.X+s.Width) + pad
				if p.X > q.X {
					x1 += offset
				}
				lo = max(lo, x1)
			}
		}
		mid := (left + right) / 2
		if b.elbow != 0 {
			mid = q.X - b.elbow
		}
		if lo <= hi && (mid < lo || mid > hi) {
			b.elbow = q.X - min(hi, max(lo, mid))
			bends[i] = b
		}
	}
}

// Dispatches are sorted, but a completed delivery can follow a live one.
func (a *ASCIIartist) crossedFlights(forward, backward []flight, rows, cols gridGaps, bends map[int]flightBend) {
	cell := a.fw / a.scale
	row := a.fh / a.scale
	for _, f := range forward {
		for len(backward) > 0 && backward[0].to.Y <= f.from.Y {
			backward = backward[1:]
		}
		for _, b := range backward {
			if b.from.Y >= f.to.Y {
				break
			}
			if b.to.Y <= f.from.Y {
				continue
			}
			for _, p := range []flight{f, b} {
				if _, ok := bends[p.index]; !ok {
					bends[p.index] = flightBend{elbow: math.Copysign(3*cell, p.to.X-p.from.X)}
				}
			}
			width := math.Abs(bends[f.index].elbow) + math.Abs(bends[b.index].elbow) + 3*cell
			// When the second send arrives first, its caption sits
			// between the two bends while the first wire is still live.
			if (f.from.Y < b.from.Y) != (f.to.Y < b.to.Y) {
				inner := f
				if b.from.Y > f.from.Y {
					inner = b
				}
				width += a.flightCaptionWidth(inner)
			}
			a.reserveRun(cols, f.from.X, f.to.X, width-(f.to.X-f.from.X))
			for _, pair := range [][2]float64{{f.from.Y, b.from.Y}, {f.to.Y, b.to.Y}} {
				if pair[0] != pair[1] && math.Abs(pair[0]-pair[1]) < row {
					y := max(pair[0], pair[1])
					rows[y] = max(rows[y], int(math.Ceil(row)))
				}
			}
		}
	}
}

// A column can become free while an earlier send is still using its own.
// Reuse the first free column, keeping distinct bends even when a dispatch
// and a receipt touch the same row.
func (a *ASCIIartist) overtakingTracks(run []flight, rows gridGaps, bends map[int]flightBend) int {
	var occupied []float64
	times := make([]float64, 0, 2*len(run))
	for _, f := range run {
		col := 0
		for col < len(occupied) && occupied[col] >= f.from.Y {
			col++
		}
		if col == len(occupied) {
			occupied = append(occupied, 0)
		}
		occupied[col] = f.to.Y
		// On reuse, a delivery turning farther from the receiver
		// can occupy part of this send's horizontal leg. Give that
		// send the next text row, just like an immediate reply.
		bends[f.index] = flightBend{track: col + 1, separate: slices.Contains(occupied[col+1:], f.from.Y)}
		times = append(times, f.from.Y, f.to.Y)
	}
	// Rounding a later dispatch onto a receipt can join their horizontal
	// legs, even though they touch different lifelines.
	sort.Float64s(times)
	row := a.fh / a.scale
	for i, y := range times[1:] {
		if y > times[i] && y-times[i] < row {
			rows[y] = max(rows[y], int(math.Ceil(row)))
		}
	}
	return len(occupied)
}

// The first part turns closest to the receiver. Each subsequent part
// passes beside it. Peak concurrency bounds the width.
func (a *ASCIIartist) pipeline(run []flight, unordered bool, rows, cols gridGaps, bends map[int]flightBend) {
	depth, lanes := 0, 0
	if unordered {
		lanes = a.overtakingTracks(run, rows, bends)
	} else {
		for i, first := 0, 0; i < len(run); i++ {
			for run[first].to.Y <= run[i].from.Y {
				first++
			}
			depth = max(depth, i-first+1)
		}
		// Keep room for the preceding batch's remaining deliveries.
		lanes = min(len(run), 2*depth-1)
		if lanes == len(run) {
			depth = lanes
		}
	}
	receiver := 0
	var width float64
	for _, f := range run {
		width = max(width, a.flightCaptionWidth(f))
		// A later wire passes beside the preceding delivery. Make room
		// for the whole endpoint label, including spaces and punctuation.
		c := &a.diagram.Connections[f.index]
		end := c.DstLabel
		if c.Route[0] == f.to {
			end = c.SrcLabel
		}
		if end != nil {
			columns, _ := (asciicanvas.Caption{Text: end.Label, DisplayWidth: true}).Size()
			// With a left-to-right route the label uses the two cells
			// already reserved on the receiving side of the bend.
			if c.Route[0].X < c.Route[1].X && c.SequenceEndpointSide == "" {
				columns -= 2
			}
			receiver = max(receiver, columns)
		}
	}
	p := run[0]
	cell := math.Copysign(a.fw/a.scale, p.to.X-p.from.X)
	inset := float64(receiver+1+2*lanes) * cell
	gap := width + math.Abs(inset) + 3*math.Abs(cell) - math.Abs(p.to.X-p.from.X)
	a.reserveRun(cols, p.from.X, p.to.X, gap)
	for i, f := range run {
		b := bends[f.index]
		col := b.track - 1
		if !unordered {
			col = lanes - depth + i%depth
		}
		b.elbow = float64(receiver+3+2*col) * cell
		b.caption = inset / 2
		bends[f.index] = b
		if unordered || i == 0 || i%depth != 0 {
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
