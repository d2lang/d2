package borderplan

import (
	"cmp"
	"math/big"
	"slices"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// SharedShaftGroups finds overlapping connections within each run of compatible
// paint at a z-index. Map keys are the first paint position of each group.
// Callers must validate the target and may veto individual effects or palettes.
func SharedShaftGroups(connections []d2target.Connection, shapes map[string]d2target.Shape, eligible func(int) bool) map[int][]int {
	if len(connections) < 2 {
		return nil
	}
	groups := make(map[int][]int)
	runs := make(map[int][]int)
	paints := make(map[string]bool)
	flush := func(z int) {
		if run := runs[z]; len(run) > 1 {
			groupShaftRun(connections, shapes, run, groups)
		}
		runs[z] = runs[z][:0]
	}
	for i := range connections {
		c := &connections[i]
		if !canShareShaft(c) || (eligible != nil && !eligible(i)) {
			flush(c.ZIndex)
			continue
		}
		opaque, seen := paints[c.Stroke]
		if !seen {
			opaque = color.IsThemeColor(c.Stroke) || color.IsOpaqueLiteral(c.Stroke)
			paints[c.Stroke] = opaque
		}
		if !opaque {
			flush(c.ZIndex)
			continue
		}
		if run := runs[c.ZIndex]; len(run) > 0 {
			prev := &connections[run[len(run)-1]]
			if c.Stroke != prev.Stroke || c.RenderedStrokeWidth() != prev.RenderedStrokeWidth() || !slices.Equal(c.Classes, prev.Classes) {
				flush(c.ZIndex)
			}
		}
		runs[c.ZIndex] = append(runs[c.ZIndex], i)
		// Keep subsequent shafts in front of markers with a background fill.
		if !solidMarker(c.SrcArrow) || !solidMarker(c.DstArrow) {
			flush(c.ZIndex)
		}
	}
	for z := range runs {
		flush(z)
	}
	return groups
}

// Find connected components by sweeping each line. Even a bus followed by
// thousands of connections never needs a comparison for every pair of edges.
func groupShaftRun(connections []d2target.Connection, shapes map[string]d2target.Shape, run []int, groups map[int][]int) {
	lines := make(shaftLines)
	curves := make(shaftCurves)
	parent := make([]int, len(run))
	root := func(i int) int {
		for i != parent[i] {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	shared := false
	join := func(a, b int) {
		if a == b {
			return
		}
		shared = true
		i, j := root(a), root(b)
		parent[max(i, j)] = min(i, j)
	}
	for i, index := range run {
		parent[i] = i
		c := &connections[index]
		var start geo.Point
		for cmd := range c.PathCommands(c.ArrowheadAdjustments(shapes)) {
			if cmd.Kind != 'M' && !lines.add(start, cmd, i) {
				if owner, shared := curves.claim(start, cmd, i); shared {
					join(owner, i)
				}
			}
			start = cmd.End
		}
	}
	lines.overlaps(func(_ shaftLine, a, b shaftSpan) { join(a.index, b.index) })
	if !shared {
		return
	}
	// A renderer can share its mask only when the component is contiguous
	// in paint order. Leave interleaved components on their original paths.
	counts := make([]int, len(run))
	for i := range run {
		counts[root(i)]++
	}
	for i := 0; i < len(run); {
		first := root(i)
		end := i + 1
		for end < len(run) && root(end) == first {
			end++
		}
		if end-i > 1 && end-i == counts[first] {
			groups[run[i]] = slices.Clone(run[i:end])
		}
		i = end
	}
}

func canShareShaft(c *d2target.Connection) bool {
	return c.Opacity == 1 && c.RenderedStrokeWidth() > 0 && c.StrokeDash == 0 && !c.Animated &&
		c.Label == "" && c.SrcLabel == nil && c.DstLabel == nil && c.Tooltip == "" &&
		!c.HasStaticIcon() && c.IconAnimation == nil && c.Annotation == nil && c.LeavingAnnotation == nil &&
		c.MotionClip == nil && c.MotionLabel == nil && c.MotionTip == "" && c.MotionDashOffset == 0
}

// Moving a later shaft behind a background-filled marker changes its interior.
func solidMarker(arrow d2target.Arrowhead) bool {
	switch arrow {
	case d2target.NoArrowhead, d2target.ArrowArrowhead, d2target.TriangleArrowhead, d2target.LineArrowhead,
		d2target.FilledCircleArrowhead, d2target.FilledDiamondArrowhead, d2target.FilledBoxArrowhead:
		return true
	default:
		return false
	}
}

// A cubic's four points describe its complete geometry in either direction.
// Keep the first paint, including any original retraces within that same path.
type shaftCurves map[[4]geo.Point]int

func (curves shaftCurves) claim(start geo.Point, cmd d2target.ConnectionPathCommand, index int) (owner int, shared bool) {
	if cmd.Kind == 'L' || (start == cmd.End && start == cmd.Control1 && start == cmd.Control2) {
		return 0, false
	}
	key := cubicKey(start, cmd.Control1, cmd.Control2, cmd.End)
	if owner, ok := curves[key]; ok {
		return owner, owner != index
	}
	curves[key] = index
	return index, false
}

func cubicKey(a, b, c, d geo.Point) [4]geo.Point {
	if a.Compare(&d) > 0 || (a == d && b.Compare(&c) > 0) {
		return [4]geo.Point{d, c, b, a}
	}
	return [4]geo.Point{a, b, c, d}
}

type shaftLine struct {
	axis byte    // h, v, or d. Diagonals are projected onto x.
	at   float64 // Coordinate for h and v; rounded slope for d.
}

func exactDiagonal(a, b geo.Point) (slope, intercept big.Rat) {
	var ax, ay, dx big.Rat
	ax.SetFloat64(a.X)
	ay.SetFloat64(a.Y)
	dx.SetFloat64(b.X)
	dx.Sub(&dx, &ax)
	slope.SetFloat64(b.Y)
	slope.Sub(&slope, &ay)
	slope.Quo(&slope, &dx)
	intercept.Mul(&ax, &slope)
	intercept.Sub(&ay, &intercept)
	return slope, intercept
}

func diagonalKey(a, b geo.Point) string {
	m, b0 := exactDiagonal(a, b)
	return m.RatString() + "," + b0.RatString()
}

func lineThrough(a, b geo.Point) shaftLine {
	if a.X == b.X {
		return shaftLine{axis: 'v', at: a.X}
	}
	if a.Y == b.Y {
		return shaftLine{axis: 'h', at: a.Y}
	}
	// Bin diagonals by correctly rounded slope; most bins are singletons.
	// Sterbenz's lemma guarantees exact subtraction for nearby magnitudes.
	// For other coordinate pairs compute the bin without double rounding.
	exactDifference := func(x, y float64) bool {
		if x < 0 {
			x, y = -x, -y
		}
		return x == 0 || y == 0 || x/2 <= y && y/2 <= x
	}
	dx, dy := b.X-a.X, b.Y-a.Y
	if exactDifference(a.X, b.X) && exactDifference(a.Y, b.Y) {
		return shaftLine{axis: 'd', at: dy / dx}
	}
	m, _ := exactDiagonal(a, b)
	f, _ := m.Float64()
	return shaftLine{axis: 'd', at: f}
}

func (l shaftLine) coord(p geo.Point) float64 {
	if l.axis == 'v' {
		return p.Y
	}
	return p.X
}

type shaftSpan struct {
	lo, hi geo.Point
	index  int
}

type shaftLines map[shaftLine][]shaftSpan

// add indexes a straight part of the painted route. Cubics with collinear
// controls inside their chord cover the same segment as a line.
func (lines shaftLines) add(start geo.Point, cmd d2target.ConnectionPathCommand, index int) bool {
	end := cmd.End
	if start == end {
		return false
	}
	line := lineThrough(start, end)
	lo, hi := start, end
	if line.coord(lo) > line.coord(hi) {
		lo, hi = hi, lo
	}
	if cmd.Kind != 'L' {
		for _, p := range [...]geo.Point{cmd.Control1, cmd.Control2} {
			if p == start || p == end {
				continue
			}
			if lineThrough(start, p) != line || line.coord(p) < line.coord(lo) || line.coord(p) > line.coord(hi) ||
				(line.axis == 'd' && diagonalKey(start, p) != diagonalKey(start, end)) {
				return false
			}
		}
	}
	lines[line] = append(lines[line], shaftSpan{lo: lo, hi: hi, index: index})
	return true
}

// Each set of overlapping intervals has one owner. Touching at a single
// point does not qualify. Stable ties keep the first coincident segment.
func (lines shaftLines) overlaps(visit func(shaftLine, shaftSpan, shaftSpan)) {
	lines.eachRepeatedLine(func(line shaftLine, spans []shaftSpan) { sweepShaftLine(line, spans, visit) })
}

func (lines shaftLines) eachRepeatedLine(visit func(shaftLine, []shaftSpan)) {
	for line, spans := range lines {
		if len(spans) < 2 {
			continue
		}
		if line.axis != 'd' {
			visit(line, spans)
			continue
		}
		// A shared rounded slope alone cannot prove collinearity.
		exact := make(map[string][]shaftSpan)
		for _, s := range spans {
			k := diagonalKey(s.lo, s.hi)
			exact[k] = append(exact[k], s)
		}
		for _, same := range exact {
			if len(same) > 1 {
				visit(line, same)
			}
		}
	}
}

func sweepShaftLine(line shaftLine, spans []shaftSpan, visit func(shaftLine, shaftSpan, shaftSpan)) {
	xsort.StableFunc(spans, func(a, b shaftSpan) int {
		if n := cmp.Compare(line.coord(a.lo), line.coord(b.lo)); n != 0 {
			return n
		}
		return cmp.Compare(line.coord(b.hi), line.coord(a.hi))
	})
	owner := spans[0]
	end := line.coord(owner.hi)
	for _, next := range spans[1:] {
		if line.coord(next.lo) < end {
			visit(line, owner, next)
			end = max(end, line.coord(next.hi))
		} else {
			owner, end = next, line.coord(next.hi)
		}
	}
}

// SharedShaftPath paints shared straight spans and identical cubic bends once.
// Bends remain in their original subpaths wherever they meet. Marker placement
// and interaction geometry continue to use each original connection. The
// result contains absolute M, L and C commands only.
func SharedShaftPath(connections []d2target.Connection, shapes map[string]d2target.Shape, indices []int) []d2target.ConnectionPathCommand {
	type step struct {
		start geo.Point
		cmd   d2target.ConnectionPathCommand
		skip  bool
	}
	var steps []step
	lines := make(shaftLines)
	curves := make(shaftCurves)
	for _, i := range indices {
		c := &connections[i]
		var start geo.Point
		for cmd := range c.PathCommands(c.ArrowheadAdjustments(shapes)) {
			s := step{start: start, cmd: cmd}
			if cmd.Kind != 'M' {
				if lines.add(start, cmd, len(steps)) {
					s.cmd = d2target.ConnectionPathCommand{Kind: 'L', End: cmd.End}
				} else if start == cmd.End && (cmd.Kind == 'L' || start == cmd.Control1 && start == cmd.Control2) {
					s.skip = true
				} else {
					s.cmd.Kind = 'C'
					_, s.skip = curves.claim(start, cmd, i)
				}
			}
			steps = append(steps, s)
			start = cmd.End
		}
	}

	// Extend the owner's shaft over the entire interval. Splitting it into
	// abutting subpaths would introduce two round caps inside a straight line.
	lines.overlaps(func(line shaftLine, owner, next shaftSpan) {
		steps[next.index].skip = true
		wire := &steps[owner.index]
		end := &wire.cmd.End
		if line.coord(wire.start) > line.coord(*end) {
			end = &wire.start
		}
		if line.coord(next.hi) > line.coord(*end) {
			*end = next.hi
		}
	})
	var out []d2target.ConnectionPathCommand
	var pen geo.Point
	move := true
	for _, s := range steps {
		if s.cmd.Kind == 'M' {
			move = true
			continue
		}
		if s.skip {
			continue
		}
		if move || pen != s.start {
			out = append(out, d2target.ConnectionPathCommand{Kind: 'M', End: s.start})
		}
		out = append(out, s.cmd)
		move, pen = false, s.cmd.End
	}
	return out
}
