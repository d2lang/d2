package d2cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
)

func TestJSONExport(t *testing.T) {
	dir := t.TempDir()
	const source = "a -> b"
	data, err := imageCLI(t, dir, source, "--layout=tala", "--stdout-format=json", "-")
	require.NoError(t, err)
	var diagram d2target.Diagram
	require.NoError(t, json.Unmarshal(data, &diagram))
	require.Len(t, diagram.Shapes, 2)
	a, b := diagram.Shapes[0], diagram.Shapes[1]
	require.Equal(t, "a", a.ID)
	require.Equal(t, "b", b.ID)
	require.Positive(t, a.Width)
	require.Positive(t, b.Height)
	require.NotEqual(t, a.Pos, b.Pos)
	require.Len(t, diagram.Connections, 1)
	edge := diagram.Connections[0]
	require.Equal(t, a.ID, edge.Src)
	require.Equal(t, b.ID, edge.Dst)
	require.GreaterOrEqual(t, len(edge.Route), 2)
	require.NotEqual(t, edge.Route[0], edge.Route[len(edge.Route)-1])

	output := filepath.Join(dir, "out", "diagram.json")
	stdout, err := imageCLI(t, dir, source, "--layout=tala", output)
	require.NoError(t, err)
	require.Empty(t, stdout)
	file, err := os.ReadFile(output)
	require.NoError(t, err)
	require.Equal(t, string(data), string(file))
}

func TestJSONBoards(t *testing.T) {
	const source = `vars.d2-config.animate-interval: 80ms
a.link: layers.detail
layers.detail: {
  x -> y
  layers.more: {z}
}`
	export := func(target string) *d2target.Diagram {
		t.Helper()
		data, err := imageCLI(t, t.TempDir(), source, "--layout=tala", "--target="+target, "--stdout-format=json", "-")
		require.NoError(t, err)
		var diagram d2target.Diagram
		require.NoError(t, json.Unmarshal(data, &diagram))
		return &diagram
	}
	all := export("*")
	require.Len(t, all.Shapes, 1)
	require.Equal(t, "root.layers.detail", all.Shapes[0].Link)
	require.Len(t, all.Layers, 1)
	require.Len(t, all.Layers[0].Layers, 1)
	require.Equal(t, "more", all.Layers[0].Layers[0].Name)

	detail := export("layers.detail")
	require.Equal(t, "detail", detail.Name)
	require.NotNil(t, detail.Config)
	require.Equal(t, new(int64(80)), detail.Config.AnimateInterval)
	require.Empty(t, detail.Layers)
	require.Len(t, detail.Connections, 1)
	require.NotEmpty(t, detail.Connections[0].Route)
}

func TestJSONWatchPreviewBoard(t *testing.T) {
	first := &d2target.Diagram{Name: "first"}
	root := &d2target.Diagram{
		IsFolderOnly: true,
		Layers:       []*d2target.Diagram{{IsFolderOnly: true, Steps: []*d2target.Diagram{first}}},
		Scenarios:    []*d2target.Diagram{{Name: "later"}},
	}
	require.Same(t, first, firstPreviewBoard(root))
	root.IsFolderOnly = false
	require.Same(t, root, firstPreviewBoard(root))
}

func TestJSONNestedRepeatedBoardName(t *testing.T) {
	const source = `layers.x: {outer; layers.x: {inner}}`
	for _, target := range []string{"x.x", "layers.x.x", "layers.x.layers.x", "X.X", "Layers.x.LAYERS.X"} {
		data, err := imageCLI(t, t.TempDir(), source, "--target="+target, "--stdout-format=json", "-")
		require.NoError(t, err)
		var diagram d2target.Diagram
		require.NoError(t, json.Unmarshal(data, &diagram))
		require.Len(t, diagram.Shapes, 1)
		require.Equal(t, "inner", diagram.Shapes[0].ID)
	}
}
