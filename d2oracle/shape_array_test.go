package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestShapeArrayEdits(t *testing.T) {
	set := func(key, value string) func(*d2graph.Graph) (*d2graph.Graph, error) {
		return func(g *d2graph.Graph) (*d2graph.Graph, error) { return d2oracle.Set(g, nil, key, nil, &value) }
	}
	remove := func(key string) func(*d2graph.Graph) (*d2graph.Graph, error) {
		return func(g *d2graph.Graph) (*d2graph.Graph, error) { return d2oracle.Delete(g, nil, key) }
	}
	rename := func(key, name string) func(*d2graph.Graph) (*d2graph.Graph, error) {
		return func(g *d2graph.Graph) (*d2graph.Graph, error) {
			g, _, err := d2oracle.Rename(g, nil, key, name)
			return g, err
		}
	}
	move := func(key, to string, descendants bool) func(*d2graph.Graph) (*d2graph.Graph, error) {
		return func(g *d2graph.Graph) (*d2graph.Graph, error) { return d2oracle.Move(g, nil, key, to, descendants) }
	}
	create := func(key string) func(*d2graph.Graph) (*d2graph.Graph, error) {
		return func(g *d2graph.Graph) (*d2graph.Graph, error) {
			g, _, err := d2oracle.Create(g, nil, key)
			return g, err
		}
	}
	for _, tc := range []struct {
		name, src string
		edit      func(*d2graph.Graph) (*d2graph.Graph, error)
		want      string
	}{
		// An override follows the array, which stays as written.
		{"set property", "[a; b; c]", set("b.shape", "circle"), "[a; b; c]\nb.shape: circle"},
		{"set shared property", "[a; b; c].shape: page", set("b.shape", "circle"), "[a; b; c].shape: page\nb.shape: circle"},
		{"set shared block", "[a; b]: {style.fill: red}", set("a.style.fill", "blue"), "[a; b]: {style.fill: red}\na.style.fill: blue"},
		{"set again", "[a; b].shape: page\nb.shape: circle", set("b.shape", "cloud"), "[a; b].shape: page\nb.shape: cloud"},
		{"set before array", "a.shape: page\n[a; b].shape: circle", set("a.shape", "cloud"), "a.shape: page\n[a; b].shape: circle\na.shape: cloud"},
		{"set label", "[a; b]: hi", set("a", "bye"), "[a; b]: hi\na: bye"},
		{"set nested label", "[a; b].label: hi", set("a", "bye"), "[a; b].label: hi\na.label: bye"},
		{"set own label", "a: {x}\n[b; a]", set("a", "hi"), "a: hi {x}\n[b; a]"},
		{"set shared child", "[a; b]: {x}", set("a.x.shape", "circle"), "[a; b]: {x}\na.x.shape: circle"},
		{"set shared option", "[a; b].layout: sequence {numbered: true}", set("a.layout.numbered", "false"), "[a; b].layout: sequence {numbered: true}\na.layout.numbered: false"},
		{"set shared connection", "[a; b]: {x -> y}", set("a.(x -> y)[0].style.stroke", "red"), "[a; b]: {x -> y}\na.(x -> y)[0].style.stroke: red"},
		{"create child", "[a; b]: {x}", create("a.y"), "[a; b]: {x}\na.y"},

		// The other shapes keep their array when one leaves it.
		{"delete", "[a; b; c; d]", remove("b"), "[a; c; d]"},
		{"delete from pair", "[a; b]: hi", remove("a"), "b: hi"},
		{"delete last", "[a;]\nb", remove("a"), "b"},
		{"delete shared property", "[a; b; c]: {shape: page; tooltip: x}", remove("b.shape"), "[a; c]: {shape: page; tooltip: x}\nb: {tooltip: x}"},
		{"delete shared child", "[a; b]: {x; y}", remove("a.x"), "b: {x; y}\na: {y}"},
		{"delete container", "[a; b]: {x}", remove("a"), "b: {x}\nx"},
		{"delete keeps order", "[a; a.x; b]: hi", remove("a"), "x: hi\nb: hi"},
		{"delete shared connection", "[a; b]: {x -> y}", remove("a.(x -> y)[0]"), "b: {x -> y}\na: {x; y}"},
		{"delete with comments", "[\n  a # first\n  # about b\n  b\n  c # last\n]: hi", remove("a"), "[\n  b\n  c # last\n]: hi\n# first\n# about b"},

		{"rename", "[a; b]: {x}\na -> b", rename("a", "z"), "[z; b]: {x}\nz -> b"},
		{"rename shared child", "[a; b]: {x; x -> y}", rename("a.x", "z"), "b: {x; x -> y}\na: {z; z -> y}"},
		{"rename shared path", "[a; b].x: hi", rename("a.x", "z"), "b.x: hi\na.z: hi"},
		{"rename shared parent", "[p.a; p.b]: hi", rename("p", "q"), "[q.a; q.b]: hi"},

		{"move out", "[a; b; c]: hi\nd", move("b", "d.b", true), "[a; c]: hi\n\nd: {\n  b: hi\n}"},
		{"move into item", "[a; b]: {x}\nc", move("c", "a.c", true), "b: {x}\na: {\n  x\n  c\n}"},

		{"near target", "[a; b].near: c\nc", remove("c"), "[a; b]"},
		{"near target of one shape", "a.near: c\nc", remove("c"), "a"},
		{"near target renamed", "[a; b].near: c\nc", rename("c", "z"), "[a; b].near: z\nz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
			require.NoError(t, err)
			edited, err := tc.edit(g)
			require.NoError(t, err)
			require.Equal(t, tc.want+"\n", d2format.Format(edited.AST))
		})
	}
}

func TestClearShapeArrayLabel(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("[a; b; c]: hi"), nil)
	require.NoError(t, err)
	g, err = d2oracle.Set(g, nil, "b", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "[a; c]: hi\nb\n", d2format.Format(g.AST))
}

func TestShapeArrayFailedEdit(t *testing.T) {
	const src = "[a; b]: hi {x}\n"
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	_, err = d2oracle.Delete(g, nil, "[a; b]")
	require.ErrorContains(t, err, "one shape at a time")
	_, _, err = d2oracle.Create(g, nil, "[c; d]")
	require.ErrorContains(t, err, "one shape at a time")
	_, err = d2oracle.Set(g, nil, "a.shape", nil, new("nope"))
	require.ErrorContains(t, err, "unknown shape")
	require.Equal(t, src, d2format.Format(g.AST))
}

func TestShapeArrayScenarioEdit(t *testing.T) {
	const base = "[a; b]: hi\n"
	compile := func() *d2graph.Graph {
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(base+"\nscenarios: {one: {[a; b].shape: circle}}"), nil)
		require.NoError(t, err)
		return g
	}
	board := []string{"one"}
	g, err := d2oracle.Set(compile(), board, "a.shape", nil, new("cloud"))
	require.NoError(t, err)
	require.Equal(t, "cloud", d2oracle.GetObj(g, board, "a").Shape.Value)
	require.Equal(t, "circle", d2oracle.GetObj(g, board, "b").Shape.Value)
	g, err = d2oracle.Delete(compile(), board, "a")
	require.NoError(t, err)
	require.Nil(t, d2oracle.GetObj(g, board, "a"))
	require.Equal(t, "circle", d2oracle.GetObj(g, board, "b").Shape.Value)
	// Moving into a shape that the board inherits must not edit the base.
	g, _, err = d2oracle.Create(compile(), board, "c")
	require.NoError(t, err)
	g, err = d2oracle.Move(g, board, "c", "a.c", true)
	require.NoError(t, err)
	require.NotNil(t, d2oracle.GetObj(g, board, "a.c"))
	require.Nil(t, d2oracle.GetObj(g, nil, "a.c"))
	require.True(t, strings.HasPrefix(d2format.Format(g.AST), base))
}

func TestShapeArrayLabelOnMixedCaseBoard(t *testing.T) {
	t.Parallel()
	const src = `a: root
layers.Build: {[a; b].label: shared}`
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	g, err = d2oracle.Set(g, []string{"build"}, "a", nil, new("updated"))
	require.NoError(t, err)
	require.Equal(t, "updated", d2oracle.GetObj(g, []string{"Build"}, "a").Label.Value)
	require.Equal(t, "shared", d2oracle.GetObj(g, []string{"Build"}, "b").Label.Value)
	require.Equal(t, "root", d2oracle.GetObj(g, nil, "a").Label.Value)
}
