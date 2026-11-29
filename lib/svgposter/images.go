package svgposter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const posterStyles = `<style>g[data-d2-still]{display:none}@media(prefers-reduced-motion:reduce){g[data-d2-moving]{display:none!important}g[data-d2-still]{display:inline!important}}</style>`

// Images gives embedded animated SVGs an independent still document, keeping
// paint-server IDs private to each asset. The optional original image ID moves
// to an enclosing group so fragment references select the active alternative.
func Images(ctx context.Context, doc []byte, maxOutput int64) ([]byte, error) {
	if !bytes.Contains(doc, []byte("data:image/svg+xml")) {
		return doc, nil
	}
	var out bytes.Buffer
	prev := 0
	decoder := xml.NewDecoder(bytes.NewReader(doc))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return doc, nil
		}
		image, ok := token.(xml.StartElement)
		if !ok || (image.Name.Space != "" && image.Name.Space != "http://www.w3.org/2000/svg") {
			continue
		}
		if image.Name.Local == "g" {
			for _, a := range image.Attr {
				if a.Name.Space == "" && (a.Name.Local == "data-d2-moving" || a.Name.Local == "data-d2-still") {
					if err := decoder.Skip(); err != nil {
						return doc, nil
					}
					break
				}
			}
		}
		if image.Name.Local != "image" {
			continue
		}
		end := int(decoder.InputOffset())
		tag := doc[at:end]
		if len(tag) < 2 || tag[len(tag)-2] != '/' {
			continue
		}
		var uri string
		for _, a := range image.Attr {
			if a.Name.Space != "" {
				continue
			}
			if a.Name.Local == "href" {
				uri = a.Value
			}
		}
		if !strings.HasPrefix(uri, "data:image/svg+xml") {
			continue
		}
		meta, body, ok := strings.Cut(uri, ",")
		if !ok {
			continue
		}
		var data []byte
		if strings.HasSuffix(meta, ";base64") {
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
		// Clone the generated image's presentation and geometry. Keep ID on
		// the group only, and replace just the href token for the poster.
		id, hasID := startAttribute(tag, "id")
		var group []byte
		if hasID {
			group = append([]byte("<g "), tag[id.start:id.end+1]...)
			group = append(group, '>')
			t := make([]byte, 0, len(tag))
			t = append(t, tag[:id.start]...)
			tag = append(t, tag[id.end+1:]...)
		}
		href, ok := startAttribute(tag, "href")
		if !ok {
			continue
		}
		const moving = `<g data-d2-moving="">`
		const still = `</g><g data-d2-still="">`
		const dataPrefix = "data:image/svg+xml;base64,"
		size := int64(len(tag)*2 + len("</g>") + len(moving) + len(still) + len(dataPrefix) - (href.end - href.value) + len(group) + base64.StdEncoding.EncodedLen(len(poster)))
		if hasID {
			size += 4
		}
		if prev == 0 {
			size += int64(len(posterStyles))
		}
		if int64(out.Len())+int64(at-prev)+size+int64(len(doc)-end) > maxOutput {
			return nil, fmt.Errorf("SVG with reduced-motion posters exceeds %d bytes", maxOutput)
		}
		out.Write(doc[prev:at])
		if prev == 0 {
			out.WriteString(posterStyles)
		}
		out.Write(group)
		out.WriteString(moving)
		out.Write(tag)
		out.WriteString(still)
		out.Write(tag[:href.value])
		out.WriteString(dataPrefix)
		out.Grow(base64.StdEncoding.EncodedLen(len(poster)))
		out.Write(base64.StdEncoding.AppendEncode(out.AvailableBuffer(), poster))
		out.Write(tag[href.end:])
		out.WriteString("</g>")
		if hasID {
			out.WriteString("</g>")
		}
		prev = end
	}
	if prev == 0 {
		return doc, nil
	}
	out.Write(doc[prev:])
	return out.Bytes(), nil
}
