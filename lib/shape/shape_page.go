package shape

import (
	"math"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	// TODO: cleanup
	pageCornerWidth  = 20.8164
	pageCornerHeight = 20.348
)

var pageKind = shapeKind{
	typ:             PAGE_TYPE,
	paddingX:        defaultPaddingX,
	paddingY:        pageCornerHeight + defaultPaddingY,
	innerBox:        pageInnerBox,
	dimensionsToFit: pageDimensionsToFit,
	path:            pageOuterPath,
	extraPath:       pageInnerPath,
	trace:           pageTrace,
}

func NewPage(box *geo.Box) Shape {
	return newShape(&pageKind, box)
}

func pageInnerBox(s *shape) *geo.Box {
	// Note: for simplicity this assumes shape padding is greater than pageCornerSize
	width := s.Box.Width
	// consider right hand side occupied by corner for short pages
	if s.Box.Height < 3*pageCornerHeight {
		width -= pageCornerWidth
	}
	return geo.NewBox(s.Box.TopLeft.Copy(), width, s.Box.Height)
}

// PageNoteLabelBox keeps a top-aligned caption below a sequence note's
// folded corner when its text would run into the fold. Short pages
// already reserve the entire right column in pageInnerBox.
func PageNoteLabelBox(page Shape, pos label.Position, width, height float64) *geo.Box {
	box := page.GetInnerBox()
	switch pos {
	case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
		at := pos.GetPointOnBox(box, label.PADDING, width, height)
		fold := box.TopLeft.X + page.GetBox().Width - pageCornerWidth
		if at.X+width > fold && box.Height >= pageCornerHeight+height+label.PADDING {
			box.TopLeft.Y += pageCornerHeight
			box.Height -= pageCornerHeight
		}
	}
	return box
}

func pageOuterPath(box *geo.Box) *svg.SvgPathContext {
	return pageOuterOutline(box, svg.NewSVGPathContext)
}

// pageOuterOutline draws the outline of pageOuterPath into a path made by newPath.
func pageOuterOutline[P pathBuilder](box *geo.Box, newPath func(*geo.Point, float64, float64) P) P {
	// TODO: cleanup
	pc := newPath(box.TopLeft, 1., 1.)
	pc.StartAt(pc.Absolute(0.5, 0))
	pc.H(false, box.Width-20.8164)
	pc.C(false, box.Width-19.6456, 0.0, box.Width-18.521, 0.456297, box.Width-17.6811, 1.27202)
	pc.L(false, box.Width-1.3647, 17.12)
	pc.C(false, box.Width-0.4923, 17.9674, box.Width, 19.1318, box.Width, 20.348)
	pc.V(false, box.Height-0.5)
	pc.C(false, box.Width, box.Height-0.2239, box.Width-0.2239, box.Height, box.Width-0.5, box.Height)

	pc.H(false, 0.499999)
	pc.C(false, 0.223857, box.Height, 0, box.Height-0.2239, 0, box.Height-0.5)
	pc.V(false, 0.499999)
	pc.C(false, 0, 0.223857, 0.223857, 0, 0.5, 0)
	pc.Z()
	return pc
}

func pageInnerPath(box *geo.Box) *svg.SvgPathContext {
	pc := svg.NewSVGPathContext(box.TopLeft, 1., 1.)
	pc.StartAt(pc.Absolute(box.Width-1.08197, box.Height))
	pc.H(false, 1.08196)
	pc.C(true, -0.64918, 0, -1.08196, -0.43287, -1.08196, -1.08219)
	pc.V(false, 1.08219)
	pc.C(true, 0, -0.64931, 0.43278, -1.08219, 1.08196, -1.08219)

	pc.H(true, box.Width-22.72132)
	pc.C(true, 0.64918, 0, 1.08196, 0.43287, 1.08196, 1.08219)
	pc.V(true, 17.09863)
	pc.C(true, 0, 1.29863, 0.86557, 2.38082, 2.38032, 2.38082)
	pc.H(false, box.Width-1.08197)
	pc.C(true, .64918, 0, 1.08196, 0.43287, 1.08196, 1.08196)
	pc.V(false, box.Height-1.0822)
	pc.C(false, box.Width-1.0, box.Height-0.43288, box.Width-0.43279, box.Height, box.Width-1.08197, box.Height)
	pc.Z()
	return pc
}

func pageTrace(box *geo.Box, t *borderTracer) {
	pageOuterOutline(box, t.newPath)
}

func pageDimensionsToFit(width, height, paddingX, paddingY float64) (float64, float64) {
	totalWidth := width + paddingX
	totalHeight := height + paddingY
	// add space for corner with short pages
	if totalHeight < 3*pageCornerHeight {
		totalWidth += pageCornerWidth
	}
	totalWidth = math.Max(totalWidth, 2*pageCornerWidth)
	totalHeight = math.Max(totalHeight, pageCornerHeight)
	return math.Ceil(totalWidth), math.Ceil(totalHeight)
}
