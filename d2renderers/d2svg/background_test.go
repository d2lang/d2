package d2svg_test

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
)

func TestCanvasFill(t *testing.T) {
	t.Parallel()
	d, _, err := d2lib.Compile(t.Context(), "a", &d2lib.CompileOptions{LayoutFunc: d2talalayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	// A shape using the theme's default canvas color still needs both palettes.
	d.Shapes[0].Fill = d2target.BG_COLOR
	opts := &d2svg.RenderOpts{DarkThemeID: &d2themescatalog.DarkMauve.ID, Background: "transparent"}
	out, err := d2svg.Render(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	type rect struct {
		Fill  string `xml:"fill,attr"`
		Class string `xml:"class,attr"`
	}
	var rects []rect
	decoder := xml.NewDecoder(bytes.NewReader(out))
	for len(rects) < 2 {
		token, err := decoder.Token()
		if err != nil {
			t.Fatal(err)
		}
		if el, ok := token.(xml.StartElement); ok && el.Name.Local == "rect" {
			var r rect
			if err := decoder.DecodeElement(&r, &el); err != nil {
				t.Fatal(err)
			}
			rects = append(rects, r)
		}
	}
	if rects[0].Fill != "transparent" || strings.Contains(rects[0].Class, "fill-N7") || !strings.Contains(rects[1].Class, "fill-N7") {
		t.Fatalf("canvas and shape paint = %+v", rects)
	}
	if d.Root.Fill != d2target.BG_COLOR {
		t.Fatal("Render changed the input diagram")
	}
}

func TestCanvasFillMultiboard(t *testing.T) {
	t.Parallel()
	d, _, err := d2lib.Compile(t.Context(), "vars.d2-config.background: transparent\na\nlayers: {one: {b}; two: {style.fill: red; c}}", &d2lib.CompileOptions{LayoutFunc: d2talalayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	boards, err := d2svg.RenderMultiboard(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(boards) != 3 {
		t.Fatalf("got %d boards", len(boards))
	}
	for i, want := range []string{"transparent", "transparent", "red"} {
		_, rect, ok := strings.Cut(string(boards[i]), "<rect ")
		tag, _, _ := strings.Cut(rect, ">")
		if !ok || !strings.Contains(tag, `fill="`+want+`"`) {
			t.Errorf("board %d canvas %q, want %q", i, tag, want)
		}
	}
}

func TestInvalidCanvasSetting(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"red", "[a; b]", "{color: red}"} {
		if _, _, err := d2lib.Compile(t.Context(), "vars.d2-config.background: "+s, nil); err == nil || !strings.Contains(err.Error(), "background") {
			t.Errorf("%s: expected background diagnostic, got %v", s, err)
		}
	}
	if _, _, err := d2lib.Compile(t.Context(), "a", &d2lib.CompileOptions{Background: "red"}); err == nil {
		t.Error("accepted invalid compile option")
	}
	if _, err := d2svg.Render(d2target.NewDiagram(), &d2svg.RenderOpts{Background: "red"}); err == nil {
		t.Error("accepted invalid render option")
	}
}
