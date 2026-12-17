package d2lib

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
)

// drawnExtentSignature changes with the notes, marks and caption of a board,
// with whether d2 draws its shapes 3D or multiple, with whether its
// connection labels have a background and with the outlines of its arrowhead
// labels, and not with colors or with how a value is spelled.
func TestDrawnExtentSignature(t *testing.T) {
	const base = `a -> b: hi
a -> a: loop {target-arrowhead.label: one; source-arrowhead.label: two}
a.annotation: a note
annotation: a caption
`
	signature := func(src string) layoutInputSignature {
		t.Helper()
		g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		return drawnExtentSignature(g)
	}
	want := signature(base)
	for _, tc := range []struct {
		edit string
		same bool
	}{
		{edit: "a.annotation: another note"},
		{edit: "b.annotation: a note"},
		{edit: "a.annotation.near: bottom-center"},
		{edit: "a.annotation.shape: box"},
		{edit: "annotation: a longer caption"},
		{edit: "annotation: |md a [caption](a) |"},
		{edit: "(a -> b)[0].annotation: slow"},
		{edit: "(a -> b)[0].style.fill: transparent"},
		{edit: "style.fill: transparent"},
		{edit: "(a -> a)[0].target-arrowhead.style.stroke-width: 6"},
		{edit: "(a -> a)[0].target-arrowhead.style.stroke: transparent"},
		{edit: "(a -> a)[0].target-arrowhead.style.fill: yellow"},
		{edit: "(a -> a)[0].source-arrowhead.style.stroke-width: 6"},
		{edit: "a.style.3d: 1"},
		{edit: "a.style.3d: True"},
		{edit: "a.style.multiple: t"},
		{edit: "a.style.multiple: true"},
		{edit: "a.style.3d: false", same: true},
		{edit: "a.style.multiple: 0", same: true},
		{edit: "a.style.fill: red", same: true},
		{edit: "a.style.stroke: blue", same: true},
		{edit: "a.style.font-color: green", same: true},
		{edit: "a.style.opacity: 0.4", same: true},
		{edit: "a.annotation.style.stroke: red", same: true},
		{edit: "(a -> b)[0].style.fill: yellow", same: true},
		{edit: "(a -> b)[0].style.stroke: red", same: true},
		{edit: "(a -> a)[0].target-arrowhead.style.stroke: red", same: true},
		{edit: "style.fill: white", same: true},
	} {
		if got := signature(base + tc.edit + "\n"); (got == want) != tc.same {
			t.Errorf("%s: the signature stays the same: %v, want %v", tc.edit, got == want, tc.same)
		}
	}
}

// The label backgrounds and arrowhead label outlines that drawnExtentSignature
// writes are those that d2exporter draws.
func TestDrawnExtentSignatureFollowsTheExporter(t *testing.T) {
	const edges = `a -> b: plain
a -> b: yellow {style.fill: yellow}
a -> b: clear {style.fill: transparent}
a -> b: |md *marked*|
a -> b: |md *marked*| {style.fill: yellow}
a -> b: {source-arrowhead.label: one; target-arrowhead: {label: two; style.stroke-width: 4}}
a -> b: {source-arrowhead: {label: one; style.fill: yellow}; target-arrowhead: {label: two; style.stroke: transparent}}
a -> b: {source-arrowhead: {label: one; style.stroke: red; style.fill: yellow}; target-arrowhead: {label: two; style.stroke-width: 15}}
`
	for _, board := range []string{"", "style.fill: transparent\n", "style.fill: white\n"} {
		d, g, err := Compile(context.Background(), board+edges, previewOptions(t, nil, new(int)))
		if err != nil {
			t.Fatal(err)
		}
		clearBoard := g.Root.Style.Fill != nil && clearPaint(g.Root.Style.Fill.Value)
		conns := make(map[string]d2target.Connection, len(d.Connections))
		for _, c := range d.Connections {
			conns[c.ID] = c
		}
		for _, e := range g.Edges {
			c, ok := conns[e.AbsID()]
			if !ok {
				t.Fatalf("%sno connection %s", board, e.AbsID())
			}
			if got, want := labelBackground(e, clearBoard), c.Label != "" && c.Fill != ""; got != want {
				t.Errorf("%s%s: labelBackground is %v, and d2exporter draws one: %v", board, e.AbsID(), got, want)
			}
			for i, end := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
				want := 0.
				if end != nil && end.Label != "" && end.HasEndpointLabelStroke() {
					want = end.LabelStrokeWidth
				}
				if got := arrowheadLabelOutline([2]*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead}[i]); got != want {
					t.Errorf("%s%s: arrowhead label %d has an outline %v wide, and d2exporter draws %v", board, e.AbsID(), i, got, want)
				}
			}
		}
	}
}

// A layout of a board that TALA lays out by how tall d2 draws it
// (layout: hierarchical {orthogonal: false}) is marked
// (nestedhints.WithChangedDrawing) when d2 draws it on another board with
// other notes, label backgrounds or 3D shapes, or the board belongs to an
// animation.
func TestLayoutsDrawnOtherwiseAreMarked(t *testing.T) {
	const loops = "layout: hierarchical {orthogonal: false}\na.style.fill: yellow\na -> b: hi {style.fill: transparent}\nb -> b: loop {style.fill: yellow}\n"
	for _, tc := range []struct {
		name, src string
		animate   bool
		want      []bool
	}{
		{name: "colors", src: loops + "steps: {s1: {a.style.fill: red; (b -> b)[0].style.fill: red}}\n", want: []bool{false}},
		{name: "a note", src: loops + "steps: {s1: {a.annotation: a note}}\n", want: []bool{true}},
		{name: "a caption of a scenario", src: loops + "scenarios: {s1: {annotation: a caption}}\n", want: []bool{true}},
		{name: "a label background", src: loops + "steps: {s1: {(a -> b)[0].style.fill: yellow}}\n", want: []bool{true}},
		{name: "a 3D shape", src: loops + "steps: {s1: {a.style.3d: 1}}\n", want: []bool{true}},
		{name: "a step of a scenario", src: loops + "scenarios: {s1: {steps: {t1: {(a -> b)[0].style.fill: yellow}}}}\n", want: []bool{true}},
		{name: "the second step", src: loops + "steps: {s1: {c}; s2: {(a -> b)[0].style.fill: yellow}}\n", want: []bool{false, true}},
		{name: "a step laid out again", src: loops + "steps: {s1: {c; c.annotation: a note}}\n", want: []bool{false, false}},
		{name: "a layer", src: loops + "layers: {l1: {a -> b: hi; b -> b: loop; a.annotation: a note}}\n", want: []bool{false, false}},
		{name: "regular hierarchy", src: strings.Replace(loops, "false", "true", 1) + "steps: {s1: {a.annotation: a note}}\n", want: []bool{false}},
		{name: "no keyword", src: strings.Replace(loops, "layout: hierarchical {orthogonal: false}\n", "", 1) + "steps: {s1: {a.annotation: a note}}\n", want: []bool{false}},
		{name: "an animation", src: loops + "steps: {s1: {c}}\n", animate: true, want: []bool{true, true}},
		{name: "an animation of one board", src: loops, animate: true, want: []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marks []bool
			opts := previewOptions(t, nil, new(int))
			opts.LayoutResolver = func(string) (d2graph.LayoutGraph, error) {
				return func(ctx context.Context, g *d2graph.Graph) error {
					marks = append(marks, nestedhints.ChangesDrawing(ctx))
					return d2talalayout.DefaultLayout(ctx, g)
				}, nil
			}
			opts.AnimateTweens = &tc.animate
			if _, _, err := Compile(context.Background(), tc.src, opts); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(marks, tc.want) {
				t.Errorf("layouts marked %v, want %v", marks, tc.want)
			}
		})
	}
}

// d2lib tells the layout and the continuation of a board which board it
// follows, and what that board's layout left for the boards that follow it
// (nestedhints.WithPreviousBoard, nestedhints.WithBoardNote): a step follows
// the board before it, a scenario and its first step their parent. A board
// whose layout leaves no note passes none on. A board that draws the layout
// of the board it follows passes on that board's note, and its continuation
// gets none. A root, a layer and the boards of a compile without a
// continuation follow none.
func TestLayoutsKnowTheBoardTheyFollow(t *testing.T) {
	const keyword = "layout: hierarchical {orthogonal: false}\na -> b: hi\n"
	for _, tc := range []struct {
		name, src       string
		continued       bool
		silent          string // a board whose layout leaves no note
		laid, continues map[string]string
	}{
		{
			name: "steps", src: keyword + "steps: {s1: {c}; s2: {d}}\n", continued: true,
			laid:      map[string]string{"": "none", "s1": " from ", "s2": "s1 from s1"},
			continues: map[string]string{"s1": " from ", "s2": "s1 from s1"},
		},
		{
			name: "a step whose layout leaves no note", src: keyword + "steps: {s1: {c}; s2: {d}}\n", continued: true, silent: "s1",
			laid:      map[string]string{"": "none", "s1": " from ", "s2": "s1 from none"},
			continues: map[string]string{"s1": " from ", "s2": "s1 from none"},
		},
		{
			name: "a scenario", src: keyword + "scenarios: {x: {c; steps: {t1: {d}}}}\n", continued: true,
			laid:      map[string]string{"": "none", "x": " from ", "t1": "x from x"},
			continues: map[string]string{"x": " from ", "t1": "x from x"},
		},
		{
			name: "a step that draws the layout before it", src: keyword + "steps: {s1: {c.style.fill: yellow}; s2: {c.style.fill: red}; s3: {d}}\n", continued: true,
			laid:      map[string]string{"": "none", "s1": " from ", "s3": "s2 from s1"},
			continues: map[string]string{"s1": " from ", "s2": "s1 from none", "s3": "s2 from s1"},
		},
		{
			name: "a layer", src: keyword + "layers: {l: {c -> d}}\n", continued: true,
			laid: map[string]string{"": "none", "l": "none"}, continues: map[string]string{},
		},
		{
			name: "no continuation", src: keyword + "steps: {s1: {c}}\n",
			laid: map[string]string{"": "none", "s1": "none"}, continues: map[string]string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type follow struct {
				previous *d2graph.Graph
				note     any
			}
			laid, continues := map[*d2graph.Graph]follow{}, map[*d2graph.Graph]follow{}
			opts := previewOptions(t, nil, new(int))
			opts.LayoutResolver = func(string) (d2graph.LayoutGraph, error) {
				return func(ctx context.Context, g *d2graph.Graph) error {
					previous, note := nestedhints.PreviousBoard(ctx)
					laid[g] = follow{previous, note}
					if n := nestedhints.NoteOf(ctx); n != nil && (tc.silent == "" || g.Name != tc.silent) {
						n.Value = g
					}
					return d2talalayout.DefaultLayout(ctx, g)
				}, nil
			}
			if tc.continued {
				opts.LayoutContinuations = map[string]d2graph.LayoutContinuation{"tala": func(ctx context.Context, previous, current *d2graph.Graph) (bool, error) {
					followed, note := nestedhints.PreviousBoard(ctx)
					if followed != nil && followed != previous {
						t.Errorf("the continuation of %q follows %q, not %q", current.Name, followed.Name, previous.Name)
					}
					continues[current] = follow{followed, note}
					return d2talalayout.ContinueBoard(ctx, previous, current)
				}}
			}
			_, root, err := Compile(context.Background(), tc.src, opts)
			if err != nil {
				t.Fatal(err)
			}
			name := func(g any) string {
				switch g := g.(type) {
				case nil:
					return "none"
				case *d2graph.Graph:
					if g == root {
						return ""
					}
					return g.Name
				}
				return "?"
			}
			names := func(follows map[*d2graph.Graph]follow) map[string]string {
				m := map[string]string{}
				for g, f := range follows {
					if f.previous == nil {
						m[name(g)] = "none"
					} else {
						m[name(g)] = name(f.previous) + " from " + name(f.note)
					}
				}
				return m
			}
			if got := names(laid); !maps.Equal(got, tc.laid) {
				t.Errorf("the layouts follow %v, want %v", got, tc.laid)
			}
			if got := names(continues); !maps.Equal(got, tc.continues) {
				t.Errorf("the continuations follow %v, want %v", got, tc.continues)
			}
		})
	}
}

// The editor cache keys a board that TALA lays out by how tall d2 draws it on
// its notes, label backgrounds and 3D shapes too, so an edit to them lays it
// out again. An edit to its colors, or to the notes of a board without the
// keyword, replays its layout.
func TestLayoutCacheKeysOnWhatTALADrawsPastALayout(t *testing.T) {
	const keyword = "layout: hierarchical {orthogonal: false}\n"
	for _, tc := range []struct {
		name, src, edit string
		calls           int
	}{
		{name: "a note", src: keyword + "a -> b: hi\na.annotation: a note\n", edit: "a.annotation: another note", calls: 1},
		{name: "a label background", src: keyword + "a -> b: hi {style.fill: transparent}\n", edit: "(a -> b)[0].style.fill: yellow", calls: 1},
		{name: "a 3D shape", src: keyword + "a -> b: hi\na.style.3d: 0\n", edit: "a.style.3d: 1", calls: 1},
		{name: "a color", src: keyword + "a.style.fill: red\na -> b: hi\na.annotation: a note\n", edit: "a.style.fill: blue", calls: 0},
		{name: "a note without the keyword", src: "a -> b: hi\na.annotation: a note\n", edit: "a.annotation: another note", calls: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cache LayoutCache
			for i, src := range []string{tc.src, tc.src + tc.edit + "\n"} {
				calls := 0
				if _, _, err := Compile(context.Background(), src, previewOptions(t, &cache, &calls)); err != nil {
					t.Fatal(err)
				}
				if want := []int{1, tc.calls}[i]; calls != want {
					t.Errorf("revision %d: layout called %d times, want %d", i, calls, want)
				}
			}
		})
	}
}
