package d2grid

import (
	"fmt"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/gridmap"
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

// Reserve space only at the outer boundaries of each loop's area. A bar that
// crosses an expanded gutter must still cover the entire run of tracks.
func (gd *gridDiagram) spaceMapLoops(areas map[string]d2graph.GridArea, loops []*d2graph.Edge, padding float64) bool {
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
				shift = max(shift, math.Ceil(prev.end+prev.after+padding+next.before-next.start))
			}
			next.start += shift
			next.end += shift
		}
		changed = changed || shift > 0
	}
	if changed {
		gd.placeTracks(m.x, m.y)
		m.fit()
	}
	return changed
}

// Keep every span and its loop gutters aligned with the moving tracks.
// A wider gutter moves both ends of the next track together. A wider
// track moves its far edge with the start of the following track.
func (gd *gridDiagram) shiftMap(x, y []float64, grow bool) {
	m := gd.mapped
	end := 0
	if grow {
		end = 1
	}
	for i := range m.x {
		m.x[i].start += x[i]
		m.x[i].end += x[i+end]
	}
	for i := range m.y {
		m.y[i].start += y[i]
		m.y[i].end += y[i+end]
	}
	gd.placeTracks(m.x, m.y)
	m.fit()
}
