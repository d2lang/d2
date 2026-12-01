package svg

const FittedImageAttribute = "data-d2-image-fit"

// ImageReferencePattern identifies source attributes of SVG images and images
// emitted for fitted D2 shapes when their dimensions are not known at render
// time. The marker avoids opting ordinary XHTML markup into asset bundling.
const ImageReferencePattern = `(?:<image href|<img ` + FittedImageAttribute + `="" src)="([^"]+)"`
