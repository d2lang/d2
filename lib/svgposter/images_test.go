package svgposter

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/url"
	"strings"
	"testing"
)

func assertValidXML(t *testing.T, doc []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.Strict = true
	for {
		_, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, doc)
		}
	}
}

func assertImagesRoundTrip(t *testing.T, doc []byte) []byte {
	t.Helper()
	out, err := Images(t.Context(), doc, 1<<20)
	if err != nil {
		t.Fatalf("Images() error: %v", err)
	}
	assertValidXML(t, out)
	again, err := Images(t.Context(), out, 1<<20)
	if err != nil {
		t.Fatalf("second Images() error: %v", err)
	}
	if !bytes.Equal(again, out) {
		t.Fatalf("Images() is not idempotent:\nfirst:  %s\nsecond: %s", out, again)
	}
	// Exact maxOutput boundary check: len(out) must succeed, len(out)-1 must fail.
	if exact, err := Images(t.Context(), doc, int64(len(out))); err != nil || !bytes.Equal(exact, out) {
		t.Fatalf("Images() at exact maxOutput=%d failed: err=%v", len(out), err)
	}
	if _, err := Images(t.Context(), doc, int64(len(out)-1)); err == nil {
		t.Fatalf("Images() at maxOutput=%d should have failed", len(out)-1)
	}
	return out
}

func TestImagesXLinkHref(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><circle r="3" opacity="0"><animate attributeName="opacity" to="1" dur="1s" fill="freeze"/></circle></svg>`
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil || poster == nil {
		t.Fatalf("Static() = %s, %v", poster, err)
	}
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))
	wantPosterURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(poster)

	tests := []struct {
		name     string
		doc      string
		wantAttr string
		hasID    bool
	}{
		{
			name:     "declared xlink namespace",
			doc:      `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uri + `" width="20" height="20"/></svg>`,
			wantAttr: `xlink:href="` + wantPosterURI + `"`,
		},
		{
			name:     "unbound xlink prefix",
			doc:      `<svg xmlns="http://www.w3.org/2000/svg"><image xlink:href="` + uri + `" width="20" height="20"/></svg>`,
			wantAttr: `xlink:href="` + wantPosterURI + `"`,
		},
		{
			name:     "custom prefix bound to xlink namespace",
			doc:      `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xl="http://www.w3.org/1999/xlink"><image xl:href="` + uri + `" width="20" height="20"/></svg>`,
			wantAttr: `xl:href="` + wantPosterURI + `"`,
		},
		{
			name:     "xlink namespace and id on image element itself",
			doc:      `<svg xmlns="http://www.w3.org/2000/svg"><image xmlns:xlink="http://www.w3.org/1999/xlink" id="badge" xlink:href="` + uri + `"/></svg>`,
			wantAttr: `xlink:href="` + wantPosterURI + `"`,
			hasID:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := assertImagesRoundTrip(t, []byte(tc.doc))
			if !bytes.Contains(out, []byte(`<g data-d2-moving="">`)) || !bytes.Contains(out, []byte(`<g data-d2-still="">`)) {
				t.Fatalf("missing moving/still groups: %s", out)
			}
			if !bytes.Contains(out, []byte(uri)) {
				t.Fatalf("missing original URI: %s", out)
			}
			if !bytes.Contains(out, []byte(tc.wantAttr)) {
				t.Fatalf("missing still attribute %q in: %s", tc.wantAttr, out)
			}
			if tc.hasID {
				if bytes.Count(out, []byte(`id="badge"`)) != 1 || !bytes.Contains(out, []byte(`<g id="badge"><g data-d2-moving="">`)) {
					t.Fatalf("id not moved cleanly to enclosing group: %s", out)
				}
			}
		})
	}

	// Non-xlink namespace prefixes (including contrived xmlns:foo="xlink") must be left untouched.
	for _, untouched := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://example.com/other"><image xlink:href="` + uri + `"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:foo="http://example.com/foo"><image foo:href="` + uri + `"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:foo="xlink"><image foo:href="` + uri + `"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><image foo:href="` + uri + `"/></svg>`,
	} {
		out, err := Images(t.Context(), []byte(untouched), 1<<20)
		if err != nil {
			t.Fatalf("Images() error: %v", err)
		}
		if !bytes.Equal(out, []byte(untouched)) {
			t.Fatalf("non-xlink attribute should be untouched:\ngot:  %s\nwant: %s", out, untouched)
		}
	}

	// Real unbound xlink:href still works alongside contrived xmlns:foo="xlink" foo:href.
	t.Run("real xlink:href alongside contrived foo:href", func(t *testing.T) {
		doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:foo="xlink"><image xlink:href="` + uri + `" foo:href="` + uri + `"/></svg>`)
		out := assertImagesRoundTrip(t, doc)
		if !bytes.Contains(out, []byte(`<g data-d2-still=""><image xlink:href="`+wantPosterURI+`" foo:href="`+uri+`"/></g>`)) {
			t.Fatalf("unexpected still output:\n%s", out)
		}
	})
}

func TestImagesNonSelfClosing(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><rect opacity="0"><set attributeName="opacity" to="1"/></rect></svg>`
	const staticIcon = `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="blue"/></svg>`
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil || poster == nil {
		t.Fatalf("Static() = %s, %v", poster, err)
	}
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))
	staticURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(staticIcon))
	wantPosterURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(poster)

	tests := []struct {
		name      string
		doc       string
		wantParts []string
	}{
		{
			name: "empty non-self-closing href",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg"><image href="` + uri + `" width="10"></image></svg>`,
			wantParts: []string{
				`<g data-d2-moving=""><image href="` + uri + `" width="10"></image></g>`,
				`<g data-d2-still=""><image href="` + wantPosterURI + `" width="10"></image></g>`,
			},
		},
		{
			name: "xlink:href with title child",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uri + `"><title>Icon</title></image></svg>`,
			wantParts: []string{
				`<g data-d2-moving=""><image xlink:href="` + uri + `"><title>Icon</title></image></g>`,
				`<g data-d2-still=""><image xlink:href="` + wantPosterURI + `"><title>Icon</title></image></g>`,
			},
		},
		{
			name: "non-self-closing with id and multiple children",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image id="hero" xlink:href="` + uri + `"><title>Hero</title><desc>Spinning</desc></image></svg>`,
			wantParts: []string{
				`<g id="hero"><g data-d2-moving="">`,
				`<title>Hero</title><desc>Spinning</desc></image></g><g data-d2-still="">`,
				`xlink:href="` + wantPosterURI + `"><title>Hero</title><desc>Spinning</desc></image></g></g>`,
			},
		},
		{
			name: "static non-self-closing followed by two animated non-self-closing",
			doc: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
				`<image href="` + staticURI + `"><title>Static</title></image>` +
				`<image href="` + uri + `"></image>` +
				`<image xlink:href="` + uri + `"><title>Second</title></image></svg>`,
			wantParts: []string{
				`<image href="` + staticURI + `"><title>Static</title></image>`,
				`<g data-d2-still=""><image href="` + wantPosterURI + `"></image></g>`,
				`<g data-d2-still=""><image xlink:href="` + wantPosterURI + `"><title>Second</title></image></g>`,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := assertImagesRoundTrip(t, []byte(tc.doc))
			for _, part := range tc.wantParts {
				if !bytes.Contains(out, []byte(part)) {
					t.Fatalf("output missing %q:\n%s", part, out)
				}
			}
		})
	}

	// Unclosed <image> (malformed XML) must be returned untouched without error,
	// including when an earlier valid animated <image> already advanced prev > 0.
	for _, raw := range []string{
		`<svg><image href="` + uri + `"></svg>`,
		`<svg><image href="` + uri + `"/><image href="` + uri + `"></svg>`,
		`<svg><image href="` + uri + `"/><image href="` + uri + `">`,
	} {
		malformed := []byte(raw)
		out, err := Images(t.Context(), malformed, 1<<20)
		if err != nil {
			t.Fatalf("unexpected error on malformed XML %q: %v", raw, err)
		}
		if !bytes.Equal(out, malformed) {
			t.Fatalf("malformed XML should be returned untouched:\ngot:  %s\nwant: %s", out, malformed)
		}
	}
}

func TestImagesDataURIVariants(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><circle r="4" opacity="0"><animate attributeName="opacity" to="1" dur="1s" fill="freeze"/></circle></svg>`
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil || poster == nil {
		t.Fatalf("Static() = %s, %v", poster, err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(icon))
	rawB64 := base64.RawStdEncoding.EncodeToString([]byte(icon))
	wantPosterURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(poster)
	urlEncoded := url.PathEscape(icon)
	xmlEscaped := strings.NewReplacer("<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(icon)

	matchingURIs := []struct {
		name string
		uri  string
	}{
		{
			name: "uppercase scheme, mime and base64",
			uri:  "DATA:IMAGE/SVG+XML;BASE64," + b64,
		},
		{
			name: "mixed-case mime and base64",
			uri:  "Data:Image/Svg+Xml;Base64," + b64,
		},
		{
			name: "charset utf-8 before base64",
			uri:  "data:image/svg+xml;charset=utf-8;base64," + b64,
		},
		{
			name: "uppercase charset before base64",
			uri:  "DATA:IMAGE/SVG+XML;CHARSET=UTF-8;BASE64," + b64,
		},
		{
			name: "quoted utf-8 charset before base64",
			uri:  `data:image/svg+xml;charset=&quot;utf-8&quot;;base64,` + b64,
		},
		{
			name: "whitespace around media type and parameters",
			uri:  " data: image/svg+xml ; charset=utf-8 ; BASE64 ," + b64 + " ",
		},
		{
			name: "url-encoded uppercase mime",
			uri:  "data:IMAGE/SVG+XML," + urlEncoded,
		},
		{
			name: "url-encoded with charset parameter",
			uri:  "DATA:IMAGE/SVG+XML;CHARSET=UTF-8," + urlEncoded,
		},
		{
			name: "base64 with whitespace and newlines",
			uri:  "data:image/svg+xml;base64," + b64[:12] + " \n\t " + b64[12:],
		},
		{
			name: "percent-encoded base64 padding",
			uri:  "data:image/svg+xml;base64," + strings.ReplaceAll(b64, "=", "%3D"),
		},
		{
			name: "unpadded base64",
			uri:  "data:image/svg+xml;base64," + rawB64,
		},
		{
			name: "xml character entity in mime type",
			uri:  "data:image/svg&#43;xml;base64," + b64,
		},
		{
			name: "xml-escaped inline svg body",
			uri:  "data:image/svg+xml," + xmlEscaped,
		},
	}

	for _, tc := range matchingURIs {
		t.Run(tc.name, func(t *testing.T) {
			doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><image href="` + tc.uri + `"/></svg>`)
			out := assertImagesRoundTrip(t, doc)
			if !bytes.Contains(out, []byte(`<g data-d2-moving=""><image href="`+tc.uri+`"/></g>`)) {
				t.Fatalf("moving group did not preserve original URI verbatim:\n%s", out)
			}
			if !bytes.Contains(out, []byte(`<g data-d2-still=""><image href="`+wantPosterURI+`"/></g>`)) {
				t.Fatalf("still group missing poster URI:\n%s", out)
			}
		})
	}

	nonMatchingURIs := []struct {
		name string
		uri  string
	}{
		{
			name: "suffix on subtype with base64",
			uri:  "data:image/svg+xml-other;base64," + b64,
		},
		{
			name: "suffix on subtype url-encoded",
			uri:  "data:image/svg+xml-other," + urlEncoded,
		},
		{
			name: "plus suffix on subtype",
			uri:  "data:image/svg+xml+foo;base64," + b64,
		},
		{
			name: "base64 not last parameter",
			uri:  "data:image/svg+xml;base64;charset=utf-8," + b64,
		},
		{
			name: "base64 followed by trailing semicolon",
			uri:  "data:image/svg+xml;base64;," + b64,
		},
		{
			name: "missing comma",
			uri:  "data:image/svg+xml;base64" + b64,
		},
		{
			name: "different mime type",
			uri:  "data:image/png;base64," + b64,
		},
		{
			name: "non-ascii unicode fold trap",
			uri:  "data:image/\u017fvg+xml;base64," + b64,
		},
		{
			name: "unsupported charset parameter",
			uri:  "data:image/svg+xml;charset=iso-8859-1;base64," + b64,
		},
	}

	for _, tc := range nonMatchingURIs {
		t.Run("untouched_"+tc.name, func(t *testing.T) {
			doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><image href="` + tc.uri + `"/></svg>`)
			out, err := Images(t.Context(), doc, 1<<20)
			if err != nil {
				t.Fatalf("Images() error: %v", err)
			}
			if !bytes.Equal(out, doc) {
				t.Fatalf("non-matching URI %q should be left untouched:\ngot:  %s\nwant: %s", tc.uri, out, doc)
			}
		})
	}

	// WHATWG URL §1.3 lenient percent-decoding: unescaped '%' in CSS keyframes
	// (0%, 100%) and SVG attributes (width="100%", offset="50%") must pass through.
	t.Run("lenient percent-decoding with CSS keyframes and percentage lengths", func(t *testing.T) {
		const cssIcon = `<svg xmlns="http://www.w3.org/2000/svg" width="100%"><defs><linearGradient id="g"><stop offset="50%" stop-color="red"/></linearGradient></defs><style>@keyframes pulse { 0% { opacity: 0; } 100% { opacity: 1; } }</style><rect width="100%" height="100%" fill="url(#g)" style="animation:pulse 1s infinite"/></svg>`
		cssPoster, err := Static(t.Context(), []byte(cssIcon))
		if err != nil || cssPoster == nil {
			t.Fatalf("Static(cssIcon) = %s, %v", cssPoster, err)
		}
		wantCSSPosterURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(cssPoster)

		xmlEscapedCSS := strings.NewReplacer("<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(cssIcon)
		mixedPercentCSS := strings.NewReplacer("<", "%3C", ">", "%3E", `"`, "%22").Replace(cssIcon)

		for _, tc := range []struct {
			name string
			uri  string
		}{
			{name: "xml-escaped inline svg with raw percents", uri: "data:image/svg+xml," + xmlEscapedCSS},
			{name: "mixed percent escapes and raw percents", uri: "data:IMAGE/SVG+XML;charset=utf-8," + mixedPercentCSS},
		} {
			t.Run(tc.name, func(t *testing.T) {
				doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><image href="` + tc.uri + `"/></svg>`)
				out := assertImagesRoundTrip(t, doc)
				if !bytes.Contains(out, []byte(`<g data-d2-still=""><image href="`+wantCSSPosterURI+`"/></g>`)) {
					t.Fatalf("still group missing CSS poster URI:\n%s", out)
				}
			})
		}
	})
}

func TestImagesHTMLImgVariants(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><rect opacity="0"><set attributeName="opacity" to="1"/></rect></svg>`
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil || poster == nil {
		t.Fatalf("Static() = %s, %v", poster, err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(icon))
	wantPosterURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(poster)

	tests := []struct {
		name      string
		doc       string
		wantParts []string
	}{
		{
			name: "self-closing uppercase data URI",
			doc: `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject width="40" height="20">` +
				`<img data-d2-image-fit="" src="data:IMAGE/SVG+XML;base64,` + b64 + `" xmlns="http://www.w3.org/1999/xhtml" alt=""/>` +
				`</foreignObject></svg>`,
			wantParts: []string{
				htmlPosterStyles,
				`<img data-d2-image-fit="" src="data:IMAGE/SVG+XML;base64,` + b64 + `" xmlns="http://www.w3.org/1999/xhtml" alt="" data-d2-moving=""/>`,
				`<img data-d2-image-fit="" src="` + wantPosterURI + `" xmlns="http://www.w3.org/1999/xhtml" alt="" data-d2-still=""/>`,
			},
		},
		{
			name: "non-self-closing img element",
			doc: `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject width="40" height="20">` +
				`<img data-d2-image-fit="" xmlns="http://www.w3.org/1999/xhtml" src="DATA:IMAGE/SVG+XML;CHARSET=UTF-8;BASE64,` + b64 + `"></img>` +
				`</foreignObject></svg>`,
			wantParts: []string{
				htmlPosterStyles,
				`<img data-d2-image-fit="" xmlns="http://www.w3.org/1999/xhtml" src="DATA:IMAGE/SVG+XML;CHARSET=UTF-8;BASE64,` + b64 + `" data-d2-moving=""></img>`,
				`<img data-d2-image-fit="" xmlns="http://www.w3.org/1999/xhtml" src="` + wantPosterURI + `" data-d2-still=""></img>`,
			},
		},
		{
			name: "single-quoted url-encoded img",
			doc: `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject width="40" height="20">` +
				`<img data-d2-image-fit='' xmlns='http://www.w3.org/1999/xhtml' src='data:IMAGE/SVG+XML,` + url.PathEscape(icon) + `'/>` +
				`</foreignObject></svg>`,
			wantParts: []string{
				htmlPosterStyles,
				`src='` + wantPosterURI + `' data-d2-still=""/>`,
			},
		},
		{
			name: "mixed svg image and html img",
			doc: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
				`<image xlink:href="DATA:IMAGE/SVG+XML;BASE64,` + b64 + `"></image>` +
				`<foreignObject width="40" height="20"><img data-d2-image-fit="" xmlns="http://www.w3.org/1999/xhtml" src="data:IMAGE/SVG+XML;base64,` + b64 + `"></img></foreignObject>` +
				`<image href="data:image/svg+xml;charset=utf-8;base64,` + b64 + `"/>` +
				`</svg>`,
			wantParts: []string{
				htmlPosterStyles,
				posterStyles,
				`<g data-d2-still=""><image xlink:href="` + wantPosterURI + `"></image></g>`,
				`src="` + wantPosterURI + `" data-d2-still=""></img>`,
				`<g data-d2-still=""><image href="` + wantPosterURI + `"/></g>`,
			},
		},
		{
			name: "non-self-closing img with nested image descendant stays idempotent",
			doc: `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject width="40" height="20">` +
				`<img data-d2-image-fit="" xmlns="http://www.w3.org/1999/xhtml" src="data:IMAGE/SVG+XML;base64,` + b64 + `">` +
				`<svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/svg+xml;base64,` + b64 + `"/></svg></img>` +
				`</foreignObject></svg>`,
			wantParts: []string{
				htmlPosterStyles,
				`data-d2-moving=""><svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/svg+xml;base64,` + b64 + `"/></svg></img>`,
				`src="` + wantPosterURI + `" data-d2-still=""><svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/svg+xml;base64,` + b64 + `"/></svg></img>`,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := assertImagesRoundTrip(t, []byte(tc.doc))
			for _, part := range tc.wantParts {
				if !bytes.Contains(out, []byte(part)) {
					t.Fatalf("output missing %q:\n%s", part, out)
				}
			}
		})
	}

	// Unfitted HTML <img> (without data-d2-image-fit) remains untouched.
	unfitted := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><img xmlns="http://www.w3.org/1999/xhtml" src="data:IMAGE/SVG+XML;base64,` + b64 + `"/></foreignObject></svg>`)
	out, err := Images(t.Context(), unfitted, 1<<20)
	if err != nil {
		t.Fatalf("Images() error: %v", err)
	}
	if !bytes.Equal(out, unfitted) {
		t.Fatalf("unfitted <img> should stay untouched: %s", out)
	}
}

func TestImagesSingleQuotesAndHrefPrecedence(t *testing.T) {
	const iconA = `<svg xmlns="http://www.w3.org/2000/svg"><rect id="a" opacity="0"><set attributeName="opacity" to="1"/></rect></svg>`
	const iconB = `<svg xmlns="http://www.w3.org/2000/svg"><circle id="b" opacity="0"><animate attributeName="opacity" to="1" dur="1s" fill="freeze"/></circle></svg>`
	const staticIcon = `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="green"/></svg>`
	posterA, err := Static(t.Context(), []byte(iconA))
	if err != nil || posterA == nil {
		t.Fatalf("Static(iconA) = %s, %v", posterA, err)
	}
	posterB, err := Static(t.Context(), []byte(iconB))
	if err != nil || posterB == nil {
		t.Fatalf("Static(iconB) = %s, %v", posterB, err)
	}
	uriA := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(iconA))
	uriB := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(iconB))
	staticURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(staticIcon))
	wantPosterA := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(posterA)
	wantPosterB := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(posterB)

	t.Run("single-quoted attributes with id and spaces around equals", func(t *testing.T) {
		doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image id = 'badge' xlink:href = 'DATA:IMAGE/SVG+XML;BASE64,` + base64.StdEncoding.EncodeToString([]byte(iconA)) + `'></image></svg>`)
		out := assertImagesRoundTrip(t, doc)
		if !bytes.Contains(out, []byte(`<g id = 'badge'><g data-d2-moving="">`)) {
			t.Fatalf("missing single-quoted group ID: %s", out)
		}
		if !bytes.Contains(out, []byte(`xlink:href = '`+wantPosterA+`'></image></g>`)) {
			t.Fatalf("missing single-quoted poster attribute: %s", out)
		}
	})

	t.Run("single-quoted url-encoded svg containing double quotes", func(t *testing.T) {
		// Inside single quotes, literal '"' characters are valid XML.
		inline := strings.NewReplacer("<", "%3C", ">", "%3E").Replace(iconA)
		doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><image href='data:IMAGE/SVG+XML,` + inline + `'/></svg>`)
		out := assertImagesRoundTrip(t, doc)
		if !bytes.Contains(out, []byte(`<g data-d2-still=""><image href='`+wantPosterA+`'/></g>`)) {
			t.Fatalf("missing poster for single-quoted inline URI: %s", out)
		}
	})

	t.Run("dual href and xlink:href with same animated URI rewrites both in both orders", func(t *testing.T) {
		cases := []struct {
			name      string
			doc       string
			wantStill string
			wantGroup string
		}{
			{
				name:      "href before xlink:href",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image href="` + uriA + `" xlink:href="` + uriA + `"/></svg>`,
				wantStill: `<g data-d2-still=""><image href="` + wantPosterA + `" xlink:href="` + wantPosterA + `"/></g>`,
			},
			{
				name:      "xlink:href before href",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uriA + `" href="` + uriA + `"/></svg>`,
				wantStill: `<g data-d2-still=""><image xlink:href="` + wantPosterA + `" href="` + wantPosterA + `"/></g>`,
			},
			{
				name:      "id before both with children",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image id="dual" href="` + uriA + `" xlink:href="` + uriA + `"><title>Dual</title></image></svg>`,
				wantGroup: `<g id="dual"><g data-d2-moving="">`,
				wantStill: `<g data-d2-still=""><image  href="` + wantPosterA + `" xlink:href="` + wantPosterA + `"><title>Dual</title></image></g></g>`,
			},
			{
				name:      "id between xlink:href and href",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uriA + `" id="mid" href="` + uriA + `"/></svg>`,
				wantGroup: `<g id="mid"><g data-d2-moving="">`,
				wantStill: `<g data-d2-still=""><image xlink:href="` + wantPosterA + `"  href="` + wantPosterA + `"/></g></g>`,
			},
			{
				name:      "id after both",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image href="` + uriA + `" xlink:href="` + uriA + `" id="tail"/></svg>`,
				wantGroup: `<g id="tail"><g data-d2-moving="">`,
				wantStill: `<g data-d2-still=""><image href="` + wantPosterA + `" xlink:href="` + wantPosterA + `" /></g></g>`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out := assertImagesRoundTrip(t, []byte(tc.doc))
				if tc.wantGroup != "" && !bytes.Contains(out, []byte(tc.wantGroup)) {
					t.Fatalf("missing enclosing group %q:\n%s", tc.wantGroup, out)
				}
				if !bytes.Contains(out, []byte(tc.wantStill)) {
					t.Fatalf("missing still output %q:\n%s", tc.wantStill, out)
				}
			})
		}
	})

	t.Run("dual href and xlink:href with different animated URIs rewrites each to its poster", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			doc       string
			wantStill string
		}{
			{
				name:      "xlink:href before href",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uriA + `" href="` + uriB + `"/></svg>`,
				wantStill: `<g data-d2-still=""><image xlink:href="` + wantPosterA + `" href="` + wantPosterB + `"/></g>`,
			},
			{
				name:      "href before xlink:href",
				doc:       `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image href="` + uriB + `" xlink:href="` + uriA + `"/></svg>`,
				wantStill: `<g data-d2-still=""><image href="` + wantPosterB + `" xlink:href="` + wantPosterA + `"/></g>`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				out := assertImagesRoundTrip(t, []byte(tc.doc))
				if !bytes.Contains(out, []byte(tc.wantStill)) {
					t.Fatalf("expected both animated attributes rewritten:\nwant: %s\ngot:  %s", tc.wantStill, out)
				}
			})
		}
	})

	t.Run("href animated with static xlink:href fallback leaves xlink:href untouched", func(t *testing.T) {
		for _, fallback := range []string{"https://example.com/fallback.png", staticURI} {
			doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image href="` + uriB + `" xlink:href="` + fallback + `"/></svg>`)
			out := assertImagesRoundTrip(t, doc)
			if !bytes.Contains(out, []byte(`<g data-d2-still=""><image href="`+wantPosterB+`" xlink:href="`+fallback+`"/></g>`)) {
				t.Fatalf("unexpected still output for fallback %q:\n%s", fallback, out)
			}
		}
	})

	t.Run("non-svg or static href takes precedence over animated xlink:href", func(t *testing.T) {
		for _, hrefVal := range []string{"https://example.com/static.png", "data:image/png;base64,AAAA", "", staticURI} {
			doc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="` + uriA + `" href="` + hrefVal + `"/></svg>`)
			out, err := Images(t.Context(), doc, 1<<20)
			if err != nil {
				t.Fatalf("Images() error: %v", err)
			}
			if !bytes.Equal(out, doc) {
				t.Fatalf("non-SVG/static href=%q should override animated xlink:href:\ngot:  %s\nwant: %s", hrefVal, out, doc)
			}
		}
	})
}
