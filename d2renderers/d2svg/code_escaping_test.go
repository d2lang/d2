package d2svg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestEscapeCodeText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "plain_ascii",
			in:   `func main(){"hello" 'x'}`,
			want: `func` + "\u00a0" + `main(){"hello"` + "\u00a0" + `'x'}`,
		},
		{
			name: "no_replacements_ascii",
			in:   `identifier_123"quote"'apos'`,
			want: `identifier_123"quote"'apos'`,
		},
		{
			name: "indentation_spaces_and_tabs",
			in:   "\t  x := 1",
			want: "\u00a0\u00a0\u00a0\u00a0\u00a0\u00a0x\u00a0:=\u00a01",
		},
		{
			name: "valid_xml_whitespace",
			in:   "a\nb\rc\r\n\td",
			want: "a\nb\rc\r\n\u00a0\u00a0\u00a0\u00a0d",
		},
		{
			name: "xml_entities_and_cdata_end",
			in:   `a & b < c > d ]]> "e" 'f'`,
			want: "a\u00a0&amp;\u00a0b\u00a0&lt;\u00a0c\u00a0&gt;\u00a0d\u00a0]]&gt;\u00a0\"e\"\u00a0'f'",
		},
		{
			name: "non_ascii_utf8_and_xml_boundaries",
			in:   "é Ω 日本語 😀 \x7f \u0080 \u00a0 \uD7FF \uE000 \uFFFD \U00010000 \U0010FFFF",
			want: "é\u00a0Ω\u00a0日本語\u00a0😀\u00a0\x7f\u00a0\u0080\u00a0\u00a0\u00a0\uD7FF\u00a0\uE000\u00a0\uFFFD\u00a0\U00010000\u00a0\U0010FFFF",
		},
		{
			name: "control_chars",
			in:   "a\x00b\x07c\x08d\x0be\x0cf\x1b[31mred\x1b[0mg\x1fh",
			want: "a\uFFFDb\uFFFDc\uFFFDd\uFFFDe\uFFFDf\uFFFD[31mred\uFFFD[0mg\uFFFDh",
		},
		{
			name: "xml_disallowed_noncharacters",
			in:   "start\uFFFEmid\uFFFFend",
			want: "start\uFFFDmid\uFFFDend",
		},
		{
			name: "utf8_encoded_surrogates_and_invalid_utf8",
			in:   "a\xed\xa0\x80b\xed\xbf\xbfc\xc0\x80d\xe2\x82e\x80\xfff",
			want: "a\uFFFD\uFFFD\uFFFDb\uFFFD\uFFFD\uFFFDc\uFFFD\uFFFDd\uFFFD\uFFFDe\uFFFD\uFFFDf",
		},
		{
			name: "single_char_tokens",
			in:   "\x1b",
			want: "\uFFFD",
		},
		{
			name: "single_nonchar_token",
			in:   "\uFFFE",
			want: "\uFFFD",
		},
		{
			name: "single_invalid_byte_token",
			in:   "\xff",
			want: "\uFFFD",
		},
		{
			name: "mixed_edges",
			in:   "\x00\t<&> é\uFFFF\x07",
			want: "\uFFFD\u00a0\u00a0\u00a0\u00a0&lt;&amp;&gt;\u00a0é\uFFFD\uFFFD",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := escapeCodeText(tt.in)
			if got != tt.want {
				t.Fatalf("escapeCodeText(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("escapeCodeText(%q) produced invalid UTF-8: %q", tt.in, got)
			}
			assertStrictXML(t, []byte("<text>"+got+"</text>"))
		})
	}
}

func TestEscapeCodeTextAllBytes(t *testing.T) {
	t.Parallel()

	for b := 0; b < 256; b++ {
		in := string([]byte{byte(b)})
		got := escapeCodeText(in)

		var want string
		switch {
		case b == '&':
			want = "&amp;"
		case b == '<':
			want = "&lt;"
		case b == '>':
			want = "&gt;"
		case b == ' ':
			want = "\u00a0"
		case b == '\t':
			want = "\u00a0\u00a0\u00a0\u00a0"
		case b == '\n' || b == '\r':
			want = in
		case b < 0x20 || b >= 0x80:
			want = "\uFFFD"
		default:
			want = in
		}
		if got != want {
			t.Fatalf("byte 0x%02x: escapeCodeText() = %q, want %q", b, got, want)
		}
		assertStrictXML(t, []byte("<text>"+got+"</text>"))
	}
}

func TestEscapeCodeTextMatchesXMLEscapeTextOnInvalidBytes(t *testing.T) {
	t.Parallel()

	var allControls []byte
	for b := byte(0); b < 0x20; b++ {
		if b == '\t' || b == '\n' || b == '\r' {
			continue
		}
		allControls = append(allControls, b)
	}
	cases := []string{
		string(allControls),
		"\uFFFE\uFFFF\uFFFD",
		"\xed\xa0\x80\xed\xbf\xbf\xc0\x80\xe2\x82\x80\xff",
		"prefix\x00\x1b[31m\uFFFE\uFFFF\xffsuffix",
	}
	for _, in := range cases {
		var xmlBuf bytes.Buffer
		if err := xml.EscapeText(&xmlBuf, []byte(in)); err != nil {
			t.Fatalf("xml.EscapeText(%q) error = %v", in, err)
		}
		got := escapeCodeText(in)
		if got != xmlBuf.String() {
			t.Fatalf("escapeCodeText(%q) = %q, want xml.EscapeText parity %q", in, got, xmlBuf.String())
		}
	}
}

func TestEscapeCodeTextFastPathZeroAllocs(t *testing.T) {
	zeroAllocInputs := []string{
		"",
		"func",
		"identifier_with_utf8_éΩ日本語😀",
		"\n",
		"\r",
		" ",
		"\t",
		"&",
		"<",
		">",
		"\x00",
		"\x1b",
		"\uFFFE",
		"\uFFFF",
		"\xff",
	}
	for _, in := range zeroAllocInputs {
		allocs := testing.AllocsPerRun(100, func() {
			_ = escapeCodeText(in)
		})
		if allocs != 0 {
			t.Fatalf("escapeCodeText(%q) allocated %.1f times, want 0", in, allocs)
		}
	}
}

func TestRenderCodeBlockEscapesIllegalXMLCharacters(t *testing.T) {
	t.Parallel()

	code := strings.Join([]string{
		"  // indent & <tags> > \"quotes\" 'apos' ]]> é Ω 日本語 😀\r",
		"\tctrl := \"nul:\x00 bel:\x07 bs:\x08 vt:\x0b ff:\x0c esc:\x1b[31mred\x1b[0m us:\x1f\"",
		"\tnonchar := \"fffe:\uFFFE ffff:\uFFFF bad:\xff sur:\xed\xa0\x80\"",
	}, "\n")

	for _, lang := range []string{"go", "bash", "text", "nonexistent-lexer"} {
		lang := lang
		t.Run("shape_"+lang, func(t *testing.T) {
			t.Parallel()

			diagram := codeTestDiagram(lang, code)
			out, err := Render(diagram, nil)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			if !utf8.Valid(out) {
				t.Fatalf("Render() emitted invalid UTF-8 for language %q", lang)
			}
			decoded := assertStrictXML(t, out)

			// Indentation (2 spaces and tab -> 4 NBSP) and entities must survive XML decoding.
			wantLine1 := "\u00a0\u00a0//\u00a0indent\u00a0&\u00a0<tags>\u00a0>\u00a0\"quotes\"\u00a0'apos'\u00a0]]>\u00a0é\u00a0Ω\u00a0日本語\u00a0😀"
			wantLine2 := "\u00a0\u00a0\u00a0\u00a0ctrl\u00a0:=\u00a0\"nul:\uFFFD\u00a0bel:\uFFFD\u00a0bs:\uFFFD\u00a0vt:\uFFFD\u00a0ff:\uFFFD\u00a0esc:\uFFFD[31mred\uFFFD[0m\u00a0us:\uFFFD\""
			wantLine3 := "\u00a0\u00a0\u00a0\u00a0nonchar\u00a0:=\u00a0\"fffe:\uFFFD\u00a0ffff:\uFFFD\u00a0bad:\uFFFD\u00a0sur:\uFFFD\uFFFD\uFFFD\""
			for _, want := range []string{wantLine1, wantLine2, wantLine3} {
				if !strings.Contains(decoded, want) {
					t.Fatalf("language %q: decoded SVG text missing %q\ngot decoded:\n%s", lang, want, decoded)
				}
			}
			if !bytes.Contains(out, []byte("&amp;")) || !bytes.Contains(out, []byte("&lt;tags&gt;")) {
				t.Fatalf("language %q: raw SVG missing escaped entities", lang)
			}
		})
	}

	t.Run("connection_code_label", func(t *testing.T) {
		t.Parallel()

		diagram := codeConnectionTestDiagram("bash", "\techo \"\x1b[32mok\x1b[0m\" & <x>\x00\x07\uFFFE\uFFFF")
		out, err := Render(diagram, nil)
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if !utf8.Valid(out) {
			t.Fatal("Render() emitted invalid UTF-8 for connection code label")
		}
		decoded := assertStrictXML(t, out)
		want := "\u00a0\u00a0\u00a0\u00a0echo\u00a0\"\uFFFD[32mok\uFFFD[0m\"\u00a0&\u00a0<x>\uFFFD\uFFFD\uFFFD\uFFFD"
		if !strings.Contains(decoded, want) {
			t.Fatalf("connection code label decoded text missing %q\ngot:\n%s", want, decoded)
		}
	})
}

func TestRenderLegendEscapesIllegalXMLCharacters(t *testing.T) {
	t.Parallel()

	diagram := d2target.NewDiagram()
	fontFamily, monoFontFamily := d2fonts.SourceSansPro, d2fonts.SourceCodePro
	diagram.FontFamily = &fontFamily
	diagram.MonoFontFamily = &monoFontFamily

	shape := *d2target.BaseShape()
	shape.ID = "a"
	shape.Type = d2target.ShapeRectangle
	shape.Pos = d2target.Point{X: 0, Y: 0}
	shape.Width = 100
	shape.Height = 60
	shape.Fill = "#ffffff"
	shape.Stroke = "#000000"
	shape.Color = "#000000"
	shape.Label = "a"
	shape.LabelWidth = 12
	shape.LabelHeight = 18
	diagram.Shapes = []d2target.Shape{shape}

	legendShape := shape
	legendShape.ID = "legend-shape"
	legendShape.Label = "item & <x> \x00\x07\x1b[31m\uFFFE\uFFFF\xff"

	legendConn := *d2target.BaseConnection()
	legendConn.ID = "legend-conn"
	legendConn.Label = "edge \x08\x0b\x0c\x1f > ok"

	diagram.Legend = &d2target.Legend{
		Label:       "Legend \x1b[1mTitle\x1b[0m & <tag>",
		Shapes:      []d2target.Shape{legendShape},
		Connections: []d2target.Connection{legendConn},
	}

	out, err := Render(diagram, nil)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if !utf8.Valid(out) {
		t.Fatal("Render() emitted invalid UTF-8 for legend")
	}
	decoded := assertStrictXML(t, out)
	for _, want := range []string{
		"Legend \uFFFD[1mTitle\uFFFD[0m & <tag>",
		"item & <x> \uFFFD\uFFFD\uFFFD[31m\uFFFD\uFFFD\uFFFD",
		"edge \uFFFD\uFFFD\uFFFD\uFFFD > ok",
	} {
		if !strings.Contains(decoded, want) {
			t.Fatalf("legend decoded text missing %q\ngot:\n%s", want, decoded)
		}
	}
}

func FuzzEscapeCodeText(f *testing.F) {
	f.Add("func main() {\n\tfmt.Println(\"a & <b > c\")\n}")
	f.Add("\x00\x07\x08\x0b\x0c\x1b[31m\x1f\uFFFE\uFFFF\xff\xed\xa0\x80")
	f.Add(" \t\r\n]]>&lt;éΩ😀")
	f.Fuzz(func(t *testing.T, in string) {
		got := escapeCodeText(in)
		if !utf8.ValidString(got) {
			t.Fatalf("escapeCodeText(%q) produced invalid UTF-8: %q", in, got)
		}
		assertStrictXML(t, []byte("<text>"+got+"</text>"))
	})
}

func codeTestDiagram(language, code string) *d2target.Diagram {
	diagram := d2target.NewDiagram()
	fontFamily, monoFontFamily := d2fonts.SourceSansPro, d2fonts.SourceCodePro
	diagram.FontFamily = &fontFamily
	diagram.MonoFontFamily = &monoFontFamily

	shape := *d2target.BaseShape()
	shape.ID = "snippet"
	shape.Type = d2target.ShapeCode
	shape.Pos = d2target.Point{X: 0, Y: 0}
	shape.Width = 400
	shape.Height = 140
	shape.Fill = "#ffffff"
	shape.Stroke = "#000000"
	shape.Color = "#000000"
	shape.FontSize = 16
	shape.Language = language
	shape.Label = code
	shape.LabelWidth = 380
	shape.LabelHeight = 120
	diagram.Shapes = []d2target.Shape{shape}
	return diagram
}

func codeConnectionTestDiagram(language, code string) *d2target.Diagram {
	diagram := d2target.NewDiagram()
	fontFamily, monoFontFamily := d2fonts.SourceSansPro, d2fonts.SourceCodePro
	diagram.FontFamily = &fontFamily
	diagram.MonoFontFamily = &monoFontFamily

	a := *d2target.BaseShape()
	a.ID = "a"
	a.Type = d2target.ShapeRectangle
	a.Pos = d2target.Point{X: 0, Y: 0}
	a.Width, a.Height = 80, 40
	a.Fill, a.Stroke, a.Color = "#ffffff", "#000000", "#000000"

	b := a
	b.ID = "b"
	b.Pos = d2target.Point{X: 300, Y: 0}

	conn := *d2target.BaseConnection()
	conn.ID = "(a -> b)[0]"
	conn.Src, conn.Dst = "a", "b"
	conn.Stroke = "#000000"
	conn.Color = "#000000"
	conn.FontSize = 16
	conn.Language = language
	conn.Label = code
	conn.LabelWidth = 200
	conn.LabelHeight = 30
	conn.LabelPosition = "INSIDE_MIDDLE_CENTER"
	conn.LabelPercentage = 0.5
	conn.Route = []*geo.Point{geo.NewPoint(80, 20), geo.NewPoint(300, 20)}

	diagram.Shapes = []d2target.Shape{a, b}
	diagram.Connections = []d2target.Connection{conn}
	return diagram
}

func assertStrictXML(t *testing.T, source []byte) string {
	t.Helper()

	decoder := xml.NewDecoder(bytes.NewReader(source))
	decoder.Strict = true
	var text strings.Builder
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, fmt.Sprintf("%q", source))
		}
		if cd, ok := tok.(xml.CharData); ok {
			text.Write(cd)
		}
	}
	return text.String()
}
