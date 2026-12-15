package sequencediagram_test

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestFrameTitleRespectsNeighboringLifelines(t *testing.T) {
	const lanes = "App; API; DB; Log\nApp -> API: List\n"
	const audit = "\nAPI -> Log: Audit"
	ref := compile(t, lanes+"API -> DB: Read"+audit)
	g := compile(t, lanes+"check: Check inventory at all pickup locations {shape: edge-group; API -> DB: Read}"+audit)
	frame := obj(t, g, "check")
	for _, id := range []string{"App", "API", "DB", "Log"} {
		if obj(t, g, id).Center().X != obj(t, ref, id).Center().X {
			t.Fatalf("title fits in the existing space but moved %s", id)
		}
	}
	a, b := obj(t, g, "API"), obj(t, g, "DB")
	if frame.Center().X != (a.TopLeft.X+b.TopLeft.X+b.Width)/2 {
		t.Errorf("title not centered on participating headers: %v", frame.Box)
	}
	// Neither side alone has enough room. Include a frame inside a
	// branch to check that the outermost border clears both neighbors.
	long := strings.Repeat("Availability at the pickup location ", 4)
	for _, src := range []string{
		"check: " + long + "{shape: edge-group; API -> DB: Read}",
		"check: {shape: edge-group {branched: true}; hit: " + long + "{DB -> API: Yes}; miss: {DB -> API: No}}",
		"check: {shape: edge-group; sub: " + long + "{shape: edge-group; API -> DB: Read}}",
		"check: " + long + "{shape: edge-group; API -> API: Inspect}",
	} {
		g := compile(t, lanes+src+audit)
		finiteBounds(t, g)
		frame := obj(t, g, "check")
		next := obj(t, g, "Log")
		if strings.Contains(src, "Inspect") {
			next = obj(t, g, "DB")
		}
		if frame.TopLeft.X <= obj(t, g, "App").Center().X || frame.TopLeft.X+frame.Width >= next.Center().X {
			t.Fatalf("frame %v includes unrelated lifeline in %s", frame.Box, src)
		}
		if frame.Width < float64(frame.LabelDimensions.Width)+20 {
			t.Fatalf("missing title inset in %s", src)
		}
	}
}

func TestFrameCaptionOverlaysActiveBarAndEmptyBranchUsesSiblingLanes(t *testing.T) {
	g := compile(t, `a: Client; b: Service; c; d
a.work: Processing
c -> a.work: start
check: Retry on failed payment {shape: edge-group {branched: true}
 yes: Approved {a.work -> b: retry}
 no: No {}
}
reference: X {shape: edge-group; a.work -> b: retry}
a.work -> c: done`)
	frame, bar, extra := obj(t, g, "check"), obj(t, g, "a.work"), obj(t, g, "c")
	if frame.TopLeft.X >= bar.TopLeft.X || frame.TopLeft.X+frame.Width >= extra.TopLeft.X {
		t.Fatalf("frame should cover a and b: frame %v, activation %v, next actor %v", frame.Box, bar.Box, extra.Box)
	}
	reference := obj(t, g, "reference")
	if frame.TopLeft.X != reference.TopLeft.X || frame.Width != reference.Width {
		t.Fatalf("sibling frames over the same lanes have different extents: %v and %v", frame.Box, reference.Box)
	}
	w, h := float64(frame.LabelDimensions.Width), float64(frame.LabelDimensions.Height)
	tl := label.FromString(*frame.LabelPosition).GetPointOnBox(frame.Box, label.PADDING, w, h)
	if !geo.NewBox(tl, w, h).Overlaps(*bar.Box) {
		t.Fatalf("caption %v should cross activation %v", geo.NewBox(tl, w, h), bar.Box)
	}
	for _, name := range []string{"check.yes", "check.no"} {
		guard := obj(t, g, name)
		if guard.TopLeft.X < frame.TopLeft.X || guard.TopLeft.X+guard.Width > frame.TopLeft.X+frame.Width {
			t.Fatalf("guard %s at %v escapes frame %v", name, guard.Box, frame.Box)
		}
	}
	finiteBounds(t, g)
}

func TestFrameTitleFallback(t *testing.T) {
	g := compile(t, `a; b; c
first: Short {shape: edge-group; a -> c}
a -> b.active
busy: Short {shape: edge-group; a -> c}
b.active -> a
long: This title is much wider than two short lanes {shape: edge-group; a -> b}
placed: Short {shape: edge-group; label.near: top-right; a -> c}
last: Short {shape: edge-group; a -> c}`)
	for id, want := range map[string]label.Position{
		"first": label.BorderTopCenter, "busy": label.InsideTopLeft, "long": label.InsideTopLeft,
		"placed": label.InsideTopRight, "last": label.BorderTopCenter,
	} {
		if got := *obj(t, g, id).LabelPosition; got != want.String() {
			t.Errorf("%s position = %s, want %s", id, got, want.String())
		}
	}
	finiteBounds(t, g)
}

func TestNestedFrameFitsLongBranchGuards(t *testing.T) {
	const long = "The customer has requested another verification attempt"
	for _, guard := range []string{"first", "second"} {
		t.Run(guard, func(t *testing.T) {
			g := compile(t, `a; b
outer: {shape: edge-group
  inner: Retry {shape: edge-group {branched: true}
    first: Yes {a -> b}
    second: No {b -> a}
  }
}
outer.inner.`+guard+`.label: `+long)
			outer, inner := obj(t, g, "outer"), obj(t, g, "outer.inner")
			caption := obj(t, g, "outer.inner."+guard)
			if caption.TopLeft.X+caption.Width > inner.TopLeft.X+inner.Width || inner.TopLeft.X+inner.Width >= outer.TopLeft.X+outer.Width {
				t.Fatalf("caption %v must fit inside both frames: inner %v, outer %v", caption.Box, inner.Box, outer.Box)
			}
			finiteBounds(t, g)
		})
	}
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
	if shapes["group.b"].Fill != color.B6 || shapes["a"].Fill != color.B6 || shapes["group.b.event"].Fill != color.B5 {
		t.Fatal("grouped actors and events lost their default fill colors")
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

func TestGuardRowsClearActiveFirstLane(t *testing.T) {
	g := compile(t, `client; api; cache
client -> api.read: Load
lookup: Cache lookup {
  shape: edge-group {branched: true}
  hit: Hit {cache -> api.read: Cached}
  miss: Miss {cache -> api.read: Absent}
}
api.read -> client: Done`)
	frame, span := obj(t, g, "lookup"), obj(t, g, "api.read")
	hit, miss := obj(t, g, "lookup.hit"), obj(t, g, "lookup.miss")
	if hit.TopLeft.X != miss.TopLeft.X || hit.TopLeft.X < span.TopLeft.X+span.Width {
		t.Fatalf("misaligned guard or crossed activation: hit=%v, miss=%v, span=%v", hit.Box, miss.Box, span.Box)
	}
	if hit.TopLeft.Y < frame.TopLeft.Y+float64(frame.LabelDimensions.Height)+label.PADDING*2 {
		t.Fatalf("guard %v intrudes on the title of %v", hit.Box, frame.Box)
	}
}
