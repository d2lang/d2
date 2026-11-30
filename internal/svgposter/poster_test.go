package svgposter

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func TestImagesCarryIndependentMotionAndStillAssets(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><defs><path id="route" d="M0 0L3 3"/></defs><circle r="3" opacity="0"><animate attributeName="opacity" to="1" dur="1s" fill="freeze"/><animateMotion dur="1s"><mpath href="#route"/></animateMotion></circle></svg>`
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))
	const geometry = `" x="5" width="40" height="20"/>`
	document := []byte(`<svg><image href="` + uri + geometry + `</svg>`)
	out, err := Images(t.Context(), document, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(poster, []byte("<animate")) || !bytes.Contains(poster, []byte(`opacity="1"`)) || !bytes.Contains(poster, []byte(`id="route"`)) {
		t.Fatalf("poster %s", poster)
	}
	if bytes.Count(out, []byte(geometry)) != 2 || !bytes.Contains(out, []byte(uri)) || !bytes.Contains(out, []byte(base64.StdEncoding.EncodeToString(poster))) {
		t.Fatal("missing authored art, its poster or geometry")
	}
	again, err := Images(t.Context(), out, 1<<20)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatal("duplicated poster on repeated bundling")
	}
	if _, err := Images(t.Context(), document, int64(len(out)-1)); err == nil {
		t.Fatal("poster ignored output limit")
	}
}

func TestStaticLeavesEventDrivenRevealsAtTheirBase(t *testing.T) {
	s := `<svg><rect opacity="0"><set attributeName="opacity" to="1" begin="click"/></rect><style>@keyframes pulse{to{opacity:1}}</style></svg>`
	got, err := Static(t.Context(), []byte(s))
	if err != nil || strings.Contains(string(got), "opacity:1;") || !strings.Contains(string(got), "animation:none!important") {
		t.Fatalf("%s %v", got, err)
	}
}

func TestPosterRetainsStylesAndImageFragmentIDs(t *testing.T) {
	for _, style := range []string{`style=""`, `style='fill:red'`} {
		src := `<svg><rect ` + style + ` opacity="0"><set attributeName="opacity" to="1"/></rect></svg>`
		raw, err := Static(t.Context(), []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		tokens := xml.NewDecoder(bytes.NewReader(raw))
		for {
			token, err := tokens.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			tag, ok := token.(xml.StartElement)
			if !ok || tag.Name.Local != "rect" {
				continue
			}
			if len(tag.Attr) != 2 || tag.Attr[1].Value != "1" {
				t.Fatalf("duplicate style or missing reveal: %s", raw)
			}
		}
		uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(src))
		for _, img := range []string{`<image id="badge" href="` + uri + `"/>`, `<image href="` + uri + `" id="badge"/>`} {
			out, err := Images(t.Context(), []byte(`<svg>`+img+`<use href="#badge"/></svg>`), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Count(out, []byte(`id="badge"`)) != 1 || !bytes.Contains(out, []byte(`<g id="badge"><g data-d2-moving`)) {
				t.Fatalf("broken ID: %s", out)
			}
		}
	}
	if out, err := Static(t.Context(), []byte(`<svg style="animation:pulse 1s"/>`)); err != nil || out != nil {
		t.Fatalf("empty root %s, %v", out, err)
	}
}

func TestStaticDisablesImportantCSSAnimationsAndPreservesPaint(t *testing.T) {
	src := `<svg><style><![CDATA[/* @keyframes comment */ @media (min-width: 0px) { @KEYFRAMES bounce {from{opacity:1}to{opacity:0}} } .badge[data-name='@keyframes'] { fill:red; animation:bounce 1s infinite !important }]]></style><rect class="badge" style="animation:bounce 1s infinite!important"/></svg>`
	poster, err := Static(t.Context(), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(bytes.NewReader(poster))
	var styles strings.Builder
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if content, ok := tok.(xml.CharData); ok {
			styles.Write(content)
		}
	}
	s := styles.String()
	if !strings.Contains(s, "@d2-static-KEYFRAMES bounce") || !strings.Contains(s, "/* @keyframes comment */") || !strings.Contains(s, `.badge[data-name='@keyframes'] { fill:red`) {
		t.Fatalf("incorrect still stylesheet: %s", s)
	}
}

func TestImagesKeepAuthorDisplayOnEachImage(t *testing.T) {
	const asset = `<svg><rect><animate attributeName="opacity" values="1;0;1" dur="1s"/></rect></svg>`
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(asset))
	for _, display := range []string{"block", "none"} {
		style := `style="display:` + display + `"`
		out, err := Images(t.Context(), []byte(`<svg><image `+style+` href="`+uri+`"/></svg>`), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte(`<g data-d2-moving=""><image `+style)) || !bytes.Contains(out, []byte(`<g data-d2-still=""><image `+style)) {
			t.Fatalf("authored display must stay on the image inside each media-controlled group: %s", out)
		}
	}
}

func TestRevealSMILValuesTrailingSemicolons(t *testing.T) {
	tests := []struct {
		name      string
		element   string
		attribute string
		base      string
		attrs     map[string]string
		want      string
		wantOK    bool
	}{
		{
			name:      "opacity trailing semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;", "fill": "freeze"},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "opacity spaced trailing semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0; 1 ; ", "fill": "freeze"},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "opacity multi-step trailing semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;0.25;0.75;", "fill": "freeze"},
			want:      "0.75",
			wantOK:    true,
		},
		{
			name:      "opacity single value trailing semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "1;", "fill": "freeze"},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "opacity multiple trailing semicolons and tabs/newlines",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;\t1\n;\r ; ", "fill": "freeze"},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "opacity whitespace around attributes and base",
			element:   "animate",
			attribute: "opacity",
			base:      " 0 ",
			attrs:     map[string]string{"values": " 0 ; 1 ; ", "fill": " freeze ", "begin": " 0s "},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "visibility hidden to visible trailing semicolon",
			element:   "animate",
			attribute: "visibility",
			base:      "hidden",
			attrs:     map[string]string{"values": "hidden;visible;", "fill": "freeze"},
			want:      "visible",
			wantOK:    true,
		},
		{
			name:      "visibility collapse to visible spaced trailing semicolon",
			element:   "animate",
			attribute: "visibility",
			base:      "collapse",
			attrs:     map[string]string{"values": "collapse; visible ; ", "fill": "freeze"},
			want:      "visible",
			wantOK:    true,
		},
		{
			name:      "display none to inline trailing semicolon",
			element:   "animate",
			attribute: "display",
			base:      "none",
			attrs:     map[string]string{"values": "none;inline;", "fill": "freeze"},
			want:      "inline",
			wantOK:    true,
		},
		{
			name:      "display none to block spaced trailing semicolon",
			element:   "animate",
			attribute: "display",
			base:      "none",
			attrs:     map[string]string{"values": "none; block ; ", "fill": "freeze"},
			want:      "block",
			wantOK:    true,
		},
		{
			name:      "values overrides to when revealing",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;", "to": "0", "fill": "freeze"},
			want:      "1",
			wantOK:    true,
		},
		{
			name:      "values overrides to when ending hidden",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;0;", "to": "1", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "opacity ending invisible with trailing semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "1;0;", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "degenerate single semicolon",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": ";", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "degenerate multiple semicolons",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": ";;;", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "degenerate spaced semicolons",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": " ; ; ", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "degenerate empty values",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "degenerate semicolon overrides to",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": ";", "to": "1", "fill": "freeze"},
			wantOK:    false,
		},
		{
			name:      "indefinite repeatCount with whitespace still rejected",
			element:   "animate",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;", "fill": "freeze", "repeatCount": " indefinite "},
			wantOK:    false,
		},
		{
			name:      "set ignores values attribute",
			element:   "set",
			attribute: "opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;"},
			wantOK:    false,
		},
		{
			name:      "unsupported attribute returns false",
			element:   "animate",
			attribute: "fill-opacity",
			base:      "0",
			attrs:     map[string]string{"values": "0;1;", "fill": "freeze"},
			wantOK:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Reveal(tc.element, tc.attribute, tc.base, func(k string) string {
				return tc.attrs[k]
			})
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("Reveal(%q, %q, %q, %v) = (%q, %v); want (%q, %v)",
					tc.element, tc.attribute, tc.base, tc.attrs, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestStaticRevealsSMILValuesWithTrailingSemicolon(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		wantAttr string
	}{
		{
			name:     "opacity trailing semicolon",
			src:      `<svg><rect opacity="0"><animate attributeName="opacity" values="0;1;" fill="freeze"/></rect></svg>`,
			wantAttr: `opacity="1"`,
		},
		{
			name:     "opacity spaced trailing semicolon",
			src:      `<svg><rect opacity="0"><animate attributeName="opacity" values="0; 1 ; " fill="freeze"/></rect></svg>`,
			wantAttr: `opacity="1"`,
		},
		{
			name:     "visibility trailing semicolon",
			src:      `<svg><rect visibility="hidden"><animate attributeName="visibility" values="hidden;visible;" fill="freeze"/></rect></svg>`,
			wantAttr: `visibility="visible"`,
		},
		{
			name:     "display trailing semicolon",
			src:      `<svg><rect display="none"><animate attributeName="display" values="none; block ; " fill="freeze"/></rect></svg>`,
			wantAttr: `display="block"`,
		},
		{
			name:     "degenerate values keeps base",
			src:      `<svg><rect opacity="0"><animate attributeName="opacity" values=";;;" fill="freeze"/></rect></svg>`,
			wantAttr: `opacity="0"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Static(t.Context(), []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(got, []byte("<animate")) || !bytes.Contains(got, []byte(tc.wantAttr)) {
				t.Fatalf("Static() = %s; want %s without <animate>", got, tc.wantAttr)
			}
		})
	}
}
