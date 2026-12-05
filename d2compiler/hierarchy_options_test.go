package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestHierarchyShapeOptions(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("", strings.NewReader(`
shape: hierarchy {orthogonal: false}
orthogonal: {a -> b}
plain: {shape: hierarchy; a -> b}
explicit_true: {shape: hierarchy {orthogonal: true}; a -> b}
dotted: {
  shape: hierarchy
  shape.orthogonal: false
  a -> b
}
reassigned: {
  shape: hierarchy {orthogonal: false}
  shape: rectangle
}
scenarios: {
  ortho: {
    shape.orthogonal: true
    dotted.shape.orthogonal: true
  }
}
`), nil)
	require.NoError(t, err)

	require.True(t, g.Root.IsNonOrthogonalHierarchy())
	require.Equal(t, &d2graph.HierarchyOptions{Orthogonal: false}, g.Root.Hierarchy)

	find := func(gr *d2graph.Graph, id string) *d2graph.Object {
		t.Helper()
		for _, obj := range gr.Objects {
			if obj.AbsID() == id {
				return obj
			}
		}
		t.Fatalf("object %q not found", id)
		return nil
	}

	plain := find(g, "plain")
	require.Nil(t, plain.Hierarchy)
	require.False(t, plain.IsNonOrthogonalHierarchy())

	explicitTrue := find(g, "explicit_true")
	require.Equal(t, &d2graph.HierarchyOptions{Orthogonal: true}, explicitTrue.Hierarchy)
	require.False(t, explicitTrue.IsNonOrthogonalHierarchy())

	dotted := find(g, "dotted")
	require.True(t, dotted.IsNonOrthogonalHierarchy())

	reassigned := find(g, "reassigned")
	require.Nil(t, reassigned.Hierarchy)
	require.False(t, reassigned.IsNonOrthogonalHierarchy())

	ordinaryNode := find(g, "orthogonal")
	require.Nil(t, ordinaryNode.Hierarchy)
	require.False(t, ordinaryNode.IsNonOrthogonalHierarchy())

	// Ensure HierarchyOptions survives graph serialization round-trips.
	raw, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var roundTripped d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(raw, &roundTripped))
	require.True(t, roundTripped.Root.IsNonOrthogonalHierarchy())
	require.Equal(t, &d2graph.HierarchyOptions{Orthogonal: false}, roundTripped.Root.Hierarchy)
	require.True(t, find(&roundTripped, "dotted").IsNonOrthogonalHierarchy())
	require.Equal(t, &d2graph.HierarchyOptions{Orthogonal: true}, find(&roundTripped, "explicit_true").Hierarchy)
	require.Nil(t, find(&roundTripped, "plain").Hierarchy)

	require.Len(t, g.Scenarios, 1)
	require.False(t, g.Scenarios[0].Root.IsNonOrthogonalHierarchy())
	require.Equal(t, &d2graph.HierarchyOptions{Orthogonal: true}, g.Scenarios[0].Root.Hierarchy)
	require.False(t, find(g.Scenarios[0], "dotted").IsNonOrthogonalHierarchy())
}

func TestHierarchyShapeOptionGlobsAndValidation(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("", strings.NewReader(`
plain: {shape: hierarchy}
direct: {shape: hierarchy {orthogonal: false}}
*: {&shape.orthogonal: true; style.stroke: red}
*: {&shape.orthogonal: false; style.stroke: blue}
`), nil)
	require.NoError(t, err)

	for _, obj := range g.Objects {
		switch obj.AbsID() {
		case "plain":
			require.NotNil(t, obj.Style.Stroke)
			require.Equal(t, "red", obj.Style.Stroke.Value)
		case "direct":
			require.NotNil(t, obj.Style.Stroke)
			require.Equal(t, "blue", obj.Style.Stroke.Value)
		}
	}

	invalidCases := []struct {
		src     string
		wantErr string
	}{
		{`shape: hierarchy {orthogonal: maybe}`, "hierarchy shape.orthogonal must be true or false"},
		{`shape: hierarchy {curved: true}`, `unknown hierarchy shape option "curved" (available: orthogonal)`},
		{`shape: rectangle {orthogonal: false}`, "reserved field shape does not accept composite"},
	}
	for _, tc := range invalidCases {
		_, _, err := d2compiler.Compile("", strings.NewReader(tc.src), nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), tc.wantErr)
	}
}
