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
	fit   func() // refit decorations and constrained shapes after shifting tracks
	gaps  []spanGap
}

type mapTrack struct {
	start, end    float64
	before, after float64 // self-loop overhang on each side
}

// A facing connection can borrow space inside either track. For example,
// an oval spanning two rows may leave room on its right, then grow wider
// when a loop in another column opens the gap between those rows.
type spanGap struct {
	a, b          *d2graph.Object
	before, after int // last track of a and first track of b, possibly across a hole
	horizontal    bool
	minimum       float64
}

// The depth of a 3D cell and the copies behind a stacked one extend past its
// right and top sides, into the gap.
func faceDistance(a, b *d2graph.Object, horizontal bool) float64 {
	deep := b
	if horizontal {
		deep = a
	}
	right, top := deep.GetModifierElementAdjustments()
	if horizontal {
		return b.TopLeft.X - a.TopLeft.X - a.Width - right
	}
	return b.TopLeft.Y - a.TopLeft.Y - a.Height - top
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
		return nil, fmt.Errorf("layout.map must have one area per child")
	}
	m := &mappedGrid{areas: make([]d2graph.GridArea, len(areas))}
	occupied := make([]bool, capacity)
	for i, o := range gd.objects {
		if o == nil || o.Box == nil {
			return nil, fmt.Errorf("layout.map child %d has no bounds", i)
		}
		a, ok := areas[gridmap.Fold(o.IDVal)]
		if !ok {
			return nil, fmt.Errorf("layout.map has no area for %s", o.ID)
		}
		if a.Row < 0 || a.Rows <= 0 || a.Rows > gd.rows-a.Row ||
			a.Column < 0 || a.Columns <= 0 || a.Columns > gd.columns-a.Column {
			return nil, fmt.Errorf("layout.map area %s is outside the grid", o.ID)
		}
		for r := a.Row; r < a.Row+a.Rows; r++ {
			start := r*gd.columns + a.Column
			for j := start; j < start+a.Columns; j++ {
				if occupied[j] {
					return nil, fmt.Errorf("layout.map area %s overlaps another area", o.ID)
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
		gd.refitMap()
	}
	return changed
}

// Keep every span and its loop gutters aligned with the moving tracks.
// A wider gutter moves both ends of the next track together. A wider
// track moves its far edge with the start of the following track.
func (gd *gridDiagram) shiftMap(x, y []float64, grow bool) {
	gd.mapped.shiftTracks(x, y, grow)
	gd.refitMap()
}

func (m *mappedGrid) shiftTracks(x, y []float64, grow bool) {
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
}

// Restoring space beside a span can grow another span on the opposite
// axis. Measure both directions twice. For longer chains, reserve enough
// room between the tracks themselves, independent of the final fit.
func (gd *gridDiagram) refitMap() {
	const measured = 2
	m := gd.mapped
	for pass := 0; ; pass++ {
		gd.placeTracks(m.x, m.y)
		m.fit()
		if pass > measured || !m.restoreGaps(pass == measured) {
			return
		}
	}
}

func (m *mappedGrid) restoreGaps(useTracks bool) bool {
	var x, y []float64
	for _, g := range m.gaps {
		gap := faceDistance(g.a, g.b, g.horizontal)
		if gap >= g.minimum {
			continue
		}
		if x == nil {
			x, y = make([]float64, len(m.x)), make([]float64, len(m.y))
		}
		axis := x
		if !g.horizontal {
			axis = y
		}
		axis[g.after] = max(axis[g.after], g.minimum-gap)
	}
	if x == nil {
		return false
	}
	if useTracks {
		for _, g := range m.gaps {
			axis, tracks := x, m.x
			if !g.horizontal {
				axis, tracks = y, m.y
			}
			gap := tracks[g.after].start - tracks[g.before].end
			axis[g.after] = max(axis[g.after], g.minimum-gap)
		}
	}
	for _, shifts := range [][]float64{x, y} {
		for i := 1; i < len(shifts); i++ {
			shifts[i] += shifts[i-1]
		}
	}
	m.shiftTracks(x, y, false)
	return true
}
