package d2target

import (
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/svg"
)

// A strip of cells has one uninterrupted outer border. Drawing the individual
// cell corners leaves antialiasing seams at the ends of its dividers.
func planRectStrips(out map[string]ShapeBorderPlan, shapes []Shape, run []int) {
	for start := 0; start+1 < len(run); {
		first := &shapes[run[start]]
		last := first
		end := start + 1
		var direction int
		var strip RectBorderStrip
		for ; end < len(run); end++ {
			next := &shapes[run[end]]
			cuts := out[last.ID][0].RectCuts
			if len(cuts) != 1 || last.Level != next.Level {
				break
			}
			seam := cuts[0]
			side := fullCellSide(last, next, seam)
			if side == 0 || (direction != 0 && side != direction) ||
				!stripCell(last) || !stripCell(next) {
				break
			}
			direction = side
			if side == rightSide || side == leftSide {
				strip.Vertical = append(strip.Vertical, int(seam.From.X))
			} else {
				strip.Horizontal = append(strip.Horizontal, int(seam.From.Y))
			}
			last = next
		}
		// A later owner outside this strip, including a covering connection,
		// must keep its share. In that case leave the residual plans alone.
		if last != first && out[last.ID][0].Path == nil {
			strip.X, strip.Y = min(first.Pos.X, last.Pos.X), min(first.Pos.Y, last.Pos.Y)
			strip.Width = max(first.Pos.X+first.Width, last.Pos.X+last.Width) - strip.X
			strip.Height = max(first.Pos.Y+first.Height, last.Pos.Y+last.Height) - strip.Y
			for _, i := range run[start : end-1] {
				out[shapes[i].ID][0] = ShapeBorder{Path: []svg.PathCommand{}}
			}
			out[last.ID] = ShapeBorderPlan{0: {Path: []svg.PathCommand{}, Strip: &strip}}
		}
		start = end
	}
}

const (
	rightSide = iota + 1
	leftSide
	bottomSide
	topSide
)

// A full shared side has two T junctions. The cells must touch on opposite
// sides of the cut, and their perpendicular limits must match exactly.
func fullCellSide(a, b *Shape, cut BorderCut) int {
	x, y := a.Pos.X, a.Pos.Y
	right, bottom := x+a.Width, y+a.Height
	if cut.From.X == cut.To.X && cut.From.Y == float64(y) && cut.To.Y == float64(bottom) && b.Pos.Y == y && b.Height == a.Height {
		if b.Pos.X == right && cut.From.X == float64(right) {
			return rightSide
		}
		if b.Pos.X+b.Width == x && cut.From.X == float64(x) {
			return leftSide
		}
	}
	if cut.From.Y == cut.To.Y && cut.From.X == float64(x) && cut.To.X == float64(right) && b.Pos.X == x && b.Width == a.Width {
		if b.Pos.Y == bottom && cut.From.Y == float64(bottom) {
			return bottomSide
		}
		if b.Pos.Y+b.Height == y && cut.From.Y == float64(y) {
			return topSide
		}
	}
	return 0
}

func stripCell(s *Shape) bool {
	if s.Type != ShapeRectangle && s.Type != ShapeSquare && s.Type != "" {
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
