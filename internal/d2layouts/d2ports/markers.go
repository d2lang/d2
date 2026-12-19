package d2ports

import (
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A connection endpoint uses a placeholder in the layout graph. It has
// no shape stroke in the rendered diagram.
func markerBorder(e *d2graph.Edge, i int) float64 {
	if i == 0 && e.SrcEdge == nil {
		return e.Src.StrokeWidth()
	}
	if i == 1 && e.DstEdge == nil {
		return e.Dst.StrokeWidth()
	}
	return 0
}

// JunctionGap is the distance from a host centerline to the tip of a
// directional marker. A dot or circle is centered on the host instead.
func JunctionGap(head d2target.Arrowhead, hostStroke float64) float64 {
	switch head {
	case d2target.NoArrowhead, d2target.CircleArrowhead, d2target.FilledCircleArrowhead:
		return 0
	}
	return 5 + hostStroke/2
}

// MarkerRuns gives the straight runs needed before the first and after
// the last turn. Leave two pixels beyond the painted tip for rounding.
func MarkerRuns(e *d2graph.Edge) (runs [2]float64) {
	src, dst := e.Arrowheads()
	stroke := e.StrokeWidth()
	for i, head := range [2]d2target.Arrowhead{src, dst} {
		if [2]*d2graph.Edge{e.SrcEdge, e.DstEdge}[i] != nil {
			if r := head.JunctionRadius(stroke); r > 0 {
				runs[i] = r + 2
				continue
			}
		}
		if w, _ := head.InkDimensions(stroke); w > 0 {
			runs[i] = w + markerBorder(e, i)/2 + 2
		}
	}
	return runs
}

func coversMarker(e *d2graph.Edge, box geo.Box, k int) bool {
	for j, b := range wireMarkers(e) {
		if (k < 0 || k == j) && b.TopLeft != nil && box.Overlaps(b) {
			return true
		}
	}
	return false
}

func wireMarkers(e *d2graph.Edge) (boxes [2]geo.Box) {
	src, dst := e.Arrowheads()
	stroke := e.StrokeWidth()
	for j, head := range [2]d2target.Arrowhead{src, dst} {
		k := j * (len(e.Route) - 1)
		tip := e.Route[k]
		if [2]*d2graph.Edge{e.SrcEdge, e.DstEdge}[j] != nil {
			if r := head.JunctionRadius(stroke); r > 0 {
				boxes[j] = geo.Box{TopLeft: geo.NewPoint(tip.X-r, tip.Y-r), Width: 2 * r, Height: 2 * r}
				continue
			}
		}
		if head != d2target.NoArrowhead {
			if l, h, ok := head.MarkerBounds(e.Route[k+1-2*j], tip, stroke, markerBorder(e, j)); ok {
				boxes[j] = geo.Box{TopLeft: &l, Width: h.X - l.X, Height: h.Y - l.Y}
			}
		}
	}
	return boxes
}
