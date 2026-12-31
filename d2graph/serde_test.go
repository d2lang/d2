package d2graph_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2themes"
)

func TestSerialization(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("", strings.NewReader("a.a.b -> a.a.c"), nil)
	assert.Nil(t, err)

	asserts := func(g *d2graph.Graph) {
		a := g.Root.ChildrenArray[0]
		a_a := a.ChildrenArray[0]

		assert.Equal(t, 4, len(g.Objects))
		assert.Equal(t, 1, len(g.Root.ChildrenArray))
		assert.Equal(t, 1, len(a.ChildrenArray))
		assert.Equal(t, 2, len(a_a.ChildrenArray))
		assert.Equal(t, a, a_a.Parent)
		assert.Equal(t, g.Root, a.Parent)

		assert.Contains(t, a.Children, "a")
		assert.Contains(t, a_a.Children, "b")
		assert.Contains(t, a_a.Children, "c")

		assert.Equal(t, 1, len(g.Edges))
		assert.Equal(t, "b", g.Edges[0].Src.ID)
		assert.Equal(t, "c", g.Edges[0].Dst.ID)
	}

	asserts(g)

	b, err := d2graph.SerializeGraph(g)
	assert.Nil(t, err)

	var newG d2graph.Graph
	err = d2graph.DeserializeGraph(b, &newG)
	assert.Nil(t, err)

	asserts(&newG)
}

func TestCasingRegression(t *testing.T) {
	t.Parallel()

	script := `UserCreatedTypeField`

	g, _, err := d2compiler.Compile("", strings.NewReader(script), nil)
	assert.Nil(t, err)

	_, ok := g.Root.HasChild([]string{"UserCreatedTypeField"})
	assert.True(t, ok)

	b, err := d2graph.SerializeGraph(g)
	assert.Nil(t, err)

	var newG d2graph.Graph
	err = d2graph.DeserializeGraph(b, &newG)
	assert.Nil(t, err)

	_, ok = newG.Root.HasChild([]string{"UserCreatedTypeField"})
	assert.True(t, ok)
}

func TestPartialLayoutRoundTrip(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("", strings.NewReader("a -> b"), nil)
	require.NoError(t, err)

	g.IsPartialLayout = true
	b, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)

	var roundTrip d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(b, &roundTrip))

	assert.True(t, roundTrip.IsPartialLayout)
	require.Len(t, roundTrip.Objects, 2)
	require.Len(t, roundTrip.Edges, 1)
	edge := roundTrip.Edges[0]
	require.Same(t, roundTrip.Objects[0], edge.Src)
	require.Same(t, roundTrip.Objects[1], edge.Dst)
	assert.Equal(t, "a", edge.Src.ID)
	assert.Equal(t, "b", edge.Dst.ID)
	assert.Equal(t, "->", edge.ArrowString())
}

func TestWholeLayoutRecognizesLegacyNestedGraphs(t *testing.T) {
	g := d2graph.NewGraph()
	assert.True(t, g.IsWholeLayout())
	g.RootLevel = 1
	assert.False(t, g.IsWholeLayout())

	// An older core recorded the nesting level without an explicit partial flag.
	const nested = `{"root":{"AbsID":"","attributes":{}},"edges":[],"objects":[],"rootLevel":1}`
	var restored d2graph.Graph
	if err := d2graph.DeserializeGraph([]byte(nested), &restored); err != nil {
		t.Fatal(err)
	}
	assert.False(t, restored.IsWholeLayout())
	restored.RootLevel = 0
	restored.IsPartialLayout = true
	assert.False(t, restored.IsWholeLayout())
}

func TestSerializationPreservesLayoutTheme(t *testing.T) {
	source := d2graph.NewGraph()
	source.Theme = &d2themes.Theme{ID: 302, SpecialRules: d2themes.SpecialRules{AllPaper: true}}
	data, err := d2graph.SerializeGraph(source)
	if err != nil {
		t.Fatal(err)
	}
	decoded := d2graph.NewGraph()
	if err := d2graph.DeserializeGraph(data, decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Theme == nil || *decoded.Theme != *source.Theme || decoded.Theme == source.Theme {
		t.Fatalf("theme did not round-trip independently: %+v", decoded.Theme)
	}
	source.Theme = nil
	legacy, err := d2graph.SerializeGraph(source)
	if err != nil {
		t.Fatal(err)
	}
	configured := decoded.Theme
	if err := d2graph.DeserializeGraph(legacy, decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Theme != configured {
		t.Fatal("omitted theme overwrote the receiver's configuration")
	}
}

func TestSequenceSerializationPreservesFrameMembership(t *testing.T) {
	graph, _, err := d2compiler.Compile("frame.d2", strings.NewReader(`shape: sequence-diagram
a; b
result: {shape: edge-group {branched: true}; yes: {a -> b; b.n: Note {shape: page}}}
result.yes.(a -> b)[0].style.stroke: green`), nil)
	require.NoError(t, err)
	data, err := d2graph.SerializeGraph(graph)
	require.NoError(t, err)
	var restored d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &restored))
	branch, ok := restored.Root.HasChild([]string{"result", "yes"})
	require.True(t, ok)
	note, ok := restored.Root.HasChild([]string{"b", "n"})
	require.True(t, ok)
	items := d2graph.SequenceTimeline(restored.Edges, []*d2graph.Object{note}, nil, []*d2graph.Object{branch.Parent, branch})
	require.Len(t, items, 2)
	require.Same(t, branch, items[0].Frame)
	require.Same(t, branch, items[1].Frame)
	require.Equal(t, "green", items[0].Edge.Style.Stroke.Value)
}

func TestSerializedSequenceAddresses(t *testing.T) {
	g, _, err := d2compiler.Compile("frame.d2", strings.NewReader(`shape: sequence-diagram
f: {shape: edge-group {branched: true}; yes: {a -> b: Inside}}
a -> b: Outside`), nil)
	require.NoError(t, err)
	ids := func(g *d2graph.Graph) map[string]string {
		result := make(map[string]string)
		for _, e := range g.Edges {
			result[e.Label.Value] = e.AbsID()
		}
		return result
	}
	want := map[string]string{"Inside": "f.yes.(a -> b)[0]", "Outside": "(a -> b)[0]"}
	require.Equal(t, want, ids(g))
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var restored d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &restored))
	require.Equal(t, want, ids(&restored))

	// Older graph payloads stored only flattened endpoint indexes.
	var old d2graph.SerializedGraph
	require.NoError(t, json.Unmarshal(data, &old))
	for _, e := range old.Edges {
		delete(e, "sequenceKey")
	}
	data, err = json.Marshal(old)
	require.NoError(t, err)
	var legacy d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &legacy))
	for _, edge := range legacy.Edges {
		require.Equal(t, fmt.Sprintf("(a -> b)[%d]", edge.Index), edge.AbsID())
	}
}
