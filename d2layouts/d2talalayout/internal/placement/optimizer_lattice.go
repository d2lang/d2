package placement

import (
	"math"
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
)

// For a fixed moving box, the points at which a sibling survives the
// broad-phase test are a rectangle. So are the points where it can
// overlap, using its largest directional gap. Index each rectangle by
// separate X and Y intervals. One AND per pair of coordinates gives us
// the candidates in graph order, including when boxes overlap each other.
type scanBand struct {
	charged  uint64 // spacing evaluations, even ones that reject the box
	possible uint64 // padded intersections, before directional spacing
	occupied uint64 // exact top-left matches, including the moving box
}

const maxScanBands = 256

type scanBands struct {
	x, y                        [maxScanBands + 1]scanBand // one end marker beyond the final band
	baseX, baseY, width, height int
	cell                        float64
	directional                 uint64
}

// One fixed-size scratch area per optimizer. It retains no graph data.
var scanBandPool = typedpool.New(func() *scanBands { return new(scanBands) })

// All boundary arithmetic below must be exact, including on 32-bit
// targets. With integral operands of this size, the sums are exact and
// the quotients are either integral or at least 1/cell from an integer.
// This also bounds the indices used to build the tables.
func bandInteger(v float64) bool {
	return math.Abs(v) <= 1<<28 && v == math.Trunc(v)
}

// Mark the two ends of each half-open interval. Prefix XOR turns the
// marks into membership masks in time linear in nodes plus axis lengths.
func markBands(axis []scanBand, base int, cell float64, left, right, size, reach, pad, gap float64, bit uint64) {
	// The broad phase includes contact. The overlap test is strict.
	first := int(math.Ceil((left-size-reach)/cell)) - base
	end := int(math.Floor((right+pad)/cell)) - base + 1
	axis[first].charged ^= bit
	axis[end].charged ^= bit
	first = int(math.Floor((left-size-gap)/cell)) - base + 1
	end = int(math.Ceil((right+gap)/cell)) - base
	axis[first].possible ^= bit
	axis[end].possible ^= bit
}

func expandBands(axis []scanBand) {
	for i := 1; i < len(axis); i++ {
		axis[i].charged ^= axis[i-1].charged
		axis[i].possible ^= axis[i-1].possible
	}
}

func (b *scanBands) build(t *optimizerScanTable, index *optimizerSpatialIndex, cell, minX, minY, maxX, maxY float64) bool {
	if cell < 1 || !bandInteger(cell) || !bandInteger(minX) || !bandInteger(minY) || !bandInteger(maxX) || !bandInteger(maxY) ||
		!bandInteger(t.width) || !bandInteger(t.height) || t.width < 0 || t.height < 0 ||
		!bandInteger(t.maxSafeDelta) || t.maxSafeDelta < 0 || t.node.TopLeft == nil {
		return false
	}
	// The moving node is absent from the overlap scan but may win an
	// occupancy lookup at its starting point.
	x, y := t.node.TopLeft.X, t.node.TopLeft.Y
	if !bandInteger(x) || !bandInteger(y) {
		return false
	}
	b.cell = cell
	b.baseX = int(math.Floor(min(minX, x) / cell))
	b.baseY = int(math.Floor(min(minY, y) / cell))
	b.width = int(math.Ceil(max(maxX, x)/cell)) - b.baseX + 1
	b.height = int(math.Ceil(max(maxY, y)/cell)) - b.baseY + 1
	if b.width < 1 || b.width > maxScanBands || b.height < 1 || b.height > maxScanBands {
		return false
	}
	clear(b.x[:b.width+1])
	clear(b.y[:b.height+1])
	b.directional = 0
	for i := range t.entries {
		e := &t.entries[i]
		if e.kind != optimizerScanPlaced {
			continue
		}
		if !bandInteger(e.left) || !bandInteger(e.top) || !bandInteger(e.right) || !bandInteger(e.bottom) ||
			e.right < e.left || e.bottom < e.top || !t.ensureDeltaProfile(e) || e.maxDelta < 1 || e.maxDelta > t.maxSafeDelta {
			return false
		}
		bit := uint64(1) << uint(i)
		if e.deltaMode == 2 {
			b.directional |= bit
		}
		markBands(b.x[:], b.baseX, cell, e.left, e.right, t.width, t.effMaxSafeDelta, t.maxSafeDelta, e.maxDelta, bit)
		markBands(b.y[:], b.baseY, cell, e.top, e.bottom, t.height, t.effMaxSafeDelta, t.maxSafeDelta, e.maxDelta, bit)
	}
	// Use the optimizer's original occupancy snapshot even during a hub
	// re-search. The slot already holds the first node at a shared position.
	for i := range index.occupied {
		slot := &index.occupied[i]
		if !slot.used {
			continue
		}
		if !bandInteger(slot.x) || !bandInteger(slot.y) {
			return false
		}
		ix, iy := int(slot.x/cell), int(slot.y/cell)
		if float64(ix)*cell != slot.x || float64(iy)*cell != slot.y {
			continue
		}
		if uint(ix-b.baseX) >= uint(b.width) || uint(iy-b.baseY) >= uint(b.height) {
			return false
		}
		bit := uint64(1) << uint(slot.graphIndex)
		b.x[ix-b.baseX].occupied |= bit
		b.y[iy-b.baseY].occupied |= bit
	}
	expandBands(b.x[:b.width])
	expandBands(b.y[:b.height])
	return true
}

func (b *scanBands) query(t *optimizerScanTable, x, y, rx, ry float64) (optimizerPointAnswer, bool) {
	// A rounded offset may not be an exact lattice point. In that case
	// fall back to the normal scan and its memoized point answers.
	ix, iy := int(rx), int(ry)
	if float64(ix)*b.cell != x || float64(iy)*b.cell != y {
		return optimizerPointAnswer{}, false
	}
	out := optimizerPointAnswer{occupant: -1, units: 1, unitsExcepted: 1}
	ix -= b.baseX
	iy -= b.baseY
	if uint(ix) < uint(b.width) && uint(iy) < uint(b.height) {
		col, row := &b.x[ix], &b.y[iy]
		if m := col.occupied & row.occupied; m != 0 {
			out.occupant = int32(bits.TrailingZeros64(m))
			out.occupied = true
			return out, true
		}
		charged := col.charged & row.charged
		for m := col.possible & row.possible; m != 0; m &= m - 1 {
			i := bits.TrailingZeros64(m)
			if m&-m&b.directional != 0 {
				e := &t.entries[i]
				right, bottom := x+t.width, y+t.height
				d := float64(e.delta[e.orientation(x, y, right, bottom)])
				if !(x < e.right+d && right+d > e.left && y < e.bottom+d && bottom+d > e.top) {
					continue
				}
			}
			// Count every spacing check up to and including the first hit.
			// m^(m-1) keeps this prefix even when i == 63.
			prefix := m ^ (m - 1)
			out.occupied = true
			out.units += uint64(i+1) + t.edgeUnits*uint64(bits.OnesCount64(charged&prefix))
			out.unitsExcepted = out.units + t.othersUpTo(i)
			return out, true
		}
		out.units += t.edgeUnits * uint64(bits.OnesCount64(charged))
	}
	out.units += uint64(len(t.entries))
	out.unitsExcepted = out.units + t.totalOthers
	return out, true
}
