package d2oracle_test

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestConcurrentEdits(t *testing.T) {
	const source = `x: 'hello'
y -> z
box: {a -> b}
chain.b -> chain.c -> chain.d -> chain.b
[p; q]: together
layers: {detail: { ...@child }}
`
	files := fstest.MapFS{"child.d2": {Data: []byte("node")}}
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	// Capture the freshly parsed tree before even calling Format. A text
	// round trip can't detect changes to fields like SingleQuotedString.Raw.
	ast := g.AST
	before, err := json.Marshal(ast)
	require.NoError(t, err)
	board := []string{"detail"}

	t.Run("shared graph", func(t *testing.T) {
		for _, tc := range []struct {
			name, want string
			edit       func() (*d2graph.Graph, error)
		}{
			{"create", "added", func() (*d2graph.Graph, error) {
				result, _, err := d2oracle.Create(g, nil, "added")
				return result, err
			}},
			{"create edge", "x -> y", func() (*d2graph.Graph, error) {
				result, _, err := d2oracle.Create(g, nil, "x -> y")
				return result, err
			}},
			{"set", "y: one", func() (*d2graph.Graph, error) {
				return d2oracle.Set(g, nil, "y", nil, new("one"))
			}},
			{"set again", "y: two", func() (*d2graph.Graph, error) {
				return d2oracle.Set(g, nil, "y", nil, new("two"))
			}},
			{"clear array label", "q: together", func() (*d2graph.Graph, error) {
				return d2oracle.Set(g, nil, "p", nil, nil)
			}},
			{"board override", "node: local", func() (*d2graph.Graph, error) {
				return d2oracle.Set(g, board, "node", nil, new("local"))
			}},
			{"delete", "\na -> b", func() (*d2graph.Graph, error) {
				return d2oracle.Delete(g, nil, "box")
			}},
			{"delete in chain", "\nchain.d -> chain.b\n", func() (*d2graph.Graph, error) {
				return d2oracle.Delete(g, nil, "chain.c")
			}},
			{"rename", "renamed: {a -> b}", func() (*d2graph.Graph, error) {
				result, _, err := d2oracle.Rename(g, nil, "box", "renamed")
				return result, err
			}},
			{"move", "x: 'hello' {", func() (*d2graph.Graph, error) {
				return d2oracle.Move(g, nil, "box", "x.box", true)
			}},
			{"reconnect", "y -> x", func() (*d2graph.Graph, error) {
				return d2oracle.ReconnectEdge(g, nil, "(y -> z)[0]", nil, new("x"))
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				out, err := tc.edit()
				require.NoError(t, err)
				require.NotSame(t, g, out)
				require.NotSame(t, ast, out.AST)
				require.Contains(t, d2format.Format(out.AST), tc.want)
			})
		}
		t.Run("rejected edit", func(t *testing.T) {
			t.Parallel()
			_, err := d2oracle.Set(g, nil, "x.shape", nil, new("unknown-shape"))
			require.ErrorContains(t, err, "unknown shape")
		})
		for i := 0; i < 2; i++ {
			t.Run("preview", func(t *testing.T) {
				t.Parallel()
				require.Equal(t, files, d2oracle.GetBoardGraph(g, board).FS)
				move, err := d2oracle.MoveIDDeltas(g, "box", "x.box", true)
				require.NoError(t, err)
				require.Equal(t, "x.box.a", move["box.a"])
				rename, err := d2oracle.RenameIDDeltas(g, nil, "box", "renamed")
				require.NoError(t, err)
				require.Equal(t, "renamed.b", rename["box.b"])
				del, err := d2oracle.DeleteIDDeltas(g, nil, "box")
				require.NoError(t, err)
				require.Equal(t, "a", del["box.a"])
				id, err := d2oracle.ReparentIDDelta(g, nil, "box", "y")
				require.NoError(t, err)
				require.Equal(t, "y.box", id)
			})
		}
	})
	require.Same(t, ast, g.AST)
	after, err := json.Marshal(g.AST)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestConcurrentSetEmptyGraph(t *testing.T) {
	g, _, err := d2compiler.Compile("empty.d2", strings.NewReader(""), nil)
	require.NoError(t, err)
	t.Run("shared graph", func(t *testing.T) {
		for _, key := range []string{"a", "b"} {
			t.Run(key, func(t *testing.T) {
				t.Parallel()
				out, err := d2oracle.Set(g, nil, key, nil, new("val"))
				require.NoError(t, err)
				require.Equal(t, key+": val\n", d2format.Format(out.AST))
			})
		}
	})
	require.Empty(t, g.AST.Nodes)
}
