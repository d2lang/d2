package shape

import (
	"math"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

const parallelWedgeWidth = 26.

var parallelogramKind = shapeKind{
	typ:             PARALLELOGRAM_TYPE,
	paddingX:        defaultPadding,
	paddingY:        defaultPadding,
	innerBox:        parallelogramInnerBox,
	dimensionsToFit: parallelogramDimensionsToFit,
	path:            parallelogramPath,
	trace:           parallelogramTrace,
}

func NewParallelogram(box *geo.Box) Shape {
	return newShape(&parallelogramKind, box)
}

func parallelogramInnerBox(s *shape) *geo.Box {
	tl := s.Box.TopLeft.Copy()
	width := s.Box.Width - 2*parallelWedgeWidth
	tl.X += parallelWedgeWidth
	return geo.NewBox(tl, width, s.Box.Height)
}

func parallelogramPath(box *geo.Box) *svg.SvgPathContext {
	return parallelogramOutline(box, svg.NewSVGPathContext)
}

// parallelogramOutline draws the outline of parallelogramPath into a path made by newPath.
func parallelogramOutline[P pathBuilder](box *geo.Box, newPath func(*geo.Point, float64, float64) P) P {
	wedgeWidth := parallelWedgeWidth
	// Note: box width should always be larger than parallelWedgeWidth
	// this just handles after collapsing into a line
	if box.Width <= wedgeWidth {
		wedgeWidth = box.Width / 2.0
	}
	pc := newPath(box.TopLeft, 1, 1)
	pc.StartAt(pc.Absolute(wedgeWidth, 0))
	pc.L(false, box.Width, 0)
	pc.L(false, box.Width-wedgeWidth, box.Height)
	pc.L(false, 0, box.Height)
	pc.L(false, 0, box.Height)
	pc.Z()
	return pc
}

func parallelogramTrace(box *geo.Box, t *borderTracer) {
	parallelogramOutline(box, t.newPath)
}

func parallelogramDimensionsToFit(width, height, paddingX, paddingY float64) (float64, float64) {
	totalWidth := width + paddingX + parallelWedgeWidth*2
	return math.Ceil(totalWidth), math.Ceil(height + paddingY)
}
