package d2lib

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/lib/textmeasure"
)

// An editor can submit a partial token, a missing value, or half a rune.
// Rejecting the edit is fine. A successful compile must also be safe to draw.
func FuzzSequenceInput(f *testing.F) {
	for _, s := range []string{
		"A -> B: Hello",
		"A -> B: \xf0\x9f",
		"vars.d2-config.theme-overrides: {N1}",
		"User -> API.job: Submit {height: 60; vertical-gap: -20}\nAPI.job -> User: OK",
		"App -> API: Send {height: 14; vertical-gap: 2; target-arrowhead: ID}\nApp -> API.job: Read {height: 22; vertical-gap: 3; target-arrowhead: ID}\nApp -> API: OK {height: 171}",
		"App -- API: Waiting {vertical-gap: 24}\nstep: {shape: sequence-diagram-checkpoint}",
		"A.note: 選択 👨‍👩‍👧‍👦 {shape: page}\nB.note: {shape: page}\nA -> B: Done",
		"API.work: Retry\nAPI.work.started: Ready {shape: diamond}",
		"alt: {shape: edge-group {branched: true}; yes: {A -> B}; no: {A -> C}}",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > 4096 {
			t.Skip()
		}
		width := int64(480)
		d, _, err := Compile(t.Context(), "shape: sequence-diagram\n"+source, &CompileOptions{
			SequenceWidth: &width,
			LayoutFunc:    d2talalayout.DefaultLayout,
		})
		if err != nil {
			return
		}
		for _, c := range d.Connections {
			for _, p := range c.Route {
				if p == nil || math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
					t.Fatalf("invalid point in %s: %v", c.ID, p)
				}
			}
		}
		// Drawing can produce its own diagnostics for incomplete input.
		svg, err := d2svg.Render(d, nil)
		if err != nil {
			return
		}
		decoder := xml.NewDecoder(bytes.NewReader(svg))
		for {
			if _, err := decoder.Token(); err != nil {
				if err != io.EOF {
					t.Fatalf("invalid SVG: %v", err)
				}
				break
			}
		}
	})
}

// BenchmarkSequenceEdit times the complete compile with a changing label,
// using the same ruler across edits. Prepare both texts outside the timer.
func BenchmarkSequenceEdit(b *testing.B) {
	for _, tc := range []struct {
		name string
		n    int
	}{
		{"messages", 32}, {"messages", 100}, {"messages", 1000},
		{"frames", 100}, {"frames", 1000}, {"activations", 100}, {"activations", 1000},
		{"timed-activations", 100}, {"timed-activations", 1000}, {"wrap", 32}, {"wrap", 100},
	} {
		b.Run(fmt.Sprintf("%s/%d", tc.name, tc.n), func(b *testing.B) {
			var src strings.Builder
			src.WriteString("shape: sequence-diagram {numbered: paired}\n")
			for i := 0; i < tc.n; i++ {
				label := fmt.Sprintf("Read data %d", i)
				if i == tc.n/2 {
					label = "Read data EDIT"
				}
				switch tc.name {
				case "frames":
					fmt.Fprintf(&src, "step%d: {shape: edge-group; App -> API: %s}\n", i, label)
				case "activations":
					fmt.Fprintf(&src, "A%d -> A%d.job%d: %s\n", i%7, (i+1)%7, i, label)
				case "timed-activations":
					fmt.Fprintf(&src, "App -> API.job%d: %s {height: 8; vertical-gap: 16}\n", i, label)
				case "wrap":
					fmt.Fprintf(&src, "A%d -> A%d: %s with a long line of text to wrap when measured\n", i%7, (i+1)%7, label)
				default:
					fmt.Fprintf(&src, "App -> API: %s\n", label)
				}
			}
			text := [2]string{strings.Replace(src.String(), "EDIT", "0", 1), strings.Replace(src.String(), "EDIT", "1", 1)}
			r, err := textmeasure.NewRuler()
			if err != nil {
				b.Fatal(err)
			}
			opts := CompileOptions{LayoutFunc: d2talalayout.DefaultLayout, Ruler: r}
			if tc.name == "wrap" {
				width := int64(980)
				opts.SequenceWidth = &width
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				_, _, err := Compile(b.Context(), text[i%2], &opts)
				if err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
}

// Every pair crosses. The one-pixel variant cannot even fit both strokes
// at dispatch. Editors should get a diagnostic without trying wider lanes.
func BenchmarkSequenceBurst(b *testing.B) {
	for _, step := range []int{40, 1} {
		b.Run(fmt.Sprintf("spacing%d", step), func(b *testing.B) {
			const n = 128
			var src strings.Builder
			src.WriteString("shape: sequence-diagram {numbered: false}\n")
			for i := range n {
				height := 2 * step * (n + 1 - i)
				fmt.Fprintf(&src, "Client -> API: Part %d {height: %d", i, height)
				if i+1 < n {
					fmt.Fprintf(&src, "; vertical-gap: %d", step-height)
				}
				src.WriteString("}\n")
			}
			r, err := textmeasure.NewRuler()
			if err != nil {
				b.Fatal(err)
			}
			opts := CompileOptions{LayoutFunc: d2talalayout.DefaultLayout, Ruler: r}
			b.ReportAllocs()
			for b.Loop() {
				_, _, err := Compile(b.Context(), src.String(), &opts)
				if step == 1 {
					if err == nil || !strings.Contains(err.Error(), "crossed messages") {
						b.Fatalf("expected a crossing diagnostic, got %v", err)
					}
				} else if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
