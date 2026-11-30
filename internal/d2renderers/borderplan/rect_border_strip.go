package borderplan

import (
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// In a mixed run a consecutive chain can still share its contour when every
// cut belongs wholly to the next cell and the final cell keeps its full border.
// Other shapes and covering wires then keep their original paint positions.
func planContiguousRectRegions(out map[string]ShapeBorderPlan, shapes []d2target.Shape, run []int) {
	for start := 0; start+1 < len(run); {
		end := start + 1
		for ; end < len(run); end++ {
			a, b := &shapes[run[end-1]], &shapes[run[end]]
			cuts := out[a.ID][0].RectCuts
			if len(cuts) != 1 || a.Level != b.Level || !stripCell(a) || !stripCell(b) || !fullCellSide(a, b, cuts[0]) {
				break
			}
		}
		if end-start > 1 && out[shapes[run[end-1]].ID][0].Path == nil {
			planRectRegions(out, shapes, run[start:end], nil)
		}
		start = end
	}
}

func fullCellSide(a, b *d2target.Shape, cut BorderCut) bool {
	x, y := a.Pos.X, a.Pos.Y
	right, bottom := x+a.Width, y+a.Height
	if a.Pos.Y == b.Pos.Y && a.Height == b.Height && (right == b.Pos.X || b.Pos.X+b.Width == x) {
		seam := float64(max(x, b.Pos.X))
		return cut.From == (geo.Point{X: seam, Y: float64(y)}) && cut.To == (geo.Point{X: seam, Y: float64(bottom)})
	}
	if a.Pos.X == b.Pos.X && a.Width == b.Width && (bottom == b.Pos.Y || b.Pos.Y+b.Height == y) {
		seam := float64(max(y, b.Pos.Y))
		return cut.From == (geo.Point{X: float64(x), Y: seam}) && cut.To == (geo.Point{X: float64(right), Y: seam})
	}
	return false
}

func stripCell(s *d2target.Shape) bool {
	if s.Type != d2target.ShapeRectangle && s.Type != d2target.ShapeSquare && s.Type != "" {
		return false
	}
	if s.BorderRadius != 0 || s.Icon != nil || (s.FillPattern != "" && s.FillPattern != "none") {
		return false
	}
	if s.Label == "" {
		return true
	}
	// Moving the earlier cell's border after its text is safe only when the
	// whole caption, including its antialiasing fringe, lies inside the border.
	pos := label.FromString(s.LabelPosition)
	if s.LabelWidth <= 0 || s.LabelHeight <= 0 || s.Language != "" || pos.IsOutside() || pos.IsBorder() {
		return false
	}
	box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
	p := s.LabelTopLeft(pos, box)
	pad := s.RenderedStrokeWidth()/2 + 1
	return p.X-pad >= box.TopLeft.X && p.Y-pad >= box.TopLeft.Y &&
		p.X+float64(s.LabelWidth)+pad <= box.TopLeft.X+box.Width &&
		p.Y+float64(s.LabelHeight)+pad <= box.TopLeft.Y+box.Height
}
