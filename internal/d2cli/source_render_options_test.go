package d2cli

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestSourceRenderOptionsPrecedence(t *testing.T) {
	const source = "vars: {d2-config: {scale: 0.5; force-appendix: true}}\na: {tooltip: First release}"
	for _, tc := range []struct {
		name          string
		env, args     []string
		scale         float64
		forceAppendix bool
	}{
		{"source", nil, nil, .5, true},
		{"environment", []string{"SCALE=2", "D2_FORCE_APPENDIX=false"}, nil, 2, false},
		{"flag over environment", []string{"SCALE=2", "D2_FORCE_APPENDIX=false"}, []string{"--scale=.25", "--force-appendix"}, .25, true},
		{"flag resets source", nil, []string{"--scale=-1", "--force-appendix=false"}, -1, false},
		{"environment resets source scale", []string{"SCALE=-1"}, nil, -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := imageCLIWithEnv(t, t.TempDir(), source, tc.env, append(tc.args, "--stdout-format=svg", "-")...)
			if err != nil {
				t.Fatal(err)
			}
			if got := bytes.Contains(out, []byte(`class="appendix"`)); got != tc.forceAppendix {
				t.Fatalf("appendix = %t, want %t", got, tc.forceAppendix)
			}
			var svg struct {
				ViewBox string `xml:"viewBox,attr"`
				Width   int    `xml:"width,attr"`
				Height  int    `xml:"height,attr"`
			}
			if err := xml.Unmarshal(out, &svg); err != nil {
				t.Fatal(err)
			}
			if tc.scale == -1 {
				if svg.Width != 0 || svg.Height != 0 {
					t.Fatalf("fit-to-screen SVG has explicit size %dx%d", svg.Width, svg.Height)
				}
				return
			}
			var width, height int
			if _, err := fmt.Sscanf(svg.ViewBox, "0 0 %d %d", &width, &height); err != nil {
				t.Fatal(err)
			}
			if svg.Width != int(math.Ceil(float64(width)*tc.scale)) || svg.Height != int(math.Ceil(float64(height)*tc.scale)) {
				t.Fatalf("outer SVG %dx%d does not match viewBox %q at scale %v", svg.Width, svg.Height, svg.ViewBox, tc.scale)
			}
		})
	}
}

func TestSourceRenderOptionsPNG(t *testing.T) {
	const shape = "a: {tooltip: First release}"
	source := "vars: {d2-config: {scale: 0.2}}\n" + shape
	fromFile, err := imageCLI(t, t.TempDir(), source, "--stdout-format=png", "-")
	if err != nil {
		t.Fatal(err)
	}
	fromFlag, err := imageCLI(t, t.TempDir(), shape, "--scale=.2", "--stdout-format=png", "-")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fromFile, fromFlag) {
		t.Fatal("source scaling differs from --scale in PNG")
	}
}

func TestSourceAppendixScaleOverflow(t *testing.T) {
	// A bare 60px box at this scale fits in an SVG dimension. Its footnotes
	// push it past the platform's integer limit.
	source := fmt.Sprintf("vars: {d2-config: {pad: 0; scale: %g; force-appendix: true}}\na: {width: 60; height: 60; tooltip: A long explanation in the appendix}", float64(math.MaxInt)/128)
	if _, err := imageCLI(t, t.TempDir(), source, "--force-appendix=false", "--stdout-format=svg", "-"); err != nil {
		t.Fatalf("expected the diagram to fit without its appendix: %v", err)
	}
	out, err := imageCLI(t, t.TempDir(), source, "--stdout-format=svg", "-")
	if len(out) != 0 || err == nil || !strings.Contains(err.Error(), "invalid dimensions") {
		t.Fatalf("got %d bytes, %v; want an SVG dimension error", len(out), err)
	}
}

func TestAccessibleSVGOptionsPrecedence(t *testing.T) {
	const source = `vars: {d2-config: {title: "Source Title"; description: "Source Desc"}}
a -> b`
	for _, tc := range []struct {
		name      string
		env, args []string
		wantTitle string
		wantDesc  string
	}{
		{"source", nil, nil, "Source Title", "Source Desc"},
		{"environment", []string{"D2_TITLE=Env Title", "D2_DESCRIPTION=Env Desc"}, nil, "Env Title", "Env Desc"},
		{"flag over environment", []string{"D2_TITLE=Env Title", "D2_DESCRIPTION=Env Desc"}, []string{"--title=Flag Title", "--description=Flag Desc"}, "Flag Title", "Flag Desc"},
		{"partial flag override keeps source", nil, []string{"--title=Flag Title"}, "Flag Title", "Source Desc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := imageCLIWithEnv(t, t.TempDir(), source, tc.env, append(tc.args, "--stdout-format=svg", "-")...)
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Role        string `xml:"role,attr"`
				LabelledBy  string `xml:"aria-labelledby,attr"`
				DescribedBy string `xml:"aria-describedby,attr"`
				Title       struct {
					ID   string `xml:"id,attr"`
					Text string `xml:",chardata"`
				} `xml:"title"`
				Desc struct {
					ID   string `xml:"id,attr"`
					Text string `xml:",chardata"`
				} `xml:"desc"`
			}
			if err := xml.Unmarshal(out, &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Role != "img" || doc.Title.ID == "" || doc.Desc.ID == "" || doc.LabelledBy != doc.Title.ID || doc.DescribedBy != doc.Desc.ID {
				t.Fatalf("unexpected root accessibility attrs: %+v", doc)
			}
			if doc.Title.Text != tc.wantTitle || doc.Desc.Text != tc.wantDesc {
				t.Fatalf("got (%q, %q), want (%q, %q)", doc.Title.Text, doc.Desc.Text, tc.wantTitle, tc.wantDesc)
			}
		})
	}

	// Animated multi-board SVG emits title/desc on the outer wrapper too.
	const animSource = `vars: {d2-config: {animate-interval: 200ms; title: "Animated Flow"; description: "Two steps."}}
a
steps: {next: {a -> b}}`
	out, err := imageCLI(t, t.TempDir(), animSource, "--stdout-format=svg", "-")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`role="img"`)) || !bytes.Contains(out, []byte(">Animated Flow</title>")) || !bytes.Contains(out, []byte(">Two steps.</desc>")) {
		t.Fatalf("animated SVG missing accessible metadata:\n%s", out)
	}
}
