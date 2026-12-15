package sequencediagram

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func lostMessageGap(e *d2graph.Edge) float64 {
	w, _ := d2target.CrossArrowhead.Dimensions(e.StrokeWidth())
	return math.Ceil(w/2 + label.PADDING)
}

// Work in horizontal distances from the sender, so left and right arrows
// choose the same gap. A cross on an intervening lane looks like a delivery.
func (d *diagram) lostMessageWidth(it *item, from, to *geo.Point) float64 {
	e := it.edge
	sender, receiver := e.SequenceEndpoints()
	start, end := d.rank[d.owner[sender]], d.rank[d.owner[receiver]]
	lo, hi := min(start, end), max(start, end)
	margin := lostMessageGap(e)
	minimum, maximum := it.lostMinimum, math.Abs(to.X-from.X)-margin
	want := gap(e.WidthAttr, 0)
	preferred := min(max(minimum, want), maximum)
	dir := math.Copysign(1, to.X-from.X)

	// The marker center trails the route tip by half its width plus half
	// the receiver stroke (the marker reference cancels the line inset).
	w, _ := d2target.CrossArrowhead.Dimensions(e.StrokeWidth())
	inset := (w + receiver.StrokeWidth()) / 2
	projection := func(run float64) float64 { return inset * run / math.Hypot(run, it.drop) }
	// Bound the projected inset over all usable lengths on a diagonal.
	near, far := projection(minimum), projection(maximum)
	type interval struct{ left, right float64 }
	var blocked []interval
	avoid := func(lane int, x, radius float64) {
		center := dir * (x - from.X)
		left := math.Floor(center - radius - margin + near)
		right := math.Ceil(center + radius + margin + far)
		switch lane {
		case start:
			minimum = max(minimum, right)
		case end:
			maximum = min(maximum, left)
		default:
			blocked = append(blocked, interval{left, right})
		}
	}
	for _, actor := range d.lanes[lo+1 : hi] {
		life := d.lifetimes[actor]
		if life.create != nil && actor.TopLeft.Y > to.Y+margin ||
			life.delete != nil && life.delete.TopLeft.Y+life.delete.Height < to.Y-margin-inset {
			continue
		}
		avoid(d.rank[actor], actor.Center().X, .5)
	}
	for _, s := range d.spans {
		lane := d.rank[d.owner[s]]
		if lane < lo || lane > hi || s.TopLeft.Y > to.Y+margin || s.TopLeft.Y+s.Height < to.Y-margin-inset {
			continue
		}
		avoid(lane, s.Center().X, (s.Width+s.StrokeWidth())/2)
	}
	if len(blocked) == 0 && minimum <= maximum {
		return min(max(minimum, want), maximum)
	}
	sort.Slice(blocked, func(i, j int) bool { return blocked[i].left < blocked[j].left })
	best := math.Inf(1)
	consider := func(left, right float64) {
		if left <= right {
			candidate := min(max(left, want), right)
			if math.Abs(candidate-want) < math.Abs(best-want) {
				best = candidate
			}
		}
	}
	cursor := minimum
	for _, b := range blocked {
		if b.left >= maximum {
			break
		}
		consider(cursor, b.left)
		cursor = max(cursor, b.right)
	}
	consider(cursor, maximum)
	if math.IsInf(best, 1) {
		// A wide caption can consume every opening. Make a slot immediately
		// before the recipient and let the usual lane reflow place it.
		i := hi - 1
		if end == lo {
			i = lo
		}
		distance := d.lanes[i+1].Center().X - d.lanes[i].Center().X
		d.laneGaps = append(d.laneGaps, laneConstraint{i, i + 1, distance + cursor - maximum})
		return preferred
	}
	return best
}

// Report only the selected layout. A width trial can introduce
// temporary conflicts or shorten a lost message before it is discarded.
func (d *diagram) warnConstraints(ctx context.Context) {
	if key := d.labelConflict; key != nil {
		d2compiler.ReportWarning(ctx, d2ast.Error{
			Code: "sequence-label-overlap", Range: key.Range,
			Message: "timed message labels may overlap. Increase vertical-gap or change label.near on one message",
		})
	}
	warnLostMessageWidths(ctx, d.graph)
}

func warnLostMessageWidths(ctx context.Context, g *d2graph.Graph) {
	for _, e := range g.Edges {
		if !e.IsLostSequenceMessage() || len(e.Route) != 2 || e.WidthAttr.MapKey == nil {
			continue
		}
		want := gap(e.WidthAttr, 0)
		got := math.Abs(e.Route[1].X - e.Route[0].X)
		if math.Abs(want-got) < 1e-6 {
			continue
		}
		reason := "to keep the cross clear of intervening lifelines and activations"
		_, receiver := e.SequenceEndpoints()
		from := e.Route[0]
		if e.SrcArrow {
			from = e.Route[1]
		}
		available := math.Abs(receiver.Center().X-from.X) - lostMessageGap(e)
		if receiver.IsSequenceDiagramSpan() {
			available -= receiver.Width / 2
		}
		if want > available {
			reason = "to keep the cross clear of the recipient"
		} else if want < messageLabelRun(e, e.Route[0].X > e.Route[1].X, 0, 0) {
			reason = "to fit the caption and cross"
		}
		d2compiler.ReportWarning(ctx, d2ast.Error{
			Code: "sequence-message-width", Range: e.WidthAttr.MapKey.Range,
			Message: fmt.Sprintf("sequence message uses %g px instead of %g px %s", got, want, reason),
		})
	}
}
