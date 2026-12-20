package d2grid

import (
	"fmt"
	"math"

	"github.com/d2lang/d2/d2graph"
)

// Keep computed geometry representable by the renderers on 32-bit targets.
const maxGridExtent = 1_000_000_000

func validateTracks(name string, tracks d2graph.GridTracks, count int) error {
	// A serialized graph may bypass compilation. Check the final dimensions,
	// including any overflow in the direction of flow, before indexing a list.
	if len(tracks) > 1 && len(tracks) != count {
		return fmt.Errorf("grid %s has %d entries for %d tracks", name, len(tracks), count)
	}
	for _, share := range tracks {
		if count <= 0 || share < 0 || share > math.MaxInt32 || len(tracks) == 1 && share > 1 {
			return fmt.Errorf("invalid grid %s share %d", name, share)
		}
	}
	return nil
}

// Keep the mapped and count placement cases out of each caller.
// Inlining this lookup duplicates the row and column divisions.
//
//go:noinline
func (gd *gridDiagram) area(i int) d2graph.GridArea {
	if gd.mapped != nil {
		return gd.mapped.areas[i]
	}
	if gd.rowDirected {
		return d2graph.GridArea{Row: i / gd.columns, Column: i % gd.columns, Rows: 1, Columns: 1}
	}
	return d2graph.GridArea{Row: i % gd.rows, Column: i / gd.rows, Rows: 1, Columns: 1}
}

func (gd *gridDiagram) span(i int, horizontal bool) (int, int, float64) {
	area, o := gd.area(i), gd.objects[i]
	if horizontal {
		return area.Column, area.Columns, o.Width
	}
	return area.Row, area.Rows, o.Height
}

// measureTracks first satisfies constraints entirely inside fitted tracks.
// A span touching proportional tracks then sets a lower bound on the common
// unit of those tracks, after removing its internal gaps and fitted widths.
// The total span length is bounded by the grid capacity (areas are disjoint).
func (gd *gridDiagram) measureTracks(n, gap int, horizontal bool, policy d2graph.GridTracks) ([]mapTrack, float64) {
	type span struct {
		start int
		size  float64
	}
	// Prefix sums stay exact even for 10,000 large shares on wasm.
	var weights []float64
	if len(policy) > 1 || len(policy) == 1 && policy[0] != 0 {
		weights = make([]float64, n+1)
		for i := range n {
			weights[i+1] = weights[i] + float64(policy[min(i, len(policy)-1)])
		}
	}
	var spans [][]span
	sizes := make([]float64, n)
	across := gd.rows
	if !horizontal {
		across = gd.columns
	}
	var occupied []int
	if gd.mapped != nil {
		occupied = make([]int, n)
	}
	for i := range gd.objects {
		start, length, size := gd.span(i, horizontal)
		if occupied != nil {
			area := gd.mapped.areas[i]
			covered := area.Rows
			if !horizontal {
				covered = area.Columns
			}
			// A single-track cell supplies its own natural minimum.
			if length == 1 {
				occupied[start] = across
			} else {
				for j := start; j < start+length; j++ {
					occupied[j] += covered
				}
			}
			size = math.Ceil(size)
		}
		if weights != nil && weights[start+length] > weights[start] {
			continue
		}
		if length == 1 {
			sizes[start] = max(sizes[start], size)
		} else {
			if spans == nil {
				spans = make([][]span, n+1)
			}
			spans[length] = append(spans[length], span{start, size})
		}
	}

	// Process short spans first, applying equal lengths together so
	// declaration order cannot change overlapping projections.
	var growth []float64
	if spans != nil {
		growth = make([]float64, n)
	}
	for length, cells := range spans {
		for _, c := range cells {
			extra := c.size - float64(length-1)*float64(gap)
			for _, size := range sizes[c.start : c.start+length] {
				extra -= size
			}
			if extra <= 0 {
				continue
			}
			// Round cumulative shares so the last pixel lands on the far edge.
			var prev float64
			for j := range length {
				next := math.Round(extra * float64(j+1) / float64(length))
				growth[c.start+j] = max(growth[c.start+j], next-prev)
				prev = next
			}
		}
		for _, c := range cells {
			for j := c.start; j < c.start+length; j++ {
				sizes[j] += growth[j]
				growth[j] = 0
			}
		}
	}

	// A span may end up satisfied entirely by the other tracks.
	// Keep explicit holes visible without redistributing the span
	// or overriding single-cell constraints and proportional tracks.
	for i, count := range occupied {
		if count < across && (weights == nil || weights[i+1] == weights[i]) {
			sizes[i] = max(sizes[i], DEFAULT_GAP)
		}
	}

	var shared float64
	if weights != nil && weights[n] > 0 {
		for i := range gd.objects {
			start, length, size := gd.span(i, horizontal)
			shares := weights[start+length] - weights[start]
			if shares == 0 {
				continue
			}
			need := math.Ceil(size) - float64(length-1)*float64(gap)
			for _, fitted := range sizes[start : start+length] {
				need -= fitted
			}
			shared = max(shared, math.Ceil(need*weights[n]/shares))
		}
		// Give even an unoccupied proportional track room to exist.
		for i := range n {
			if share := weights[i+1] - weights[i]; share > 0 {
				shared = max(shared, math.Ceil(weights[n]/share))
			}
		}
		var prev float64
		for i := range n {
			next := math.Round(shared * weights[i+1] / weights[n])
			sizes[i] += next - prev
			prev = next
		}
	}
	tracks := make([]mapTrack, n)
	var cursor float64
	for i, size := range sizes {
		tracks[i] = mapTrack{start: cursor, end: cursor + size}
		cursor += size + float64(gap)
	}
	return tracks, shared
}

func (gd *gridDiagram) placeTracks(cols, rows []mapTrack) {
	for i, o := range gd.objects {
		a := gd.area(i)
		x, y := cols[a.Column].start, rows[a.Row].start
		o.Width = cols[a.Column+a.Columns-1].end - x
		o.Height = rows[a.Row+a.Rows-1].end - y
		o.MoveWithDescendantsTo(x, y)
	}
	gd.width, gd.height = cols[gd.columns-1].end, rows[gd.rows-1].end
}
