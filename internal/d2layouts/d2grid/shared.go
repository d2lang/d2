package d2grid

import (
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/gridmap"
	"github.com/d2lang/d2/lib/label"
)

// SharedTracks holds slot minima independently of the measured shapes.
// A compact badge still occupies its natural size inside a taller shared row.
type SharedTracks map[*d2graph.Object]sharedTrack

type sharedTrack struct {
	width, height float64
	// Extra space immediately before this cell, shared only along one axis.
	dx, dy float64
}

// ShareTracks runs after measurement, while the parent can still see the links
// between panels. Once extracted, each panel will lay out its own cells using
// the common row heights (or column widths for vertically stacked panels).
func ShareTracks(g *d2graph.Graph) SharedTracks {
	if len(g.Edges) < 2 || len(g.Root.ChildrenArray) < 2 {
		return nil
	}
	panels := singleLine(g.Root, true)
	rows := panels != nil
	if !rows {
		panels = singleLine(g.Root, false)
	}
	type position struct{ panel, track int } // tracks are one-based
	type panel struct {
		cells                []*d2graph.Object
		gap, padding, header int
		policy               d2graph.GridTracks
		gaps                 []float64
		// Evidence of correspondence with the next panel.
		first            int
		matched, crossed bool
	}
	var lines []panel
	var positions map[*d2graph.Object]position
	for i, p := range panels {
		cells := singleLine(p, !rows)
		if cells == nil || p.Icon != nil || p.LabelPosition != nil || p.NearKey != nil || !plainCell(p) {
			continue
		}
		gap, fixed := p.HorizontalGap, p.WidthAttr
		if rows {
			gap, fixed = p.VerticalGap, p.HeightAttr
		}
		if fixed != nil {
			continue
		}
		if lines == nil {
			lines = make([]panel, len(panels))
			positions = make(map[*d2graph.Object]position)
		}
		line := &lines[i]
		line.cells = cells
		if gap == nil {
			gap = p.GridGap
		}
		line.gap, line.padding = DEFAULT_GAP, CONTAINER_PADDING
		if gap != nil {
			line.gap, _ = strconv.Atoi(gap.Value)
		}
		if gap != nil || p.Layout != nil && p.Layout.Value == d2target.LayoutGrid {
			line.padding = line.gap
		}
		if s := p.GridSizing; s != nil {
			if s.Padding != nil {
				line.padding = *s.Padding
			}
			line.policy = s.Widths
			if rows {
				line.policy = s.Heights
			}
		}
		var width float64
		for j, cell := range cells {
			if cell.Box == nil || len(cell.ChildrenArray) != 0 || cell.Icon != nil || !plainCell(cell) {
				line.cells = nil
				break
			}
			width += cell.Width
			positions[cell] = position{i, j + 1}
		}
		if rows {
			line.header = p.LabelDimensions.Height
		} else {
			// An overhanging title adds left padding, shifting every column.
			width += float64(len(cells)-1)*float64(line.gap) + 2*float64(line.padding)
			if float64(p.LabelDimensions.Width+2*label.PADDING) > width {
				line.cells = nil
			}
		}
	}

	if len(positions) == 0 {
		return nil
	}

	// Two distinct corresponding tracks establish a pattern. A single
	// connection (even repeated) or a cross-row link does not.
	for _, e := range g.Edges {
		a, okA := positions[e.Src]
		b, okB := positions[e.Dst]
		if !okA || !okB {
			continue
		}
		if a.panel > b.panel {
			a, b = b, a
		}
		p := &lines[a.panel]
		switch {
		case a.panel == b.panel:
			// A single link to the next cell needs the same local clearance
			// in every matching panel. Detours may change the frame itself.
			if p.cells == nil || a.track+1 != b.track && b.track+1 != a.track ||
				e.HasIcon() || e.SrcArrowhead != nil || e.DstArrowhead != nil ||
				e.SrcEdge != nil || e.DstEdge != nil || p.gap == 0 && e.Label.Value == "" {
				p.cells = nil
				continue
			}
			if p.gaps == nil {
				p.gaps = make([]float64, len(p.cells))
			}
			before := max(a.track, b.track) - 1
			if p.gaps[before] > 0 {
				// Parallel and return links can bend outside the panel.
				p.cells = nil
				continue
			}
			extent := 0
			if e.Label.Value != "" {
				extent = e.LabelDimensions.Width
				if rows {
					extent = e.LabelDimensions.Height
				}
			}
			p.gaps[before] = minimumLinkGap(e, extent, rows)
		case a.panel+1 != b.panel:
			continue
		case a.track != b.track:
			p.crossed = true
		case p.first == 0:
			p.first = a.track
		case p.first != a.track:
			p.matched = true
		}
	}

	// Size an entire connected run together, so a tall cell in the last
	// panel also moves the first panel's subsequent rows.
	var shared SharedTracks
	for i, j := 0, 1; j <= len(lines); j++ {
		if j < len(lines) {
			a, b := &lines[j-1], &lines[j]
			if a.matched && !a.crossed && a.cells != nil && len(a.cells) == len(b.cells) &&
				a.gap == b.gap && a.padding == b.padding && a.header == b.header && slices.Equal(a.policy, b.policy) {
				continue
			}
		}
		if j > i+1 {
			for k := range lines[i].cells {
				var minimum sharedTrack
				for _, line := range lines[i:j] {
					cell := line.cells[k]
					var extra float64
					if line.gaps != nil {
						extra = line.gaps[k] - float64(line.gap)
					}
					if rows {
						minimum.height = max(minimum.height, cell.Height)
						minimum.dy = max(minimum.dy, extra)
					} else {
						minimum.width = max(minimum.width, cell.Width)
						minimum.dx = max(minimum.dx, extra)
					}
				}
				for _, line := range lines[i:j] {
					cell := line.cells[k]
					if minimum.height > cell.Height || minimum.width > cell.Width || minimum.dx > 0 || minimum.dy > 0 {
						if shared == nil {
							shared = make(SharedTracks)
						}
						shared[cell] = minimum
					}
				}
			}
		}
		i = j
	}
	return shared
}

// A full row or column has a single unambiguous ordering. For grid-map this
// order can differ from the order of the declarations.
func singleLine(o *d2graph.Object, horizontal bool) []*d2graph.Object {
	across, along := o.GridRows, o.GridColumns
	if !horizontal {
		across, along = along, across
	}
	n := len(o.ChildrenArray)
	if n < 2 || along != nil && along.Value != strconv.Itoa(n) {
		return nil
	}
	if across == nil {
		// A list or count can imply one full line in a matrix, but
		// legacy single-axis declarations use dynamic tracks.
		if o.Layout == nil || o.Layout.Value != d2target.LayoutGrid {
			return nil
		}
		// The default square matrix is a single line only for a pair.
		if along == nil && (n != 2 || horizontal != (o.GridRowsFirst == nil || *o.GridRowsFirst)) {
			return nil
		}
	} else if across.Value != "1" {
		return nil
	}
	if o.GridMap == nil {
		return o.ChildrenArray
	}
	cells := make([]*d2graph.Object, n)
	for _, child := range o.ChildrenArray {
		a := o.GridMap[gridmap.Fold(child.IDVal)]
		i := a.Row + a.Column
		if a.Rows != 1 || a.Columns != 1 || i < 0 || i >= n || cells[i] != nil {
			return nil
		}
		cells[i] = child
	}
	return cells
}
