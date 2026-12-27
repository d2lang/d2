package d2compiler_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
)

var sourcePosition = regexp.MustCompile(`"range":"[^"]*"|"sequenceOrder":\[[^\]]*\]`)

// describe lists everything that is drawn, without source positions.
func describe(t *testing.T, g *d2graph.Graph) string {
	t.Helper()
	var sb strings.Builder
	add := func(id string, attrs d2graph.Attributes) {
		b, err := json.Marshal(attrs)
		require.NoError(t, err)
		fmt.Fprintf(&sb, "%s %s\n", id, sourcePosition.ReplaceAll(b, nil))
	}
	add("root", g.Root.Attributes)
	for _, o := range g.Objects {
		add(o.AbsID(), o.Attributes)
	}
	for _, e := range g.Edges {
		add(e.AbsID(), e.Attributes)
	}
	for _, boards := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps} {
		for _, board := range boards {
			fmt.Fprintf(&sb, "board %s\n%s", board.Name, describe(t, board))
		}
	}
	return sb.String()
}

func TestKeyArrays(t *testing.T) {
	fs := fstest.MapFS{"part.d2": {Data: []byte("[x; y]: {shape: circle}\nx -> y")}}
	for _, tc := range []struct{ name, src, want string }{
		{"names", "[apple; melon]", "apple; melon"},
		{"single", "[apple;]", "apple"},
		{"label", "[a; b]: fruit", "a: fruit; b: fruit"},
		{"block", "[a; b]: fruit {style.fill: red; shape: circle}", "a: fruit {style.fill: red; shape: circle}; b: fruit {style.fill: red; shape: circle}"},
		{"no colon", "[a; b] {shape: circle}", "a: {shape: circle}; b: {shape: circle}"},
		{"property", "[a; b].style.fill: red", "a.style.fill: red; b.style.fill: red"},
		{"child", "[a; b].core: hi", "a.core: hi; b.core: hi"},
		{"null", "a; b; c; [a; b]: null", "a; b; c; a: null; b: null"},
		{"paths", "[x.a; y.b; 'x.a'; \"p;q\"]: hi", "x.a: hi; y.b: hi; 'x.a': hi; \"p;q\": hi"},
		{"container", "x: {[a; b]: {c}}", "x: {a: {c}; b: {c}}"},
		{"parent", "x: {[_.a; b]: hi}", "x: {_.a: hi; b: hi}"},
		{"nested", "[a; b]: {[c; d]: {e}; c -> d}", "a: {c: {e}; d: {e}; c -> d}; b: {c: {e}; d: {e}; c -> d}"},
		{"connections", "[a; b]: {x -> [y; z]: go}\n(a.x -> a.y)[0]: stop", "a: {x -> y: go; x -> z: go}; b: {x -> y: go; x -> z: go}\n(a.x -> a.y)[0]: stop"},
		{"repeated", "[a; a]: {x -> y}", "a: {x -> y}; a: {x -> y}"},
		{"last wins", "[a; b].shape: circle; a.shape: cloud; [b; a.c].shape: page", "a.shape: circle; b.shape: circle; a.shape: cloud; b.shape: page; a.c.shape: page"},
		{"order", "z -> b; [b; a]; c", "z -> b; b; a; c"},
		{"globs", "ab; ac; b; [a*; b].style.fill: red", "ab; ac; b; a*.style.fill: red; b.style.fill: red"},
		{"outer globs", "**.style.fill: red; [a; b]: {c}", "**.style.fill: red; a: {c}; b: {c}"},
		{"classes", "classes: {hot.style.fill: red}; [a; b].class: hot; [c; d]: {class: [hot]}", "classes: {hot.style.fill: red}; a.class: hot; b.class: hot; c: {class: [hot]}; d: {class: [hot]}"},
		{"variables", "vars: {v: hi; m: {shape: circle}}; [a; b]: ${v}; [c; d]: {...${m}}", "vars: {v: hi; m: {shape: circle}}; a: ${v}; b: ${v}; c: {...${m}}; d: {...${m}}"},
		{"import", "[east; west]: @part", "east: @part; west: @part"},
		{"scenarios", "[a; b]; scenarios: {hot: {[b; c].style.fill: red}}", "a; b; scenarios: {hot: {b.style.fill: red; c.style.fill: red}}"},
		{"grid", "g: {layout: grid {rows: 2}; [a; b; c; d]: {width: 40}}", "g: {layout: grid {rows: 2}; a: {width: 40}; b: {width: 40}; c: {width: 40}; d: {width: 40}}"},
		{"sequence", "layout: sequence; [a; b]: {shape: person}; a -> b", "layout: sequence; a: {shape: person}; b: {shape: person}; a -> b"},
		{"table", "[a; b]: {shape: sql-table; id: int}", "a: {shape: sql-table; id: int}; b: {shape: sql-table; id: int}"},
		{"near", "[a; b].near: top-center", "a.near: top-center; b.near: top-center"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compile := func(src string) *d2graph.Graph {
				g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: fs})
				require.NoError(t, err)
				return g
			}
			g := compile(tc.src)
			require.Equal(t, describe(t, compile(tc.want)), describe(t, g))
			// Compiling leaves the arrays in the source.
			formatted := d2format.Format(g.AST)
			require.Contains(t, formatted, "[")
			require.Equal(t, describe(t, g), describe(t, compile(formatted)))
		})
	}
}

func TestKeyArrayDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, message string }{
		{"[a; b].style.fill: nope", `expected "fill" to be a valid named color`},
		{"[a; b]: {shape: nope}", `unknown shape "nope"`},
	} {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
		require.Error(t, err)
		// Report the shared value once, not for every shape.
		require.Equal(t, 1, strings.Count(err.Error(), tc.message), err.Error())
	}
}

func TestKeyArrayLimits(t *testing.T) {
	compile := func(src string) error {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), &d2compiler.CompileOptions{MaxVariableExpansion: 1000})
		return err
	}
	require.NoError(t, compile("[a; b]: {[c; d]: {e}}"))
	require.ErrorContains(t, compile("[a; b]: "+strings.Repeat("x", 1000)), "test.d2:1:1: array expansion exceeds the shared copy limit")
	// Nested arrays multiply. Stop before building every copy.
	src := "x"
	for range 30 {
		src = "[a; b]: {" + src + "}"
	}
	require.ErrorContains(t, compile(src), "array expansion exceeds the shared copy limit")
}
