package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceLayoutScope(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `
layout: grid {columns: 2}
orders: {
  shop -> db.write: Submit
  db -- db: Wait
  db.write -> shop: Receipt
  shape: package
  layout: SEQUENCE {numbered: tinted; mirrored: true; gap: 28; horizontal-gap: 50}
}
shipping: {layout: sequence; worker -> warehouse: Pick}
orders -> shipping: OrderPlaced
`)
	orders := sequenceObject(t, g, "orders")
	require.Equal(t, d2target.ShapePackage, orders.Shape.Value)
	require.True(t, orders.IsSequenceDiagramV2())
	require.True(t, orders.Sequence.Mirrored)
	require.Equal(t, "28", orders.GridGap.Value)
	require.Equal(t, "50", orders.HorizontalGap.Value)
	require.True(t, sequenceObject(t, g, "orders.db").IsSequenceDiagramActor())
	require.True(t, sequenceObject(t, g, "orders.db.write").IsSequenceDiagramSpan())
	numbers := map[string]int{"Submit": 1, "Wait": 0, "Receipt": 2, "Pick": 1, "OrderPlaced": 0}
	styles := map[string]string{"Submit": "tinted", "Receipt": "tinted", "Pick": "paired"}
	require.Len(t, g.Edges, len(numbers))
	for _, e := range g.Edges {
		label := e.Label.Value
		require.Contains(t, numbers, label)
		require.Equal(t, numbers[label], e.SequenceNumber, label)
		require.Equal(t, styles[label], e.SequenceNumberStyle, label)
		delete(numbers, label)
	}
}

func TestSequenceGridLegend(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `layout: sequence
a -> b
key: {layout: grid {columns: 2}; near: bottom-center; Request; Reply}
`)
	key := sequenceObject(t, g, "key")
	require.True(t, key.IsGridDiagram())
	require.Nil(t, key.SequenceTimelineOwner())
	require.Nil(t, sequenceObject(t, g, "key.Request").SequenceTimelineOwner())

	_, _, err := d2compiler.Compile("test.d2", strings.NewReader(`layout: sequence
a: {layout: grid; Request; Reply}
a -> b`), nil)
	require.ErrorContains(t, err, "inside a sequence diagram")
}

func TestSequenceLayoutInheritance(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `
classes.trace.layout: sequence {numbered: false; mirrored: true; gap: 12}
a: {class: trace; layout.numbered: null; layout.mirrored: null; x -> y}
b: {class: trace; layout: auto; x -> y; y -> x}
c: {x -> y; y -> x}
d: {class: trace; layout: grid {rows: 1}; x -> y}
`)
	a := sequenceObject(t, g, "a")
	require.True(t, a.IsSequenceDiagramV2())
	require.True(t, a.Sequence.Numbered)
	require.Equal(t, "paired", a.Sequence.NumberStyle)
	require.False(t, a.Sequence.Mirrored)
	require.Equal(t, "12", a.GridGap.Value)
	for _, id := range []string{"b", "c", "d"} {
		o := sequenceObject(t, g, id)
		require.False(t, o.IsSequenceDiagramV2(), id)
		require.False(t, sequenceObject(t, g, id+".x").IsSequenceDiagramActor(), id)
		require.Nil(t, o.GridGap, id)
	}
	require.True(t, sequenceObject(t, g, "d").IsGridDiagram())
}

func TestLayoutShapeDeprecations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ old, mode string }{
		{"hierarchy", "hierarchical"},
		{"sequence-diagram", "sequence"},
	} {
		t.Run(tc.old, func(t *testing.T) {
			r, err := d2compiler.Validate("example.d2", strings.NewReader("shape: "+tc.old+"\na -> b"), nil)
			require.NoError(t, err)
			require.True(t, r.Valid)
			require.Len(t, r.Diagnostics, 1)
			require.Equal(t, "deprecated-layout-shape", r.Diagnostics[0].Code)
			require.Contains(t, r.Diagnostics[0].Message, "layout: "+tc.mode)
			r, err = d2compiler.Validate("example.d2", strings.NewReader("layout: "+tc.mode+"\na -> b"), nil)
			require.NoError(t, err)
			require.True(t, r.Valid)
			require.Empty(t, r.Diagnostics)
		})
	}
}
