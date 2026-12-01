package borderplan

import (
	"cmp"
	"iter"
	"slices"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// ShapeBorderPlan maps an original body path index to its remaining stroke.
// A missing index keeps the original stroke. A non-nil, empty Path hides it.
type ShapeBorderPlan map[int]ShapeBorder

// ShapeBorder describes the remaining path at one fill/stroke paint position.
type ShapeBorder struct {
	Path []svg.PathCommand
	// RectCuts lets SVG keep a rectangle's native corner rasterization.
	// Each cut follows the shape's original centerline.
	RectCuts []BorderCut
	// Region replaces the borders of adjoining cells at the last cell's paint position.
	Region *RectBorderRegion
}

// RectBorderRegion describes the combined frame of adjoining cells. An empty
// Outline uses the bounding rectangle. Other outlines consist of closed paths,
// including any holes. Each divider is a separate straight stroke.
type RectBorderRegion struct {
	X, Y, Width, Height int
	Outline             []svg.PathCommand
	Dividers            []BorderCut
}

// BorderCut is a covered stretch of the original rectangle outline.
type BorderCut struct {
	From, To geo.Point
	Curved   bool // A whole clockwise corner of a rounded rectangle.
}

// SharedShapeBorders returns the residual stroke for each affected shape.
// A present, empty path means a later painter owns the whole outline. Fills
// and other decorations stay with their original shape. Covering connections
// must have been checked for renderer-specific masks and paint effects.
// The caller must validate the render target first.
func SharedShapeBorders(shapes []d2target.Shape, eligible func(int) bool, covering []*d2target.Connection) map[string]ShapeBorderPlan {
	if len(shapes) == 0 || (len(shapes) == 1 && len(covering) == 0 && !multipartBorder(shapes[0].Type)) {
		return nil
	}
	order := make([]int, len(shapes))
	byID := make(map[string]int, len(shapes))
	var duplicate map[string]bool
	for i := range shapes {
		order[i] = i
		id := shapes[i].ID
		if _, seen := byID[id]; seen {
			if duplicate == nil {
				duplicate = make(map[string]bool)
			}
			duplicate[id] = true
		}
		byID[id] = i
	}
	xsort.StableFunc(order, func(i, j int) int {
		if n := cmp.Compare(shapes[i].ZIndex, shapes[j].ZIndex); n != 0 {
			return n
		}
		return cmp.Compare(shapes[i].Level, shapes[j].Level)
	})
	var byZ map[int][]*d2target.Connection
	if len(covering) != 0 {
		byZ = make(map[int][]*d2target.Connection)
		for _, c := range covering {
			byZ[c.ZIndex] = append(byZ[c.ZIndex], c)
		}
	}
	out := make(map[string]ShapeBorderPlan)
	opaque := make(map[string]bool)
	for start := 0; start < len(order); {
		s := &shapes[order[start]]
		end := start + 1
		// Renderers look up plans by ID. Target diagrams supplied directly
		// can repeat IDs, so no individual occurrence can own a shared stroke.
		if !duplicate[s.ID] && canShareBorder(s, opaque) && (eligible == nil || eligible(order[start])) {
			for end < len(order) {
				i := order[end]
				next := &shapes[i]
				if duplicate[next.ID] || !canShareBorder(next, opaque) || (eligible != nil && !eligible(i)) || s.ZIndex != next.ZIndex ||
					borderInk(s) != borderInk(next) || s.RenderedStrokeWidth() != next.RenderedStrokeWidth() || !slices.Equal(s.Classes, next.Classes) {
					break
				}
				end++
			}
			// At a given z-index all connections follow the shapes. A later,
			// incompatible shape breaks the paint run before the connections.
			var wires []*d2target.Connection
			if end == len(order) || shapes[order[end]].ZIndex != s.ZIndex {
				wires = byZ[s.ZIndex]
			}
			wireCommands := borderWireCommands(s, wires, shapes, byID)
			if planRectRegions(out, shapes, order[start:end], wireCommands) {
				start = end
				continue
			}
			if end-start > 1 || len(wires) != 0 || multipartBorder(s.Type) {
				planBorderRun(out, shapes, order[start:end], wireCommands)
				planContiguousRectRegions(out, shapes, order[start:end])
			}
		}
		start = end
	}
	return out
}

func borderInk(s *d2target.Shape) string {
	if s.Type == d2target.ShapeClass || s.Type == d2target.ShapeSQLTable {
		return s.Fill
	}
	return s.Stroke
}

func canShareBorder(s *d2target.Shape, opaque map[string]bool) bool {
	if s.Opacity != 1 || s.RenderedStrokeWidth() <= 0 || s.Width <= 0 || s.Height <= 0 || s.StrokeDash != 0 ||
		s.Animated || s.Multiple || s.DoubleBorder || s.Shadow || s.ThreeDee || s.Blend || s.SketchFillTransition != nil ||
		s.MotionOffset != nil || s.MotionScale != 0 || s.MotionClip != nil || s.MotionLabelTopLeft != nil ||
		s.MotionLabelBox != nil || s.RowReveal != nil || s.OutlineProgress != nil || s.Annotation != nil || s.LeavingAnnotation != nil ||
		(s.Label != "" && label.FromString(s.LabelPosition).IsBorder()) {
		return false
	}
	switch s.Type {
	case d2target.ShapeText, d2target.ShapeCode, d2target.ShapeImage:
		return false
	}
	ink := borderInk(s)
	if full, seen := opaque[ink]; seen {
		return full
	}
	opaque[ink] = color.IsThemeColor(ink) || color.IsOpaqueLiteral(ink)
	return opaque[ink]
}

func multipartBorder(t string) bool {
	switch t {
	case d2target.ShapePage, d2target.ShapeCylinder, d2target.ShapeQueue, d2target.ShapeC4Person:
		return true
	}
	return false
}

type borderPiece struct {
	part int
	from geo.Point
	cmd  svg.PathCommand
	// Nil retains the original segment. A non-nil slice is its visible
	// straight coverage, in increasing axis order.
	visible []shaftSpan
}

func planBorderRun(out map[string]ShapeBorderPlan, shapes []d2target.Shape, run []int, wires iter.Seq2[geo.Point, d2target.ConnectionPathCommand]) {
	lines := make(shaftLines)
	pieces := make([]borderPiece, 0, 4*len(run))
	type component struct {
		shapeID               string
		pathIndex, start, end int
		closed, rect          bool
	}
	parts := make([]component, 0, len(run))
	type curveKey struct {
		points      [4]geo.Point
		roundedRect bool
	}
	curves := make(map[curveKey]int)
	var repeatedCurves map[int]int
	ovals := make(map[[4]int]string)
	changed := make(map[int]bool)
	for _, i := range run {
		s := &shapes[i]
		if s.Type == d2target.ShapeOval || s.Type == d2target.ShapeCircle {
			key := [4]int{s.Pos.X, s.Pos.Y, s.Width, s.Height}
			if previous, ok := ovals[key]; ok {
				out[previous] = ShapeBorderPlan{0: {Path: []svg.PathCommand{}}}
			}
			ovals[key] = s.ID
			continue
		}
		paths, rect := borderPaths(s)
		for pathIndex, path := range paths {
			if len(path) < 2 || path[0].Kind != svg.PathCommandMove {
				continue
			}
			part := len(parts)
			begin := len(pieces)
			start := path[0].End
			from := start
			for _, cmd := range path[1:] {
				if cmd.Kind == svg.PathCommandClose {
					cmd = svg.PathCommand{Kind: svg.PathCommandLine, End: start}
				}
				if from == cmd.End && (cmd.Kind == svg.PathCommandLine || cmd.Control1 == from && cmd.Control2 == from) {
					continue
				}
				idx := len(pieces)
				pieces = append(pieces, borderPiece{part: part, from: from, cmd: cmd})
				target := d2target.ConnectionPathCommand{Kind: 'L', End: cmd.End}
				if cmd.Kind == svg.PathCommandCubic {
					target = d2target.ConnectionPathCommand{Kind: 'C', End: cmd.End, Control1: cmd.Control1, Control2: cmd.Control2}
				}
				if !lines.add(from, target, idx) && cmd.Kind == svg.PathCommandCubic {
					key := curveKey{cubicKey(from, cmd.Control1, cmd.Control2, cmd.End), rect}
					if old, ok := curves[key]; ok {
						if pieces[old].part == part {
							// Multiple traces within a single paint still belong together.
							if repeatedCurves == nil {
								repeatedCurves = make(map[int]int)
							}
							repeatedCurves[idx] = old
						} else {
							for {
								pieces[old].visible = []shaftSpan{}
								changed[pieces[old].part] = true
								previous, repeated := repeatedCurves[old]
								if !repeated {
									break
								}
								old = previous
							}
						}
					}
					curves[key] = idx
				}
				from = cmd.End
			}
			parts = append(parts, component{s.ID, pathIndex, begin, len(pieces), path[len(path)-1].Kind == svg.PathCommandClose, rect})
		}
	}
	for from, cmd := range wires {
		if lines.add(from, cmd, len(pieces)) {
			pieces = append(pieces, borderPiece{part: -1})
		}
	}
	lines.eachRepeatedLine(func(line shaftLine, spans []shaftSpan) {
		assignBorderLine(line, spans, pieces, changed)
	})
	for i, p := range parts {
		if !changed[i] {
			continue
		}
		if out[p.shapeID] == nil {
			out[p.shapeID] = make(ShapeBorderPlan)
		}
		segments := pieces[p.start:p.end]
		border := ShapeBorder{Path: residualBorder(segments, p.closed)}
		if p.rect && len(border.Path) != 0 {
			border.RectCuts = rectBorderCuts(segments)
		}
		out[p.shapeID][p.pathIndex] = border
	}
}

// Subdivide the line at original endpoints, then assign its intervals in
// reverse paint order. The next array skips previously assigned intervals,
// so even a stack of identical boxes only visits each interval once.
func assignBorderLine(line shaftLine, spans []shaftSpan, pieces []borderPiece, changed map[int]bool) {
	// Independent pieces of one outline already share its paint. Regular
	// diagrams often also provide a line's spans in non-overlapping order.
	single, disjoint := true, true
	end := line.coord(spans[0].hi)
	for _, span := range spans[1:] {
		single = single && pieces[span.index].part == pieces[spans[0].index].part
		disjoint = disjoint && line.coord(span.lo) >= end
		if !single && !disjoint {
			break
		}
		end = line.coord(span.hi)
	}
	if single || disjoint {
		return
	}

	points := make([]geo.Point, 0, 2*len(spans))
	for _, s := range spans {
		points = append(points, s.lo, s.hi)
	}
	xsort.Func(points, func(a, b geo.Point) int { return cmp.Compare(line.coord(a), line.coord(b)) })
	points = slices.Compact(points)
	pos := make(map[geo.Point]int, len(points))
	next := make([]int, len(points))
	for i, p := range points {
		pos[p], next[i] = i, i
	}
	free := func(i int) int {
		for next[i] != i {
			next[i] = next[next[i]]
			i = next[i]
		}
		return i
	}
	// Inspect all traces of one paint before claiming that paint's intervals.
	// This preserves self-retracing subpaths when another shape is on the line.
	for end := len(spans); end > 0; {
		start := end - 1
		part := pieces[spans[start].index].part
		for start > 0 && pieces[spans[start-1].index].part == part {
			start--
		}
		if part >= 0 {
			for _, span := range spans[start:end] {
				lo, hi := pos[span.lo], pos[span.hi]
				var kept []shaftSpan
				for at := free(lo); at < hi; at = free(at) {
					begin := at
					for at < hi && next[at] == at {
						at++
					}
					kept = append(kept, shaftSpan{lo: points[begin], hi: points[at]})
				}
				if len(kept) != 1 || kept[0].lo != span.lo || kept[0].hi != span.hi {
					pieces[span.index].visible = append([]shaftSpan{}, kept...)
					changed[part] = true
				}
			}
		}
		for _, span := range spans[start:end] {
			hi := pos[span.hi]
			for at := free(pos[span.lo]); at < hi; at = free(at) {
				next[at] = at + 1
			}
		}
		end = start
	}
}

func rectBorderCuts(pieces []borderPiece) []BorderCut {
	var cuts []BorderCut
	for _, p := range pieces {
		if p.visible == nil {
			continue
		}
		if p.cmd.Kind == svg.PathCommandCubic {
			cuts = append(cuts, BorderCut{From: p.from, To: p.cmd.End, Curved: true})
			continue
		}
		from, end := p.from, p.cmd.End
		if from.X > end.X || from.X == end.X && from.Y > end.Y {
			from, end = end, from
		}
		for _, keep := range p.visible {
			if from != keep.lo {
				cuts = append(cuts, BorderCut{From: from, To: keep.lo})
			}
			from = keep.hi
		}
		if from != end {
			cuts = append(cuts, BorderCut{From: from, To: end})
		}
	}
	return cuts
}

func residualBorder(pieces []borderPiece, closed bool) []svg.PathCommand {
	var kept []borderPiece
	for _, p := range pieces {
		if p.visible == nil {
			kept = append(kept, p)
			continue
		}
		backward := p.from.X > p.cmd.End.X || p.from.X == p.cmd.End.X && p.from.Y > p.cmd.End.Y
		for i := range p.visible {
			span := p.visible[i]
			if backward {
				span = p.visible[len(p.visible)-1-i]
				span.lo, span.hi = span.hi, span.lo
			}
			kept = append(kept, borderPiece{from: span.lo, cmd: svg.PathCommand{Kind: svg.PathCommandLine, End: span.hi}})
		}
	}
	// Start at a real break in the closed outline to keep the join at its
	// original move-to when that corner remains visible.
	start := 0
	for i := range kept {
		if closed && kept[(i+len(kept)-1)%len(kept)].cmd.End != kept[i].from {
			start = i
			break
		}
	}
	out := make([]svg.PathCommand, 0, len(kept)+1)
	var pen geo.Point
	for j := range kept {
		p := kept[(start+j)%len(kept)]
		if j == 0 || pen != p.from {
			out = append(out, svg.PathCommand{Kind: svg.PathCommandMove, End: p.from})
		}
		out = append(out, p.cmd)
		pen = p.cmd.End
	}
	return out
}

func borderPaths(s *d2target.Shape) ([][]svg.PathCommand, bool) {
	switch s.Type {
	case "", d2target.ShapeRectangle, d2target.ShapeSquare, d2target.ShapeSequenceDiagram, d2target.ShapeHierarchy, d2target.ShapeClass, d2target.ShapeSQLTable:
		r := float64(s.BorderRadius)
		if r > float64(min(s.Width, s.Height))/2 || r < 0 {
			return nil, true
		}
		x, y := float64(s.Pos.X), float64(s.Pos.Y)
		w, h := float64(s.Width), float64(s.Height)
		p := func(dx, dy float64) geo.Point { return geo.Point{X: x + dx, Y: y + dy} }
		move := func(dx, dy float64) svg.PathCommand {
			return svg.PathCommand{Kind: svg.PathCommandMove, End: p(dx, dy)}
		}
		line := func(dx, dy float64) svg.PathCommand {
			return svg.PathCommand{Kind: svg.PathCommandLine, End: p(dx, dy)}
		}
		if r == 0 {
			return [][]svg.PathCommand{{
				move(0, 0), line(w, 0), line(w, h), line(0, h), {Kind: svg.PathCommandClose},
			}}, true
		}
		// The native rect primitive uses this quarter-circle cubic. SVG
		// serializes these four corners as the rect's circular arcs.
		k := 0.5522847498307936 * r
		curve := func(a, b, c, d, e, f float64) svg.PathCommand {
			return svg.PathCommand{Kind: svg.PathCommandCubic, Control1: p(a, b), Control2: p(c, d), End: p(e, f)}
		}
		return [][]svg.PathCommand{{
			move(r, 0),
			line(w-r, 0), curve(w-r+k, 0, w, r-k, w, r),
			line(w, h-r), curve(w, h-r+k, w-r+k, h, w-r, h),
			line(r, h), curve(r-k, h, 0, h-r+k, 0, h-r),
			line(0, r), curve(0, r-k, r-k, 0, r, 0),
			{Kind: svg.PathCommandClose},
		}}, true
	}
	return shape.GetPathCommands(s.Geometry()), false
}
