package d2compiler_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
)

func TestSequenceV2FrameGlobs(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
*.style.fill: honeydew
(* -> *)[*].style.stroke: red
a -> b: first
g: {
  shape: edge-group
  b -> c: second
  nested: {shape: edge-group; c -> d: third}
  (b -> c)[0].style.stroke: blue
}
d.style.fill: yellow
`)
	for _, name := range []string{"a", "b", "c", "g"} {
		require.Equal(t, "honeydew", sequenceObject(t, g, name).Style.Fill.Value, name)
	}
	require.Equal(t, "yellow", sequenceObject(t, g, "d").Style.Fill.Value)
	require.Nil(t, sequenceObject(t, g, "g.nested").Style.Fill)
	require.Len(t, g.Edges, 3)
	for i, want := range []string{"red", "blue", "red"} {
		require.NotNil(t, g.Edges[i].Style.Stroke, g.Edges[i].Label.Value)
		require.Equal(t, want, g.Edges[i].Style.Stroke.Value)
	}
}

func TestSequenceV2FrameGlobScopes(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `vars: {color: seagreen}
classes: {diagram: {shape: sequence-diagram}; frame: {shape: edge-group {branched: true}}}
seq: {
	class: diagram
	client*.style.fill: ${color}
	(* -> db)[*].style.stroke: purple
	outcome: {class: frame; ok: {
		clientA -> db: read
		db -> clientA: reply
		db.style.fill: orange
	}}
}
plain: {
	*.style.fill: honeydew
	(* -> *)[*].style.stroke: red
	g: {b -> c}
}
`)
	require.Equal(t, "seagreen", sequenceObject(t, g, "seq.clientA").Style.Fill.Value)
	require.Equal(t, "orange", sequenceObject(t, g, "seq.db").Style.Fill.Value)
	require.Equal(t, "purple", g.Edges[0].Style.Stroke.Value)
	require.Nil(t, g.Edges[1].Style.Stroke)
	require.Nil(t, sequenceObject(t, g, "plain.g.c").Style.Fill)
	require.Nil(t, g.Edges[2].Style.Stroke)
}

func TestSequenceV2FrameGlobLateShape(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `seq: {
	*:{&label: b; style.fill: honeydew}
	(* -> *)[*]: {&label: read; style.stroke: purple}
	g: {a -> b: read; b -> a: reply}
}
seq.g.shape: edge-group
seq.shape: sequence-diagram`)
	require.Equal(t, "honeydew", sequenceObject(t, g, "seq.b").Style.Fill.Value)
	require.Nil(t, sequenceObject(t, g, "seq.a").Style.Fill)
	require.Equal(t, "purple", g.Edges[0].Style.Stroke.Value)
	require.Nil(t, g.Edges[1].Style.Stroke)
}

func TestSequenceV2FrameGlobInheritedBoard(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
*.style.fill: honeydew
(* -> *)[*].style.stroke: red
g: {shape: edge-group; a -> b: base}
scenarios: {extra: {g: {b -> c: added}}}`)
	for _, board := range []*d2graph.Graph{g, g.Scenarios[0]} {
		for _, e := range board.Edges {
			require.NotNil(t, e.Style.Stroke, e.Label.Value)
			require.Equal(t, "red", e.Style.Stroke.Value)
		}
		for _, f := range board.Objects {
			require.NotNil(t, f.Style.Fill, f.AbsID())
			require.Equal(t, "honeydew", f.Style.Fill.Value)
		}
	}
}

func TestSequenceV2FrameGlobSpread(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
*.style.fill: honeydew
(* -> *)[*].style.stroke: red
vars: {content: {a -> b: read}}
g: {shape: edge-group; ...${content}}
`)
	require.Equal(t, "honeydew", sequenceObject(t, g, "a").Style.Fill.Value)
	require.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
}

func TestSequenceV2FrameGlobParentRelative(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
*.style.fill: honeydew
(* -> *)[*].style.stroke: red
g: {shape: edge-group; _.a -> b: read}
`)
	require.Equal(t, "honeydew", sequenceObject(t, g, "a").Style.Fill.Value)
	require.NotNil(t, g.Edges[0].Style.Stroke)
	require.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
}

func TestSequenceV2FrameGlobReopenedDiagram(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `seq: {
	shape: sequence-diagram
	*.style.fill: honeydew
	(* -> *)[*].style.stroke: red
}
seq: {g: {shape: edge-group; a -> b: read}}`)
	require.NotNil(t, sequenceObject(t, g, "seq.b").Style.Fill)
	require.NotNil(t, g.Edges[0].Style.Stroke)
}

func TestSequenceV2FrameGlobDeletion(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
*.style.fill: honeydew
(* -> *)[*].style.stroke: red
g: {
	shape: edge-group
	a -> b: first
	a.style.fill: null
	(a -> b)[0].style.stroke: null
}
`)
	require.Nil(t, sequenceObject(t, g, "a").Style.Fill)
	require.NotNil(t, sequenceObject(t, g, "b").Style.Fill)
	require.Nil(t, g.Edges[0].Style.Stroke)
}

func TestSequenceGridGlob(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `layout: sequence
classes.tiles.grid-rows: 1
**.grid-columns: 2
User -> Shop.pay: Order
Bank: {class: tiles; note: Closed {shape: page}}
Key: {near: bottom-center; Request -> Reply}
`)
	require.False(t, sequenceObject(t, g, "Shop").IsGridDiagram())
	require.False(t, sequenceObject(t, g, "Bank").IsGridDiagram())
	require.True(t, sequenceObject(t, g, "Key").IsGridDiagram())
}

func TestSequenceShapeGlobPreservesImplicitEndpoints(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
**.shape: oval
Shop -> Bank.job: Charge
Bank.job -> Shop: OK
Queue -> Worker.create: Start
Worker -> Queue: Done
Queue -> Worker.delete: Stop
Bank.note: Retry {shape: diamond}
Queue -> Temp.create: Start
(Queue -> Temp.create)[0]: null
`)
	require.Equal(t, "oval", sequenceObject(t, g, "Bank").Shape.Value)
	require.Equal(t, "diamond", sequenceObject(t, g, "Bank.note").Shape.Value)
	require.True(t, sequenceObject(t, g, "Bank.job").IsSequenceDiagramSpan())
	require.Equal(t, "create", sequenceObject(t, g, "Worker.create").SequenceLifetimeEvent())
	require.Equal(t, "delete", sequenceObject(t, g, "Worker.delete").SequenceLifetimeEvent())
	require.NotContains(t, g.Root.Children, "temp")

	g = compileSequence(t, `shape: sequence-diagram
**.shape: page
Shop -> Bank.job: Charge
Bank.job -> Shop: OK
`)
	require.Equal(t, "page", sequenceObject(t, g, "Bank").Shape.Value)
	require.True(t, sequenceObject(t, g, "Bank.job").IsSequenceDiagramSpan())
}
