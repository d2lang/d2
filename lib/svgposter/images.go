package svgposter

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"net/url"
	"strings"
)

const posterStyles = `<style>image[data-d2-still]{display:none}@media(prefers-reduced-motion:reduce){image[data-d2-moving]{display:none!important}image[data-d2-still]{display:inline!important}}</style>`

// Images adds a media-selected still image next to each embedded animated
// SVG. Each copy is its own SVG document, so paint-server IDs remain private.
func Images(ctx context.Context, doc []byte, maxOutput int64) ([]byte, error) {
	const prefix = `<image href="data:image/svg+xml`
	var out bytes.Buffer
	prev, scan := 0, 0
	for scan < len(doc) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at := bytes.Index(doc[scan:], []byte(prefix))
		if at < 0 {
			break
		}
		at += scan
		open := at + len(`<image href="`)
		end := bytes.IndexByte(doc[open:], '"')
		if end < 0 {
			break
		}
		end += open
		close := bytes.IndexByte(doc[end:], '>')
		if close < 0 {
			break
		}
		close += end + 1
		scan = close
		if close < 2 || doc[close-2] != '/' {
			continue
		}
		uri := html.UnescapeString(string(doc[open:end]))
		meta, body, ok := strings.Cut(uri, ",")
		if !ok {
			continue
		}
		var data []byte
		var err error
		if strings.HasSuffix(strings.ToLower(meta), ";base64") {
			data, err = base64.StdEncoding.DecodeString(body)
		} else {
			var s string
			s, err = url.PathUnescape(body)
			data = []byte(s)
		}
		if err != nil {
			continue
		}
		poster, err := Static(ctx, data)
		if err != nil {
			return nil, err
		}
		if poster == nil {
			continue
		}
		const still = `<image data-d2-still="" href="data:image/svg+xml;base64,`
		const moving = `<image data-d2-moving="" `
		length := int64(base64.StdEncoding.EncodedLen(len(poster))) + int64(len(still)+len(moving)+close-end+close-(at+len("<image ")))
		if prev == 0 {
			length += int64(len(posterStyles))
		}
		if int64(out.Len())+int64(at-prev)+length+int64(len(doc)-close) > maxOutput {
			return nil, fmt.Errorf("SVG with reduced-motion posters exceeds %d bytes", maxOutput)
		}
		out.Write(doc[prev:at])
		if prev == 0 {
			out.WriteString(posterStyles)
		}
		out.WriteString(moving)
		out.Write(doc[at+len("<image ") : close])
		out.WriteString(still)
		encoder := base64.NewEncoder(base64.StdEncoding, &out)
		_, _ = encoder.Write(poster)
		_ = encoder.Close()
		out.Write(doc[end:close])
		prev = close
	}
	if prev == 0 {
		return doc, nil
	}
	out.Write(doc[prev:])
	return out.Bytes(), nil
}
