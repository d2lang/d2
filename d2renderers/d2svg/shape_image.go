package d2svg

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"

	"github.com/d2lang/d2/d2renderers/d2image"
	"github.com/d2lang/d2/d2renderers/d2scene"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/rasterimage"
	"github.com/d2lang/d2/lib/svg"
)

// ImageSize provides the intrinsic dimensions of an image source in diagram
// units. When unavailable, standalone SVG uses the browser's image sizing.
type ImageSize func(ctx context.Context, source string) (width, height float64, ok bool)

type imageSizeLookup func(source string) (width, height float64, ok bool)

func appendFittedShapeImage(writer *objectWriter, image *d2themes.ThemableElement, shape d2target.Shape, clip svg.ID) error {
	frame := d2scene.Box{Width: float64(shape.Width), Height: float64(shape.Height)}
	frameAttrs := []svg.Attribute{
		svg.IntAttr("x", shape.Pos.X), svg.IntAttr("y", shape.Pos.Y),
		svg.IntAttr("width", shape.Width), svg.IntAttr("height", shape.Height),
	}
	var width, height float64
	var ok bool
	if writer.imageSize != nil {
		width, height, ok = writer.imageSize(image.Href)
	}
	if !ok {
		width, height, ok = dataImageSize(writer.ctx, image.Href)
	}
	if ok && width > 0 && height > 0 && !math.IsInf(width, 0) && !math.IsInf(height, 0) {
		source := d2scene.Box{Width: width, Height: height}
		mapping, err := d2scene.AspectRatioMatrix(source, frame, d2image.Aspect(shape.ImageFit, shape.ImagePosition))
		if err != nil {
			return fmt.Errorf("image %q: %w", shape.ID, err)
		}
		if shape.IconBorderRadius != 0 {
			fmt.Fprint(writer, svg.OpenElement("g", svg.Attr("clip-path", svg.LocalIRI(clip))))
		}
		fmt.Fprint(writer, svg.OpenElement("svg", append(frameAttrs, svg.Attr("overflow", "hidden"))...))
		image.X, image.Y, image.Width, image.Height = 0, 0, width, height
		image.Transform = fmt.Sprintf("matrix(%s 0 0 %s %s %s)",
			svg.FormatFloat(mapping.A), svg.FormatFloat(mapping.D), svg.FormatFloat(mapping.E), svg.FormatFloat(mapping.F))
		fmt.Fprint(writer, image.Render(), "</svg>")
		if shape.IconBorderRadius != 0 {
			fmt.Fprint(writer, "</g>")
		}
		return nil
	}

	if shape.ImageFit == d2target.ImageFill {
		image.AddAttributes(svg.Attr("preserveAspectRatio", "none"))
		if shape.IconBorderRadius != 0 {
			image.SetClipPathID(clip)
		}
		fmt.Fprint(writer, image.Render())
		return nil
	}

	// A URL can be fitted in a browser without opening it here. This is also
	// used by browser/WASM clients, where Go cannot inspect a remote image.
	if shape.IconBorderRadius != 0 {
		frameAttrs = append(frameAttrs, svg.Attr("clip-path", svg.LocalIRI(clip)))
	}
	fit := shape.ImageFit
	if fit == "" {
		fit = d2target.ImageContain
	}
	x, y, _ := shape.ImagePosition.Alignment()
	style := fmt.Sprintf("display:block;width:100%%;height:100%%;object-fit:%s;object-position:%d%% %d%%", fit, x*50, y*50)
	fmt.Fprint(writer, svg.OpenElement("foreignObject", frameAttrs...),
		svg.EmptyElement("img", svg.Attr(svg.FittedImageAttribute, ""), svg.Attr("src", image.Href),
			svg.Attr("xmlns", "http://www.w3.org/1999/xhtml"), svg.Attr("alt", ""), svg.Attr("style", style)),
		"</foreignObject>")
	return nil
}

// Read only image configuration, never pixels. Limit header work even when
// this entry point is used without a caller-provided asset resolver.
func dataImageSize(ctx context.Context, source string) (width, height float64, ok bool) {
	if len(source) < len("data:") || !strings.EqualFold(source[:len("data:")], "data:") {
		return 0, 0, false
	}
	source = source[len("data:"):]
	comma := strings.IndexByte(source[:min(len(source), 1024)], ',')
	if comma < 0 {
		return 0, 0, false
	}
	meta, body := strings.ToLower(source[:comma]), source[comma+1:]
	const maxBytes = 4 << 20
	var reader io.Reader = strings.NewReader(body)
	if strings.HasSuffix(meta, ";base64") && !strings.Contains(body[:min(len(body), maxBytes*2)], "%") {
		reader = base64.NewDecoder(base64.StdEncoding, reader)
	} else {
		if len(body) > maxBytes {
			return 0, 0, false
		}
		body, err := url.PathUnescape(body)
		if err != nil {
			return 0, 0, false
		}
		reader = strings.NewReader(body)
		if strings.HasSuffix(meta, ";base64") {
			reader = base64.NewDecoder(base64.StdEncoding, reader)
		}
	}
	mediaType, _, _ := strings.Cut(meta, ";")
	if mediaType == "image/svg+xml" {
		return svg.IntrinsicSize(reader)
	}
	var format string
	switch mediaType {
	case "image/png":
		format = "png"
	case "image/jpeg":
		format = "jpeg"
	case "image/gif":
		format = "gif"
	case "image/webp":
		format = "webp"
	default:
		return 0, 0, false
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return 0, 0, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	config, _, err := rasterimage.Config(ctx, data, format)
	return float64(config.Width), float64(config.Height), err == nil && config.Width > 0 && config.Height > 0
}
