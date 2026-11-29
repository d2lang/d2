//go:build !wasm

package d2svg

import (
	"context"
	"io"

	"github.com/d2lang/d2/internal/rasterimage"
)

func rasterDataSize(ctx context.Context, mediaType string, reader io.Reader) (float64, float64, bool) {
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
	const maxBytes = 4 << 20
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
