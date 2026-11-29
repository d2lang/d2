package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestFrameClearsActiveBarAndEmptyBranchUsesSiblingLanes(t *testing.T) {
	g := compile(t, `a; b; c; d
a.work: Processing
c -> a.work: start
check: Retry on failure {shape: edge-group {branched: true}
 yes: Approved {a.work -> b: retry}
 no: No {}
}
a.work -> c: done`)
	frame, bar, extra := obj(t, g, "check"), obj(t, g, "a.work"), obj(t, g, "c")
	if frame.TopLeft.X >= bar.TopLeft.X || frame.TopLeft.X+frame.Width >= extra.TopLeft.X {
		t.Fatalf("frame should cover a and b: frame %v, activation %v, next actor %v", frame.Box, bar.Box, extra.Box)
	}
	for _, caption := range []string{"check", "check.yes", "check.no"} {
		o := obj(t, g, caption)
		w, h := float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)
		tl := label.FromString(*o.LabelPosition).GetPointOnBox(o.Box, label.PADDING, w, h)
		if geo.NewBox(tl, w, h).Overlaps(*bar.Box) {
			t.Fatalf("%s overlaps activation %v", caption, bar.Box)
		}
	}
	finiteBounds(t, g)
}

func TestFrameGapAndEmptyDiagram(t *testing.T) {
	for _, input := range []string{"", "g: {shape: edge-group}", "g: {shape: edge-group {branched: true}; empty: {}}"} {
		g := compile(t, input)
		if g.Root.Width <= 0 || g.Root.Height <= 0 || math.IsNaN(g.Root.Width) || math.IsInf(g.Root.Height, 0) {
			t.Fatalf("invalid empty diagram bounds %v", g.Root.Box)
		}
		finiteBounds(t, g)
	}
	for _, body := range []string{"", "a -> b: inside"} {
		g := compile(t, "a; b\ng: {shape: edge-group; vertical-gap: 83; "+body+"}\na.n: after {shape: page}")
		f, n := obj(t, g, "g"), obj(t, g, "a.n")
		if space := n.TopLeft.Y - (f.TopLeft.Y + f.Height); space != 83 {
			t.Fatalf("space below %q frame = %v, want 83", body, space)
		}
	}
}

func TestNoteClearsActivationAndNeighbor(t *testing.T) {
	g := compile(t, `a; b; c
a -> b.work: start
b.work: Working
b.n: A long note beside the active span {shape: page; vertical-gap: 0}
c.n: Also a note {shape: page}
b.work -> a: end`)
	bar, note, next := obj(t, g, "b.work"), obj(t, g, "b.n"), obj(t, g, "c.n")
	if note.TopLeft.X <= bar.TopLeft.X+bar.Width || note.TopLeft.X+note.Width >= next.TopLeft.X {
		t.Fatalf("activation, moved note, neighboring note: %v %v %v", bar.Box, note.Box, next.Box)
	}
	finiteBounds(t, g)
}

func TestNestedFramesUseThemeFillsAndVisibleLifelines(t *testing.T) {
	g := compile(t, `a
group: {shape: actor-group; b}
f: {shape: edge-group; nested: {shape: edge-group; a -> group.b: x}}
group.b.event: done {shape: diamond}`)
	diagram, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	shapes := make(map[string]d2target.Shape)
	for _, s := range diagram.Shapes {
		shapes[s.ID] = s
	}
	if shapes["f"].Blend || shapes["f.nested"].Blend || shapes["f"].Fill == shapes["f.nested"].Fill {
		t.Fatalf("frame fills: %v, %v", shapes["f"].Fill, shapes["f.nested"].Fill)
	}
	if shapes["group.b"].Fill != shapes["a"].Fill || shapes["group.b.event"].Fill != shapes["a"].Fill {
		t.Fatal("grouped actors and events unexpectedly use activation colors")
	}
	for _, c := range diagram.Connections {
		if c.SequenceRole == "lifeline" && c.ZIndex < shapes["f"].ZIndex {
			t.Fatal("opaque frame would hide lifeline")
		}
	}
}

func TestCodeBlockFitsPageNote(t *testing.T) {
	g := compile(t, "a.n: |json\n  {\n    \"id\": 42,\n    \"items\": [1, 2]\n  }\n| {shape: page}")
	diagram, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range diagram.Shapes {
		if note.ID != "a.n" {
			continue
		}
		block := note.CodeBlockBounds()
		if block.TopLeft.X <= float64(note.Pos.X) || block.TopLeft.Y <= float64(note.Pos.Y) ||
			block.TopLeft.X+block.Width >= float64(note.Pos.X+note.Width) || block.TopLeft.Y+block.Height >= float64(note.Pos.Y+note.Height) {
			t.Fatalf("code backdrop %v escapes the page note %+v", block, note)
		}
		// Four code lines with one full em of vertical inset.
		if block.Height < float64(note.FontSize*5) {
			t.Fatalf("code text measured as prose: %.0fpx, font %d", block.Height, note.FontSize)
		}
		return
	}
	t.Fatal("missing page note")
}
