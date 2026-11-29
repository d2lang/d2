package d2svg

import (
	"context"
	"encoding/binary"
	"io"
)

// Read fixed canvas headers without linking raster decoders into D2.js.
// For other formats the browser fits the image using its own metadata,
// including orientation.
func rasterDataSize(_ context.Context, mediaType string, reader io.Reader) (float64, float64, bool) {
	switch mediaType {
	case "image/png":
		var header [24]byte
		if _, err := io.ReadFull(reader, header[:]); err != nil ||
			string(header[:8]) != "\x89PNG\r\n\x1a\n" || string(header[8:16]) != "\x00\x00\x00\x0dIHDR" {
			return 0, 0, false
		}
		width := binary.BigEndian.Uint32(header[16:20])
		height := binary.BigEndian.Uint32(header[20:24])
		return float64(width), float64(height), width > 0 && width <= 0x7fffffff && height > 0 && height <= 0x7fffffff
	case "image/gif":
		var header [10]byte
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return 0, 0, false
		}
		signature := string(header[:6])
		if signature != "GIF87a" && signature != "GIF89a" {
			return 0, 0, false
		}
		width := binary.LittleEndian.Uint16(header[6:8])
		height := binary.LittleEndian.Uint16(header[8:10])
		return float64(width), float64(height), width > 0 && height > 0
	default:
		return 0, 0, false
	}
}
