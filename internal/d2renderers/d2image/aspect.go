package d2image

import (
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

// Aspect converts validated D2 image options to the renderer's image geometry.
func Aspect(fit d2target.ImageFit, position d2target.ImagePosition) d2scene.AspectRatio {
	x, y, _ := position.Alignment()
	aspect := d2scene.AspectRatio{Align: d2scene.AlignXMinYMin + d2scene.AspectAlign(y*3+x)}
	switch fit {
	case d2target.ImageFill:
		aspect.Align = d2scene.AlignNone
	case d2target.ImageCover:
		aspect.Fit = d2scene.AspectSlice
	case d2target.ImageNone:
		aspect.Fit = d2scene.AspectNative
	case d2target.ImageScaleDown:
		aspect.Fit = d2scene.AspectScaleDown
	}
	return aspect
}
