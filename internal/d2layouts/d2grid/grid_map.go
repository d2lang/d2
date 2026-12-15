package d2grid

import (
	"fmt"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/gridmap"
	"github.com/d2lang/d2/lib/label"
)

type mappedGrid struct {
	areas []d2graph.GridArea // parallel to gridDiagram.objects
	x, y  []mapTrack
	fit   func() // refit decorations and constrained shapes if loops widen a gutter
}

type mapTrack struct {
	start, end    float64
	before, after float64 // self-loop overhang on each side
}

// Serialized graphs can bypass source validation. Check bounds before adding
// spans or allocating tracks. Disjoint areas also bound the total number of
// track visits in either direction by the grid's capacity.
func (gd *gridDiagram) readMap(areas map[string]d2graph.GridArea) (*mappedGrid, error) {
	capacity, err := d2graph.GridCapacity(gd.rows, gd.columns)
	if err != nil {
		return nil, err
	}
	if len(areas) == 0 || len(areas) != len(gd.objects) || len(areas) > capacity {
		return nil, fmt.Errorf("grid-map must have one area per child")
	}
	m := &mappedGrid{areas: make([]d2graph.GridArea, len(areas))}
	occupied := make([]bool, capacity)
	for i, o := range gd.objects {
		if o == nil || o.Box == nil {
			return nil, fmt.Errorf("grid-map child %d has no bounds", i)
		}
		a, ok := areas[gridmap.Fold(o.IDVal)]
		if !ok {
			return nil, fmt.Errorf("grid-map has no area for %s", o.ID)
		}
		if a.Row < 0 || a.Rows <= 0 || a.Rows > gd.rows-a.Row ||
			a.Column < 0 || a.Columns <= 0 || a.Columns > gd.columns-a.Column {
			return nil, fmt.Errorf("grid-map area %s is outside the grid", o.ID)
		}
		for r := a.Row; r < a.Row+a.Rows; r++ {
			start := r*gd.columns + a.Column
			for j := start; j < start+a.Columns; j++ {
				if occupied[j] {
					return nil, fmt.Errorf("grid-map area %s overlaps another area", o.ID)
				}
				occupied[j] = true
			}
		}
		m.areas[i] = a
	}
	return m, nil
}

// Size single tracks first, then satisfy successively longer spans. Each
// spanning cell needs only the space not already provided by its tracks and
// internal gaps. Plan equal-length spans together so declaration order cannot
// affect the result when their projections overlap.
func (gd *gridDiagram) mapTracks(n, gap int, horizontal bool) []mapTrack {
	type span struct {
		start int
		size  float64
	}
	spans := make([][]span, n+1)
	sizes := make([]float64, n)
	used := make([]bool, n)
	for i, area := range gd.mapped.areas {
		start, length, size := area.Row, area.Rows, gd.objects[i].Height
		if horizontal {
			start, length, size = area.Column, area.Columns, gd.objects[i].Width
		}
		for j := start; j < start+length; j++ {
			used[j] = true
		}
		if length == 1 {
			sizes[start] = max(sizes[start], math.Ceil(size))
		} else {
			spans[length] = append(spans[length], span{start, math.Ceil(size)})
		}
	}
	growth := make([]float64, n)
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
	tracks := make([]mapTrack, n)
	var cursor float64
	for i, size := range sizes {
		if !used[i] {
			// A whole row or column of holes has no natural measurement.
			size = DEFAULT_GAP
		}
		tracks[i] = mapTrack{start: cursor, end: cursor + size}
		cursor += size + float64(gap)
	}
	return tracks
}

func (gd *gridDiagram) placeMap() {
	m := gd.mapped
	for i, a := range m.areas {
		o := gd.objects[i]
		x, y := m.x[a.Column].start, m.y[a.Row].start
		o.Width = m.x[a.Column+a.Columns-1].end - x
		o.Height = m.y[a.Row+a.Rows-1].end - y
		o.MoveWithDescendantsTo(x, y)
	}
	gd.width, gd.height = m.x[gd.columns-1].end, m.y[gd.rows-1].end
}

// Reserve space only at the outer boundaries of each loop's area. A bar that
// crosses an expanded gutter must still cover the entire run of tracks.
func (gd *gridDiagram) spaceMapLoops(areas map[string]d2graph.GridArea, loops []*d2graph.Edge) bool {
	m := gd.mapped
	for _, e := range loops {
		a, ok := areas[gridmap.Fold(e.Src.IDVal)]
		if !ok {
			continue
		}
		left, top, right, bottom := routeBounds(e)
		x1, x2 := &m.x[a.Column], &m.x[a.Column+a.Columns-1]
		y1, y2 := &m.y[a.Row], &m.y[a.Row+a.Rows-1]
		x1.before, x2.after = max(x1.before, x1.start-left), max(x2.after, right-x2.end)
		y1.before, y2.after = max(y1.before, y1.start-top), max(y2.after, bottom-y2.end)
	}
	changed := false
	for _, tracks := range [][]mapTrack{m.x, m.y} {
		var shift float64
		for i := 1; i < len(tracks); i++ {
			prev, next := tracks[i-1], &tracks[i]
			if prev.after > 0 || next.before > 0 {
				shift = max(shift, math.Ceil(prev.end+prev.after+label.PADDING+next.before-next.start))
			}
			next.start += shift
			next.end += shift
		}
		changed = changed || shift > 0
	}
	if changed {
		gd.placeMap()
		m.fit()
	}
	return changed
}
