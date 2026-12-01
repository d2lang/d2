package d2target

// ImageFit controls how an image is sized within its shape.
type ImageFit string

const (
	ImageContain   ImageFit = "contain"
	ImageCover     ImageFit = "cover"
	ImageFill      ImageFit = "fill"
	ImageNone      ImageFit = "none"
	ImageScaleDown ImageFit = "scale-down"
)

func (fit ImageFit) Valid() bool {
	switch fit {
	case "", ImageContain, ImageCover, ImageFill, ImageNone, ImageScaleDown:
		return true
	default:
		return false
	}
}

// ImagePosition locates the fitted image within its shape.
type ImagePosition string

// Alignment returns the horizontal and vertical anchors as 0 (start), 1
// (center), or 2 (end).
func (position ImagePosition) Alignment() (x, y int, ok bool) {
	switch position {
	case "top-left":
		return 0, 0, true
	case "top-center":
		return 1, 0, true
	case "top-right":
		return 2, 0, true
	case "center-left":
		return 0, 1, true
	case "", "center", "center-center":
		return 1, 1, true
	case "center-right":
		return 2, 1, true
	case "bottom-left":
		return 0, 2, true
	case "bottom-center":
		return 1, 2, true
	case "bottom-right":
		return 2, 2, true
	default:
		return 0, 0, false
	}
}
