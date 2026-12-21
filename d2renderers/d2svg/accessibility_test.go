package d2svg_test

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/appendix"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

type parsedRootSVG struct {
	Role            string
	AriaLabelledBy  string
	AriaDescribedBy string
	FirstChildren   []string
	TitleID         string
	TitleText       string
	DescID          string
	DescText        string
}

func parseRootSVG(t *testing.T, data []byte) parsedRootSVG {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out parsedRootSVG
	depth := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, data)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				if tok.Name.Local != "svg" {
					t.Fatalf("root element = %q, want svg", tok.Name.Local)
				}
				for _, attr := range tok.Attr {
					switch attr.Name.Local {
					case "role":
						out.Role = attr.Value
					case "aria-labelledby":
						out.AriaLabelledBy = attr.Value
					case "aria-describedby":
						out.AriaDescribedBy = attr.Value
					}
				}
			} else if depth == 2 {
				out.FirstChildren = append(out.FirstChildren, tok.Name.Local)
				if tok.Name.Local == "title" || tok.Name.Local == "desc" {
					var id string
					for _, attr := range tok.Attr {
						if attr.Name.Local == "id" {
							id = attr.Value
						}
					}
					var text strings.Builder
					for {
						inner, err := dec.Token()
						if err != nil {
							t.Fatalf("reading <%s>: %v", tok.Name.Local, err)
						}
						switch inner := inner.(type) {
						case xml.CharData:
							text.Write(inner)
						case xml.EndElement:
							depth--
							goto doneElement
						}
					}
				doneElement:
					if tok.Name.Local == "title" {
						out.TitleID = id
						out.TitleText = text.String()
					} else {
						out.DescID = id
						out.DescText = text.String()
					}
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return out
}

func simpleAccessibleDiagram() *d2target.Diagram {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{
		{
			ID:     "api",
			Type:   d2target.ShapeRectangle,
			Pos:    d2target.Point{X: 0, Y: 0},
			Width:  100,
			Height: 60,
			Text: d2target.Text{
				Label:    "API",
				FontSize: 16,
			},
		},
	}
	return d
}

func TestAccessibleSVGContract(t *testing.T) {
	t.Parallel()

	t.Run("unlabeled diagram omits role and title/desc", func(t *testing.T) {
		out, err := d2svg.Render(simpleAccessibleDiagram(), &d2svg.RenderOpts{})
		if err != nil {
			t.Fatal(err)
		}
		got := parseRootSVG(t, out)
		if got.Role != "" || got.AriaLabelledBy != "" || got.AriaDescribedBy != "" || got.TitleID != "" || got.DescID != "" {
			t.Fatalf("unexpected accessibility metadata on unlabeled diagram: %+v", got)
		}
		if len(got.FirstChildren) == 0 || got.FirstChildren[0] != "svg" {
			t.Fatalf("unexpected root children: %v", got.FirstChildren)
		}
	})

	t.Run("title names the image and description describes it", func(t *testing.T) {
		d := simpleAccessibleDiagram()
		d.Config = &d2target.Config{
			Title:       "Order Fulfilment Flow",
			Description: "Checkout routes orders through a durable queue.",
		}
		out, err := d2svg.Render(d, &d2svg.RenderOpts{})
		if err != nil {
			t.Fatal(err)
		}
		got := parseRootSVG(t, out)
		hash, err := d.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		wantTitleID := hash + "-title"
		wantDescID := hash + "-desc"
		if got.Role != "img" {
			t.Fatalf("role = %q, want img", got.Role)
		}
		if got.AriaLabelledBy != wantTitleID {
			t.Fatalf("aria-labelledby = %q, want %q", got.AriaLabelledBy, wantTitleID)
		}
		if got.AriaDescribedBy != wantDescID {
			t.Fatalf("aria-describedby = %q, want %q", got.AriaDescribedBy, wantDescID)
		}
		if len(got.FirstChildren) < 3 || got.FirstChildren[0] != "title" || got.FirstChildren[1] != "desc" || got.FirstChildren[2] != "svg" {
			t.Fatalf("root children order = %v, want [title desc svg]", got.FirstChildren)
		}
		if got.TitleID != wantTitleID || got.TitleText != "Order Fulfilment Flow" {
			t.Fatalf("title = (%q, %q)", got.TitleID, got.TitleText)
		}
		if got.DescID != wantDescID || got.DescText != "Checkout routes orders through a durable queue." {
			t.Fatalf("desc = (%q, %q)", got.DescID, got.DescText)
		}
	})

	t.Run("title only and description only", func(t *testing.T) {
		outTitle, err := d2svg.Render(simpleAccessibleDiagram(), &d2svg.RenderOpts{Title: "Only Title"})
		if err != nil {
			t.Fatal(err)
		}
		gotTitle := parseRootSVG(t, outTitle)
		if gotTitle.Role != "img" || gotTitle.AriaLabelledBy != gotTitle.TitleID || gotTitle.AriaDescribedBy != "" || gotTitle.DescID != "" {
			t.Fatalf("title-only metadata = %+v", gotTitle)
		}
		if gotTitle.FirstChildren[0] != "title" {
			t.Fatalf("first child = %q, want title", gotTitle.FirstChildren[0])
		}

		outDesc, err := d2svg.Render(simpleAccessibleDiagram(), &d2svg.RenderOpts{Description: "Only Desc"})
		if err != nil {
			t.Fatal(err)
		}
		gotDesc := parseRootSVG(t, outDesc)
		if gotDesc.Role != "img" || gotDesc.AriaLabelledBy != gotDesc.DescID || gotDesc.AriaDescribedBy != "" || gotDesc.TitleID != "" {
			t.Fatalf("desc-only metadata = %+v", gotDesc)
		}
		if gotDesc.FirstChildren[0] != "desc" {
			t.Fatalf("first child = %q, want desc", gotDesc.FirstChildren[0])
		}
	})

	t.Run("precedence: RenderOpts overrides Config overrides Diagram.Description", func(t *testing.T) {
		d := simpleAccessibleDiagram()
		d.Description = "From Diagram.Description"

		out1, err := d2svg.Render(d, &d2svg.RenderOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if got := parseRootSVG(t, out1); got.DescText != "From Diagram.Description" || got.Role != "img" {
			t.Fatalf("diagram.Description fallback failed: %+v", got)
		}

		d.Config = &d2target.Config{
			Title:       "From Config",
			Description: "Desc From Config",
		}
		out2, err := d2svg.Render(d, &d2svg.RenderOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if got := parseRootSVG(t, out2); got.TitleText != "From Config" || got.DescText != "Desc From Config" {
			t.Fatalf("Config precedence failed: %+v", got)
		}

		out3, err := d2svg.Render(d, &d2svg.RenderOpts{Title: "From Opts", Description: "Desc From Opts"})
		if err != nil {
			t.Fatal(err)
		}
		if got := parseRootSVG(t, out3); got.TitleText != "From Opts" || got.DescText != "Desc From Opts" {
			t.Fatalf("RenderOpts precedence failed: %+v", got)
		}
	})

	t.Run("salt produces distinct IDs for identical inline SVGs", func(t *testing.T) {
		d := simpleAccessibleDiagram()
		a, err := d2svg.Render(d, &d2svg.RenderOpts{Title: "Same", Description: "Same", Salt: go2.Pointer("first")})
		if err != nil {
			t.Fatal(err)
		}
		b, err := d2svg.Render(d, &d2svg.RenderOpts{Title: "Same", Description: "Same", Salt: go2.Pointer("second")})
		if err != nil {
			t.Fatal(err)
		}
		ga, gb := parseRootSVG(t, a), parseRootSVG(t, b)
		if ga.TitleID == gb.TitleID || ga.DescID == gb.DescID {
			t.Fatalf("salted IDs collided: %+v vs %+v", ga, gb)
		}
	})

	t.Run("escaping and appendix compatibility", func(t *testing.T) {
		d := simpleAccessibleDiagram()
		d.Shapes[0].Tooltip = "Tooltip note"
		opts := &d2svg.RenderOpts{
			Title:       `<svg> & viewBox="0 0 1 1" width="99"`,
			Description: `height="88" & <script>alert(1)</script>`,
		}
		raw, err := d2svg.Render(d, opts)
		if err != nil {
			t.Fatal(err)
		}
		ruler, err := textmeasure.NewRuler()
		if err != nil {
			t.Fatal(err)
		}
		withAppendix, err := appendix.AppendRendered(d, opts, ruler, raw)
		if err != nil {
			t.Fatal(err)
		}
		got := parseRootSVG(t, withAppendix)
		if got.Role != "img" || got.TitleText != opts.Title || got.DescText != opts.Description {
			t.Fatalf("metadata damaged by escaping or appendix: %+v", got)
		}
		if !bytes.Contains(withAppendix, []byte(`class="appendix"`)) {
			t.Fatalf("appendix missing from output")
		}
	})

	t.Run("animation frames omit root SVG accessibility wrapper", func(t *testing.T) {
		d := simpleAccessibleDiagram()
		d.Config = &d2target.Config{Title: "Frame Title", Description: "Frame Desc"}
		out, err := d2svg.Render(d, &d2svg.RenderOpts{MasterID: "d2-master"})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(out, []byte("<title")) || bytes.Contains(out, []byte("<desc")) || bytes.Contains(out, []byte(`role="img"`)) {
			t.Fatalf("animation frame <g> must not emit root accessibility tags: %s", out)
		}
	})
}
