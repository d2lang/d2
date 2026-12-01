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

	"github.com/d2lang/d2/internal/svg"
)

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xhtmlNamespace = "http://www.w3.org/1999/xhtml"
	xlinkNamespace = "http://www.w3.org/1999/xlink"

	posterStyles     = `<style>g[data-d2-still]{display:none}@media(prefers-reduced-motion:reduce){g[data-d2-moving]{display:none!important}g[data-d2-still]{display:inline!important}}</style>`
	htmlPosterStyles = `<style>img[data-d2-still]{display:none!important}@media(prefers-reduced-motion:reduce){img[data-d2-moving]{display:none!important}img[data-d2-still]{display:block!important}}</style>`
)

// Images gives embedded animated SVGs an independent still document, keeping
// paint-server IDs private to each asset. The optional original image ID moves
// to an enclosing group so fragment references select the active alternative.
func Images(ctx context.Context, doc []byte, maxOutput int64) ([]byte, error) {
	if !containsFoldASCII(doc, "image/svg") {
		return doc, nil
	}
	var out bytes.Buffer
	prev := 0
	htmlPosters := false
	styleAt := 0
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
		if !ok {
			continue
		}
		inSVG := image.Name.Space == "" || image.Name.Space == svgNamespace
		isHTMLImg := image.Name.Space == xhtmlNamespace && image.Name.Local == "img"
		if (inSVG && image.Name.Local == "g") || isHTMLImg {
			if hasPosterMarker(image.Attr) {
				if err := decoder.Skip(); err != nil {
					return doc, nil
				}
				continue
			}
			if inSVG {
				continue
			}
		}
		isSVGImage := inSVG && image.Name.Local == "image"
		if !isSVGImage && !isHTMLImg {
			continue
		}
		startEnd := int(decoder.InputOffset())
		if offset := bytes.IndexByte(doc[at:startEnd], '<'); offset < 0 {
			continue
		} else {
			at += offset
		}
		startTag := doc[at:startEnd]
		if len(startTag) < 2 || startTag[len(startTag)-1] != '>' {
			continue
		}
		closeLen := 1
		if startTag[len(startTag)-2] == '/' {
			closeLen = 2
		}

		const dataPrefix = "data:image/svg+xml;base64,"
		if isHTMLImg {
			src, ok := findHTMLImageSource(image, startTag)
			if !ok || src.span.end >= len(startTag)-closeLen {
				continue
			}
			data, ok := decodeSVGDataURI(src.uri)
			if !ok {
				continue
			}
			poster, err := Static(ctx, data)
			if err != nil {
				return nil, err
			}
			if poster == nil {
				continue
			}
			if err := decoder.Skip(); err != nil {
				return doc, nil
			}
			elemEnd := int(decoder.InputOffset())
			tail := doc[startEnd:elemEnd]
			openBody := startTag[:len(startTag)-closeLen]
			closeDelim := startTag[len(startTag)-closeLen:]
			encodedPosterLen := base64.StdEncoding.EncodedLen(len(poster))
			const movingAttr = ` data-d2-moving=""`
			const stillAttr = ` data-d2-still=""`
			size := int64(len(startTag))*2 + int64(len(tail))*2 + int64(len(movingAttr)) + int64(len(stillAttr)) +
				int64(len(dataPrefix)) - int64(src.span.end-src.span.value) + int64(encodedPosterLen)
			if prev == 0 {
				size += int64(len(posterStyles))
			}
			if int64(out.Len())+int64(at-prev)+size+int64(len(doc)-elemEnd)+int64(len(htmlPosterStyles)) > maxOutput {
				return nil, fmt.Errorf("SVG with reduced-motion posters exceeds %d bytes", maxOutput)
			}
			out.Write(doc[prev:at])
			if prev == 0 {
				styleAt = out.Len()
				out.WriteString(posterStyles)
			}
			out.Write(openBody)
			out.WriteString(movingAttr)
			out.Write(closeDelim)
			out.Write(tail)
			out.Write(openBody[:src.span.value])
			out.WriteString(dataPrefix)
			out.Grow(encodedPosterLen)
			out.Write(base64.StdEncoding.AppendEncode(out.AvailableBuffer(), poster))
			out.Write(openBody[src.span.end:])
			out.WriteString(stillAttr)
			out.Write(closeDelim)
			out.Write(tail)
			prev = elemEnd
			htmlPosters = true
			continue
		}

		hrefAttr, xlinkAttr := findSVGImageSources(image, startTag)
		var replBuf [2]attrReplacement
		repls := replBuf[:0]
		if hrefAttr.found {
			// Per SVG 2, href takes precedence over xlink:href.
			data, ok := decodeSVGDataURI(hrefAttr.uri)
			if !ok {
				continue
			}
			poster, err := Static(ctx, data)
			if err != nil {
				return nil, err
			}
			if poster == nil {
				continue
			}
			repls = append(repls, attrReplacement{span: hrefAttr.span, poster: poster})
			if xlinkAttr.found {
				if xlinkAttr.uri == hrefAttr.uri {
					repls = append(repls, attrReplacement{span: xlinkAttr.span, poster: poster})
				} else if xData, ok := decodeSVGDataURI(xlinkAttr.uri); ok {
					xPoster, err := Static(ctx, xData)
					if err != nil {
						return nil, err
					}
					if xPoster != nil {
						repls = append(repls, attrReplacement{span: xlinkAttr.span, poster: xPoster})
					}
				}
			}
		} else if xlinkAttr.found {
			data, ok := decodeSVGDataURI(xlinkAttr.uri)
			if !ok {
				continue
			}
			poster, err := Static(ctx, data)
			if err != nil {
				return nil, err
			}
			if poster == nil {
				continue
			}
			repls = append(repls, attrReplacement{span: xlinkAttr.span, poster: poster})
		} else {
			continue
		}
		if err := decoder.Skip(); err != nil {
			return doc, nil
		}
		elemEnd := int(decoder.InputOffset())
		tail := doc[startEnd:elemEnd]

		// Clone the generated image's presentation and geometry. Keep ID on
		// the group only, and replace just the source attribute token(s) for the poster.
		tag := startTag
		id, hasID := startAttribute(tag, "id")
		var group []byte
		if hasID {
			group = append([]byte("<g "), tag[id.start:id.end+1]...)
			group = append(group, '>')
			removed := id.end + 1 - id.start
			t := make([]byte, 0, len(tag)-removed)
			t = append(t, tag[:id.start]...)
			tag = append(t, tag[id.end+1:]...)
			for i := range repls {
				if id.start < repls[i].span.start {
					repls[i].span.start -= removed
					repls[i].span.value -= removed
					repls[i].span.end -= removed
				}
			}
		}
		if len(repls) == 2 && repls[1].span.value < repls[0].span.value {
			repls[0], repls[1] = repls[1], repls[0]
		}
		var stillDelta int64
		for _, r := range repls {
			stillDelta += int64(len(dataPrefix)) + int64(base64.StdEncoding.EncodedLen(len(r.poster))) - int64(r.span.end-r.span.value)
		}
		const moving = `<g data-d2-moving="">`
		const still = `</g><g data-d2-still="">`
		size := int64(len(tag))*2 + stillDelta + int64(len(tail))*2 + int64(len("</g>")) + int64(len(moving)) + int64(len(still)) + int64(len(group))
		if hasID {
			size += int64(len("</g>"))
		}
		if prev == 0 {
			size += int64(len(posterStyles))
		}
		if htmlPosters {
			size += int64(len(htmlPosterStyles))
		}
		if int64(out.Len())+int64(at-prev)+size+int64(len(doc)-elemEnd) > maxOutput {
			return nil, fmt.Errorf("SVG with reduced-motion posters exceeds %d bytes", maxOutput)
		}
		out.Write(doc[prev:at])
		if prev == 0 {
			styleAt = out.Len()
			out.WriteString(posterStyles)
		}
		out.Write(group)
		out.WriteString(moving)
		out.Write(tag)
		out.Write(tail)
		out.WriteString(still)
		pos := 0
		for _, r := range repls {
			out.Write(tag[pos:r.span.value])
			out.WriteString(dataPrefix)
			encodedLen := base64.StdEncoding.EncodedLen(len(r.poster))
			out.Grow(encodedLen)
			out.Write(base64.StdEncoding.AppendEncode(out.AvailableBuffer(), r.poster))
			pos = r.span.end
		}
		out.Write(tag[pos:])
		out.Write(tail)
		out.WriteString("</g>")
		if hasID {
			out.WriteString("</g>")
		}
		prev = elemEnd
	}
	if prev == 0 {
		return doc, nil
	}
	out.Write(doc[prev:])
	if htmlPosters {
		data := out.Bytes()
		withStyles := make([]byte, 0, len(data)+len(htmlPosterStyles))
		withStyles = append(withStyles, data[:styleAt]...)
		withStyles = append(withStyles, htmlPosterStyles...)
		return append(withStyles, data[styleAt:]...), nil
	}
	return out.Bytes(), nil
}

type imageAttr struct {
	uri   string
	span  attrSpan
	found bool
}

type attrReplacement struct {
	span   attrSpan
	poster []byte
}

func hasPosterMarker(attrs []xml.Attr) bool {
	for _, a := range attrs {
		if a.Name.Space == "" && (a.Name.Local == "data-d2-moving" || a.Name.Local == "data-d2-still") {
			return true
		}
	}
	return false
}

func findSVGImageSources(element xml.StartElement, startTag []byte) (href, xlink imageAttr) {
	if len(element.Attr) == 0 {
		return imageAttr{}, imageAttr{}
	}
	visitStartAttributes(startTag, func(i int, rawKey string, span attrSpan) bool {
		if i >= len(element.Attr) {
			return false
		}
		attr := element.Attr[i]
		if attr.Name.Local != "href" || !rawKeyMatches(rawKey, attr.Name) {
			return true
		}
		switch attr.Name.Space {
		case "":
			href = imageAttr{uri: attr.Value, span: span, found: true}
		case xlinkNamespace, "xlink":
			xlink = imageAttr{uri: attr.Value, span: span, found: true}
		}
		return true
	})
	return href, xlink
}

func findHTMLImageSource(element xml.StartElement, startTag []byte) (imageAttr, bool) {
	fitted := false
	srcIdx := -1
	for i, attr := range element.Attr {
		if attr.Name.Space != "" {
			continue
		}
		switch attr.Name.Local {
		case svg.FittedImageAttribute:
			fitted = true
		case "data-d2-moving", "data-d2-still":
			return imageAttr{}, false
		case "src":
			srcIdx = i
		}
	}
	if !fitted || srcIdx < 0 {
		return imageAttr{}, false
	}
	var src imageAttr
	visitStartAttributes(startTag, func(i int, rawKey string, span attrSpan) bool {
		if i != srcIdx {
			return true
		}
		if rawKeyMatches(rawKey, element.Attr[srcIdx].Name) {
			src = imageAttr{uri: element.Attr[srcIdx].Value, span: span, found: true}
		}
		return false
	})
	return src, src.found
}

func rawKeyMatches(rawKey string, name xml.Name) bool {
	prefix, local, hasPrefix := strings.Cut(rawKey, ":")
	if !hasPrefix {
		return name.Space == "" && rawKey == name.Local
	}
	if prefix == "" || local != name.Local {
		return false
	}
	if name.Space == "xlink" {
		return prefix == "xlink"
	}
	return name.Space != ""
}

// decodeSVGDataURI parses an RFC 2397 SVG data URI (case-insensitive scheme,
// MIME type and optional parameters / trailing ;base64 marker) and returns the
// decoded SVG bytes.
func decodeSVGDataURI(uri string) ([]byte, bool) {
	uri = trimSpaceASCII(uri)
	if len(uri) < len("data:") || !equalFoldASCII(uri[:len("data:")], "data:") {
		return nil, false
	}
	meta, body, ok := strings.Cut(uri[len("data:"):], ",")
	if !ok {
		return nil, false
	}
	mediaType, params, hasParams := strings.Cut(meta, ";")
	if !equalFoldASCII(trimSpaceASCII(mediaType), "image/svg+xml") {
		return nil, false
	}
	base64Encoded := false
	if hasParams {
		for {
			param, rest, more := strings.Cut(params, ";")
			trimmed := trimSpaceASCII(param)
			if equalFoldASCII(trimmed, "base64") {
				if more {
					return nil, false
				}
				base64Encoded = true
				break
			}
			if k, v, hasEq := strings.Cut(trimmed, "="); hasEq && equalFoldASCII(trimSpaceASCII(k), "charset") {
				v = strings.Trim(trimSpaceASCII(v), `"`)
				if !equalFoldASCII(v, "utf-8") && !equalFoldASCII(v, "utf8") &&
					!equalFoldASCII(v, "us-ascii") && !equalFoldASCII(v, "ascii") {
					return nil, false
				}
			}
			if !more {
				break
			}
			params = rest
		}
	}
	if base64Encoded {
		return decodeBase64DataPayload(body)
	}
	return lenientPercentDecode(body), true
}

// lenientPercentDecode implements WHATWG URL §1.3 percent-decoding: %XX is
// decoded only when both bytes are ASCII hex digits; literal % passes through.
func lenientPercentDecode(s string) []byte {
	if !strings.ContainsRune(s, '%') {
		return []byte(s)
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok1 := hexNibble(s[i+1]); ok1 {
				if lo, ok2 := hexNibble(s[i+2]); ok2 {
					out = append(out, hi<<4|lo)
					i += 3
					continue
				}
			}
		}
		out = append(out, s[i])
		i++
	}
	return out
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func decodeBase64DataPayload(body string) ([]byte, bool) {
	if strings.ContainsRune(body, '%') {
		unescaped, err := url.PathUnescape(body)
		if err != nil {
			return nil, false
		}
		body = unescaped
	}
	if strings.ContainsAny(body, " \t\r\n\f") {
		var cleaned strings.Builder
		cleaned.Grow(len(body))
		for i := 0; i < len(body); i++ {
			switch body[i] {
			case ' ', '\t', '\r', '\n', '\f':
			default:
				cleaned.WriteByte(body[i])
			}
		}
		body = cleaned.String()
	}
	encoding := base64.StdEncoding
	if len(body)%4 != 0 && !strings.HasSuffix(body, "=") {
		encoding = base64.RawStdEncoding
	}
	data, err := encoding.DecodeString(body)
	if err != nil {
		return nil, false
	}
	return data, true
}

func trimSpaceASCII(s string) string {
	return strings.Trim(s, " \t\r\n\f")
}

func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func containsFoldASCII(b []byte, lower string) bool {
	if len(lower) == 0 {
		return true
	}
	if len(b) < len(lower) {
		return false
	}
	first := lower[0]
	upper := first
	if first >= 'a' && first <= 'z' {
		upper = first - ('a' - 'A')
	}
	limit := len(b) - len(lower)
	for i := 0; i <= limit; i++ {
		if b[i] != first && b[i] != upper {
			continue
		}
		match := true
		for j := 1; j < len(lower); j++ {
			c := b[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
