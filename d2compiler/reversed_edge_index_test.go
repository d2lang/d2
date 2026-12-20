package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/util-go/assert"

	"github.com/d2lang/d2/d2compiler"
)

func TestEdgeIndexesAfterDeletion(t *testing.T) {
	t.Parallel()
	const initial = "App -> API: Create\nApp -> API: Reserve\n"
	const edit = "(App -> API)[0]: null\nApp -> API: Pay\n(App -> API)[1].label: Hold"
	for _, tc := range []struct {
		name, source string
		wantIDs      []string
	}{
		{"ordinary", initial + edit, nil},
		{"sequence", "shape: sequence-diagram\n" + initial + edit, []string{"(App -> API)[1]", "(App -> API)[2]"}},
		{"import", "shape: sequence-diagram\n...@orders\n" + edit, []string{"(App -> API)[1]", "(App -> API)[2]"}},
		{"group", "shape: sequence-diagram\nf: {shape: edge-group\n" + initial + edit + "\n}", []string{"f.(App -> API)[1]", "f.(App -> API)[2]"}},
		{"middle", initial + "API <- App: Pay\n(App -> API)[1]: null\nApp -> API: Discard\n(App -> API)[3]: null\n(App -> API)[0].label: Hold", nil},
		{"empty", "App -> API\n(App -> API)[0]: null\nApp -> API\n(App -> API)[0].label: Hold\nApp -> API: Pay", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("root.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{
				FS: fstest.MapFS{"orders.d2": {Data: []byte(initial)}},
			})
			assert.Success(t, err)
			assert.Equal(t, 2, len(g.Edges))
			assert.Equal(t, "Hold", g.Edges[0].Label.Value)
			assert.Equal(t, "Pay", g.Edges[1].Label.Value)
			for i, id := range tc.wantIDs {
				assert.Equal(t, id, g.Edges[i].AbsID())
				assert.Equal(t, i+1, g.Edges[i].SequenceNumber)
			}
		})
	}
}

func TestCompileReversedEquivalentEdgeIndexes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		text string
	}{
		{
			name: "undirected",
			text: `a -- b: first
b -- a: second
(a -- b)[1].style.stroke: red
`,
		},
		{
			name: "bidirectional",
			text: `a <-> b: first
b <-> a: second
(a <-> b)[1].style.stroke: red
`,
		},
		{
			name: "directed reversed notation",
			text: `a -> b: first
b <- a: second
(a -> b)[1].style.stroke: red
`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.text), nil)
			assert.Success(t, err)
			assert.Equal(t, 2, len(g.Edges))
			assert.Equal(t, 0, g.Edges[0].Index)
			assert.Equal(t, 1, g.Edges[1].Index)
			assert.Equal(t, "first", g.Edges[0].Label.Value)
			assert.Equal(t, "second", g.Edges[1].Label.Value)
			assert.Equal(t, "red", g.Edges[1].Style.Stroke.Value)
		})
	}
}
