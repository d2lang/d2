package d2oracle_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestEditKeepsInputGraph(t *testing.T) {
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("x\ny -> z\nlayers: {l: {q}}"), nil)
	require.NoError(t, err)
	want := d2format.Format(g.AST)

	v := "v"
	edits := map[string]func(*d2graph.Graph) error{
		"create": func(g *d2graph.Graph) error {
			_, _, err := d2oracle.Create(g, nil, "a")
			return err
		},
		"set": func(g *d2graph.Graph) error {
			_, err := d2oracle.Set(g, nil, "x.label", nil, &v)
			return err
		},
		"set_layer": func(g *d2graph.Graph) error {
			_, err := d2oracle.Set(g, []string{"l"}, "q.label", nil, &v)
			return err
		},
		"delete": func(g *d2graph.Graph) error {
			_, err := d2oracle.Delete(g, nil, "x")
			return err
		},
		"move": func(g *d2graph.Graph) error {
			_, err := d2oracle.Move(g, nil, "x", "y.x", false)
			return err
		},
		"rename": func(g *d2graph.Graph) error {
			_, _, err := d2oracle.Rename(g, nil, "x", "w")
			return err
		},
		"reconnect": func(g *d2graph.Graph) error {
			_, err := d2oracle.ReconnectEdge(g, nil, "(y -> z)[0]", go2.Pointer("x"), nil)
			return err
		},
	}

	var wg sync.WaitGroup
	for name, edit := range edits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, edit(g), name)
		}()
	}
	wg.Wait()
	require.Equal(t, want, d2format.Format(g.AST))
}
