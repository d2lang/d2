package d2oracle_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestEditScopedSequenceMessage(t *testing.T) {
	const source = `layout: sequence
f: {shape: edge-group {branched: true}
  one: {a -> b: One}
  two: {
    a -> b -> c: Chain
    a -> b: Two
    (a -> b)[1].style.stroke: red
    (* -> *)[*].style.stroke-dash: 2
  }
}
h: {shape: edge-group; a -> b: Three; (a -> b)[0].style.stroke: blue}
`
	compile := func() *d2graph.Graph {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	eq := func(g *d2graph.Graph, label, want string) {
		t.Helper()
		for _, e := range g.Edges {
			if e.Label.Value == label {
				got := ""
				if e.Style.Stroke != nil {
					got = e.Style.Stroke.Value
				}
				if got != want {
					t.Fatalf("%s stroke %q, want %q", label, got, want)
				}
				return
			}
		}
		t.Fatalf("missing message %q in %s", label, d2format.Format(g.AST))
	}
	g := compile()
	color := "green"
	g, err := d2oracle.Set(g, nil, "f.two.(a -> b)[1].style.stroke", nil, &color)
	if err != nil {
		t.Fatal(err)
	}
	eq(g, "One", "")
	eq(g, "Two", "green")
	eq(g, "Three", "blue")
	g, err = d2oracle.Delete(g, nil, "f.two.(a -> b)[1].style.stroke")
	if err != nil {
		t.Fatal(err)
	}
	eq(g, "Two", "")
	g = compile()
	var target string
	for _, e := range g.Edges {
		if e.Label.Value == "Chain" && e.Src.ID == "a" {
			target = e.AbsID()
		}
	}
	g, err = d2oracle.Delete(g, nil, target)
	if err != nil {
		t.Fatal(err)
	}
	eq(g, "One", "")
	eq(g, "Two", "red")
	eq(g, "Three", "blue")
	for _, e := range g.Edges {
		if e.Label.Value == "Chain" && (e.Src.ID != "b" || e.Dst.ID != "c") {
			t.Fatal("removed the wrong link from a chain")
		}
	}
	text := d2format.Format(g.AST)
	if strings.Contains(text, "[-1]") || !strings.Contains(text, "(* -> *)[*].style.stroke-dash: 2") {
		t.Fatal(text)
	}
	g, err = d2oracle.Delete(g, nil, "f.two.(a -> b)[0]")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 3 {
		t.Fatal(d2format.Format(g.AST))
	}
}

func TestEditMaterializedSequenceMessages(t *testing.T) {
	const frame = `shape: edge-group; a -> b: First; a -> b: Second`
	for _, tc := range []struct {
		name, source string
		board        []string
	}{
		{"layout", "layout: sequence\nf: @frame.d2\nh: @frame.d2", nil},
		{"import", "layout: sequence\nf: @frame.d2\nh: @frame.d2", nil},
		{"variable", "vars: {frame: {" + frame + "}}\nlayout: sequence\nf: ${frame}\nh: ${frame}", nil},
		{"spread", "vars: {frame: {" + frame + "}}\nlayout: sequence\nf: {...${frame}}\nh: {...${frame}}", nil},
		{"scenario", "layout: sequence\nf: {" + frame + "}\nh: {" + frame + "}\nscenarios: {demo: {}}", []string{"demo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := fstest.MapFS{"frame.d2": {Data: []byte(frame)}}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{FS: fs})
			if err != nil {
				t.Fatal(err)
			}
			g.FS = fs
			board := d2oracle.GetBoardGraph(g, tc.board)
			var graphID string
			for _, e := range board.Edges {
				if d2format.Format(e.SequenceKey) == "h.(a -> b)[1]" {
					graphID = e.AbsID()
				}
			}
			if graphID == "" {
				t.Fatal("missing materialized source address")
			}
			val := "green"
			if tc.name == "variable" || tc.name == "spread" {
				before := d2format.Format(g.AST)
				if _, err := d2oracle.Set(g, tc.board, graphID+".style.stroke", nil, &val); !errors.As(err, &d2oracle.OutsideScopeError{}) {
					t.Fatalf("unexpected result of styling a template edge: %v", err)
				}
				if _, err := d2oracle.Delete(g, tc.board, graphID+".style.stroke"); !errors.As(err, &d2oracle.OutsideScopeError{}) {
					t.Fatalf("unexpected result of resetting a template edge style: %v", err)
				}
				if tc.name == "variable" {
					if _, err := d2oracle.Delete(g, tc.board, graphID); !errors.As(err, &d2oracle.OutsideScopeError{}) {
						t.Fatalf("unexpected result of deleting from a direct substitution: %v", err)
					}
					if got := d2format.Format(g.AST); got != before {
						t.Fatalf("refused edit changed source: %s", got)
					}
					return
				}
			} else {
				g, err = d2oracle.Set(g, tc.board, graphID+".style.stroke", nil, &val)
				if err != nil {
					t.Fatal(err)
				}
				board = d2oracle.GetBoardGraph(g, tc.board)
				for _, e := range board.Edges {
					if (e.Style.Stroke != nil) != (e.AbsID() == graphID) {
						t.Fatalf("styled wrong message: %s", d2format.Format(g.AST))
					}
				}
			}
			g, err = d2oracle.Delete(g, tc.board, graphID)
			if err != nil {
				t.Fatal(err)
			}
			board = d2oracle.GetBoardGraph(g, tc.board)
			if len(board.Edges) != 3 {
				t.Fatalf("expected three messages after deletion: %s", d2format.Format(g.AST))
			}
			last := d2format.Format(g.AST)
			if !strings.Contains(last, "h.(a -> b)[1]: null") {
				t.Fatal(last)
			}
			if tc.board != nil && len(g.Edges) != 4 {
				t.Fatal("editing inherited messages changed original board")
			}
		})
	}
}

func TestScopedSequenceEditingEntryPoints(t *testing.T) {
	const source = `layout: sequence
f: {shape: edge-group; a -> b: First}
h: {shape: edge-group; a -> b: Second}
c
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	const target = "h.(a -> b)[0]"
	e := d2oracle.GetEdge(g, nil, target)
	if e == nil || e.Label.Value != "Second" {
		t.Fatal("missing scoped message")
	}
	stroke := "gold"
	g, err = d2oracle.Set(g, nil, target+".style.stroke", nil, &stroke)
	if err != nil {
		t.Fatal(err)
	}
	text := d2format.Format(g.AST)
	if !strings.Contains(text, "a -> b: Second {style.stroke: gold}") || strings.Contains(text, "[0]") {
		t.Fatal(text)
	}
	createG, createKey, err := d2oracle.Create(g, nil, "h.(a -> b)")
	if err != nil {
		t.Fatal(err)
	}
	if createKey != "h.(a -> b)[1]" || d2oracle.GetEdge(createG, nil, createKey) == nil {
		t.Fatalf("%s: %s", createKey, d2format.Format(createG.AST))
	}
	dst := "c"
	graphID := e.AbsID()
	a, err := d2oracle.ReconnectEdgeIDDeltas(g, nil, target, nil, &dst)
	if err != nil {
		t.Fatal(err)
	}
	b, err := d2oracle.ReconnectEdgeIDDeltas(g, nil, graphID, nil, &dst)
	if err != nil || !reflect.DeepEqual(a, b) || a[graphID] != "h.(a -> c)[0]" {
		t.Fatalf("reconnect deltas %v %v %v", a, b, err)
	}
	a, err = d2oracle.DeleteIDDeltas(g, nil, "f.(a -> b)[0]")
	if err != nil || len(a) != 0 {
		t.Fatalf("delete deltas %v %v", a, err)
	}
	g, err = d2oracle.ReconnectEdge(g, nil, target, nil, &dst)
	if err != nil {
		t.Fatal(err)
	}
	if got := d2oracle.GetEdge(g, nil, "h.(a -> c)[0]"); got == nil || got.Label.Value != "Second" || got.Style.Stroke == nil || got.Style.Stroke.Value != "gold" {
		t.Fatal(d2format.Format(g.AST))
	}
}

func TestReconnectScopedSequenceIndexes(t *testing.T) {
	const source = `layout: sequence
f: {shape: edge-group; a -> c: Existing; a -> b: First; a -> b: Second; (b <- a)[1].style.stroke: gold; a -> c: Tail; (a -> c)[1].style.stroke: purple; (* -> *)[*].style.bold: true}
`
	for _, id := range []string{"f.(a -> b)[0]", "f.(b <- a)[1]"} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		before := map[string]string{}
		for _, e := range g.Edges {
			before[e.Label.Value] = e.AbsID()
		}
		dst := "c"
		deltas, err := d2oracle.ReconnectEdgeIDDeltas(g, nil, id, nil, &dst)
		if err != nil {
			t.Fatal(err)
		}
		g, err = d2oracle.ReconnectEdge(g, nil, id, nil, &dst)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range g.Edges {
			expected := before[e.Label.Value]
			if d, ok := deltas[expected]; ok {
				expected = d
			}
			if e.AbsID() != expected {
				t.Fatalf("wrong delta for %s: expected %q, got %q", e.Label.Value, expected, e.AbsID())
			}
			want := map[string]string{"Tail": "purple", "Second": "gold"}[e.Label.Value]
			if want != "" && (e.Style.Stroke == nil || e.Style.Stroke.Value != want) {
				t.Fatalf("incorrect style on %s: %s", e.Label.Value, d2format.Format(g.AST))
			}
		}
		if !strings.Contains(d2format.Format(g.AST), "(* -> *)[*].style.bold: true") {
			t.Fatal(d2format.Format(g.AST))
		}
	}
}

func TestReconnectAcrossSequenceFrames(t *testing.T) {
	const source = `layout: sequence
f: {shape: edge-group; a -> c: Earlier}
a -> b: Moving
h: {shape: edge-group; a -> c: Latest}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	dst := "c"
	deltas, err := d2oracle.ReconnectEdgeIDDeltas(g, nil, "(a -> b)[0]", nil, &dst)
	if err != nil {
		t.Fatal(err)
	}
	g, err = d2oracle.ReconnectEdge(g, nil, "(a -> b)[0]", nil, &dst)
	if err != nil {
		t.Fatal(err)
	}
	e := d2oracle.GetEdge(g, nil, deltas["(a -> b)[0]"])
	if len(deltas) != 1 || e == nil || e.Label.Value != "Moving" {
		t.Fatalf("incorrect deltas %v for %s", deltas, d2format.Format(g.AST))
	}
}

func TestSequenceFrameObjectEdits(t *testing.T) {
	compile := func(t *testing.T, source string) *d2graph.Graph {
		t.Helper()
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	t.Run("move participant in nested diagram", func(t *testing.T) {
		g := compile(t, "seq: {layout: sequence; svc: {shape: actor-group}; g: {shape: edge-group; a.s -> b: Hi}; g.(a.s -> b)[0].style.stroke: red}")
		for _, move := range []struct{ from, to, want string }{
			{"seq.a", "seq.svc.worker", "seq.g.(svc.worker.s -> b)[0]"},
			{"seq.svc.worker", "seq.a", "seq.g.(a.s -> b)[0]"},
		} {
			var err error
			g, err = d2oracle.Move(g, nil, move.from, move.to, true)
			if err != nil {
				t.Fatal(err)
			}
			e := d2oracle.GetEdge(g, nil, move.want)
			if e == nil || e.Style.Stroke == nil || e.Label.Value != "Hi" {
				t.Fatal(d2format.Format(g.AST))
			}
		}
	})
	t.Run("unwrap frame with indexed messages", func(t *testing.T) {
		g := compile(t, "layout: sequence\na -> b: root\ng: {shape: edge-group; a -> b: frame; (a -> b)[0].style.stroke: red}\n(a -> b)[0].style.stroke: blue\ng.(a -> b)[0].style.stroke-dash: 3")
		g, err := d2oracle.Delete(g, nil, "g")
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"root": "blue", "frame": "red"}
		if len(g.Edges) != 2 {
			t.Fatal(d2format.Format(g.AST))
		}
		for _, e := range g.Edges {
			if e.Style.Stroke == nil || e.Style.Stroke.Value != want[e.Label.Value] || (e.Style.StrokeDash != nil) != (e.Label.Value == "frame") {
				t.Fatal(d2format.Format(g.AST))
			}
		}
	})
	t.Run("delete branch", func(t *testing.T) {
		g := compile(t, "layout: sequence\nf: {shape: edge-group {branched: true}; yes: {a -> b: Yes}; no: {a -> b: No}}")
		deltas, err := d2oracle.DeleteIDDeltas(g, nil, "f.yes")
		if err != nil || len(deltas) != 0 {
			t.Fatalf("delete branch deltas: %v, %v", deltas, err)
		}
		g, err = d2oracle.Delete(g, nil, "f.yes")
		if err != nil || len(g.Edges) != 1 || g.Edges[0].Label.Value != "No" {
			t.Fatalf("after delete: %v, err %v", g, err)
		}
	})
	t.Run("delete actor and owned timeline items", func(t *testing.T) {
		g := compile(t, "layout: sequence\ng: {shape: edge-group; a.s -> b: Gone; a.n: Hi {shape: page}}\nb -> c: Kept")
		g, err := d2oracle.Delete(g, nil, "a")
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Edges) != 1 || g.Edges[0].Label.Value != "Kept" || len(g.Objects) != 3 {
			t.Fatal(d2format.Format(g.AST))
		}
	})
	t.Run("created actor gets shared graph ID", func(t *testing.T) {
		g := compile(t, "seq: {layout: sequence; f: {shape: edge-group; a -> b}; c}")
		for _, tt := range []struct{ requested, want string }{{"seq.f.x", "seq.x"}, {"seq.f.a", "seq.a 2"}} {
			var got string
			var err error
			g, got, err = d2oracle.Create(g, nil, tt.requested)
			if err != nil || got != tt.want {
				t.Fatalf("create %s: %s, %v", tt.requested, got, err)
			}
		}
		got, err := d2oracle.ReparentIDDelta(g, nil, "seq.c", "seq.f")
		if got != "seq.c" || err != nil {
			t.Fatalf("%q, %v", got, err)
		}
		deltas, err := d2oracle.MoveIDDeltas(g, "seq.c", "seq.f.c", true)
		if len(deltas) != 0 || err != nil {
			t.Fatalf("%v, %v", deltas, err)
		}
		g, err = d2oracle.Move(g, nil, "seq.c", "seq.f.c", true)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := g.Root.HasChild([]string{"seq", "c"}); !ok {
			t.Fatal(d2format.Format(g.AST))
		}
	})
	t.Run("clear incompatible shape options", func(t *testing.T) {
		for _, source := range []string{
			"layout: sequence\nx: {shape: edge-group {branched: true}; shape.numbered: true}",
			"layout: sequence\nx.shape: edge-group\nx.shape.branched: true",
			"layout: sequence\nx: {shape: edge-group {branched: true}}",
		} {
			g := compile(t, source)
			value := "rectangle"
			g, err := d2oracle.Set(g, nil, "x.shape", nil, &value)
			if err != nil {
				t.Fatal(err)
			}
			if got := d2format.Format(g.AST); strings.Contains(got, "branched") || strings.Contains(got, "numbered") || !strings.Contains(got, "rectangle") {
				t.Fatal(got)
			}
		}
	})
}

func TestSequenceLabelAfterStyleReset(t *testing.T) {
	for _, tc := range []struct{ source, edge string }{
		{"layout: sequence\na -> b: Old {style.stroke: red}", "(a -> b)[0]"},
		{"layout: sequence\ng: @frame", "g.(a -> b)[0]"},
	} {
		fs := fstest.MapFS{"frame.d2": {Data: []byte("shape: edge-group\na -> b: Old {style.stroke: red}")}}
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{FS: fs})
		if err != nil {
			t.Fatal(err)
		}
		g, err = d2oracle.Delete(g, nil, tc.edge+".style.stroke")
		if err != nil {
			t.Fatal(err)
		}
		label := "Updated"
		g, err = d2oracle.Set(g, nil, tc.edge, nil, &label)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Edges) != 1 || g.Edges[0].Style.Stroke != nil || g.Edges[0].Label.Value != label {
			t.Fatal(d2format.Format(g.AST))
		}
	}
}

// The editor's selection after an operation should refer to the same message
// as before. This exercises frame reparenting as well as participant renames.
func TestScopedSequenceIDChanges(t *testing.T) {
	const source = `seq: {
	layout: sequence
	svc: {shape: actor-group; x}
	a -> b: Before
	f: {shape: edge-group; a.s -> b: Active; a -> b: Framed; nested: {shape: edge-group; b -> a: Nested}}
	a -> b: After
}`
	for _, op := range []string{"rename participant", "rename frame", "rename diagram", "move participant", "unwrap frame"} {
		t.Run(op, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), nil)
			if err != nil {
				t.Fatal(err)
			}
			before := make(map[string]string)
			for _, e := range g.Edges {
				before[e.Label.Value] = e.AbsID()
			}
			var deltas map[string]string
			switch op {
			case "move participant":
				deltas, err = d2oracle.MoveIDDeltas(g, "seq.a", "seq.svc.worker", true)
				if err == nil {
					g, err = d2oracle.Move(g, nil, "seq.a", "seq.svc.worker", true)
				}
			case "unwrap frame":
				deltas, err = d2oracle.DeleteIDDeltas(g, nil, "seq.f")
				if err == nil {
					g, err = d2oracle.Delete(g, nil, "seq.f")
				}
			default:
				obj := map[string]string{"rename participant": "seq.a", "rename frame": "seq.f", "rename diagram": "seq"}[op]
				deltas, err = d2oracle.RenameIDDeltas(g, nil, obj, "renamed")
				if err == nil {
					g, _, err = d2oracle.Rename(g, nil, obj, "renamed")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range g.Edges {
				old := before[e.Label.Value]
				want := old
				if next, ok := deltas[old]; ok {
					want = next
				}
				if want != e.AbsID() {
					t.Errorf("%s: %q should become %q, predicted %q", e.Label.Value, old, e.AbsID(), want)
				}
			}
		})
	}
}

func TestSequenceIDDeltas(t *testing.T) {
	const nested = `c: {
  layout: sequence
  alice -> bob: one
  alice.s -> alice.t: two
  g: {shape: edge-group; alice -> bob: three}
}
c.alice -> k: four
k.x`
	// Only the diagram itself can move when its children are ordinary
	// graph objects after the move. An edge group needs its timeline.
	const plain = `c: {layout: sequence; alice -> bob: one; alice.s -> alice.t: two}
c.alice -> k: four
k.x`
	// Blocks that hold a participant of their own.
	const blocks = `c: {
  layout: sequence
  alice -> bob: one
  retry: {shape: edge-group; alice -> cache: two; cache.s -> alice: three; alice -> bob: four}
  outer: {shape: edge-group; inner: {shape: edge-group; alice -> disk: five}}
}`
	const chat = `chat: {layout: sequence; alice -> bob: one; alice.s -> alice.t: two}
other.alice`
	const frames = `layout: sequence
shop: {shape: actor-group; orders; stock}
shop.orders -> shop.stock: one
hold: {
  shape: edge-group
  shop.orders -> shop.stock: two
  (shop.orders -> shop.stock)[0].style.stroke: red
  inner: {shape: edge-group; shop.stock <- shop.orders: three; a -> b: four}
}
shop.orders -> shop.stock: five`
	t.Run("participant cannot leave timeline", func(t *testing.T) {
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(nested), nil)
		require.NoError(t, err)
		_, err = d2oracle.Move(g, nil, "c.bob", "k.bob", true)
		require.ErrorContains(t, err, "cannot move a connected sequence participant outside its diagram")
	})
	for _, tc := range []struct {
		src, from, to string // Delete from if to is empty.
		descendants   bool
	}{
		{nested, "c", "calls", true},
		{nested, "c.g", "c.group", true},
		{nested, "c.alice", "c.carol", true},
		{nested, "c.alice.s", "c.alice.span", true},
		{nested, "k", "phone", true},
		{nested, "c", "k.c", true},
		{plain, "c", "k.c", false},
		{plain, "c", "", false},
		{nested, "c.alice", "", false},
		{nested, "c.bob", "c.worker", true},
		{nested, "c.bob", "c.alice.bob", true},
		{"p: {" + plain + "}", "p.c", "", false},
		{"p: {" + nested + "}", "p", "", false},
		{"p: {" + plain + "}; q.z", "p.c", "q.c", false},
		{blocks, "c.retry", "c.again", true},
		{blocks, "c.outer", "c.again", true},
		{blocks, "c.outer.inner", "c.outer.again", true},
		{blocks, "c", "calls", true},
		{chat, "chat", "", false},
		{chat, "chat", "other.chat", false},
		{chat, "chat", "other.chat", true},
		{"p: {" + chat + "}; p.alice", "p.chat", "", false},
		{frames, "hold", "", false},
		{frames, "hold.inner", "", false},
		{frames, "hold.inner", "inner", false},
	} {
		t.Run(fmt.Sprintf("%.12q %s to %s %t", tc.src, tc.from, tc.to, tc.descendants), func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
			require.NoError(t, err)
			want := make(map[string]string)
			red := ""
			for _, e := range g.Edges {
				want[e.Label.Value] = e.SourceID()
				if e.Style.Stroke != nil {
					red = e.Label.Value
				}
			}
			var deltas map[string]string
			if tc.to == "" {
				deltas, err = d2oracle.DeleteIDDeltas(g, nil, tc.from)
				require.NoError(t, err)
				g, err = d2oracle.Delete(g, nil, tc.from)
			} else {
				deltas, err = d2oracle.MoveIDDeltas(g, tc.from, tc.to, tc.descendants)
				require.NoError(t, err)
				g, err = d2oracle.Move(g, nil, tc.from, tc.to, tc.descendants)
			}
			require.NoError(t, err)
			got := make(map[string]string)
			for _, e := range g.Edges {
				got[e.Label.Value] = e.SourceID()
				require.Equal(t, e.Label.Value == red, e.Style.Stroke != nil, "the style moved")
			}
			for label, id := range want {
				if next, ok := deltas[id]; ok {
					want[label] = next
				} else if _, ok := got[label]; !ok {
					delete(want, label) // Deleted with its participant.
				}
			}
			require.Equal(t, got, want)
		})
	}
}

func TestFrameInsertionPreservesRootMessageID(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("layout: sequence\ng: {shape: edge-group; a -> b: Framed}\na -> b: Root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(a -> b)[1]", "g.(a -> b)[1]"} {
		if e := d2oracle.GetEdge(g, nil, want); e != nil {
			t.Fatalf("unexpected message %s", want)
		}
		scope := strings.TrimSuffix(want, "[1]")
		next, got, err := d2oracle.Create(g, nil, scope)
		if err != nil || got != want {
			t.Fatalf("create %s returned %q, %v", scope, got, err)
		}
		if e := d2oracle.GetEdge(next, nil, "(a -> b)[0]"); e == nil || e.Label.Value != "Root" {
			t.Fatal("lost root message")
		}
	}
}
