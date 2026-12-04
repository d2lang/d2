package d2talalayout

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/textmeasure"
)

// A direction or shape: hierarchy written on the diagram or on a container
// declares a direction: the keyword asks for layers that run one way. On a
// shape with nothing inside, neither orders any connection, and a hierarchy
// that TALA picks on its own is not asked for, so none of those declares one.
func TestDeclaresDirection(t *testing.T) {
	const body = "a -> b\nc: {\n  d -> e\n}\nb -> c.d\n"
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"nothing", body, false},
		{"direction on the diagram", "direction: right\n" + body, true},
		{"direction on a container", strings.Replace(body, "c: {\n", "c: {\n  direction: right\n", 1), true},
		{"direction on a shape", "a.direction: right\n" + body, false},
		{"keyword on the diagram", "shape: hierarchy\n" + body, true},
		{"keyword on a container", strings.Replace(body, "c: {\n", "c: {\n  shape: hierarchy\n", 1), true},
		{"keyword on a shape", "a.shape: hierarchy\n" + body, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := declaresDirection(directionTestInput(t, tc.source).graph); got != tc.want {
				t.Fatalf("declaresDirection is %v, want %v", got, tc.want)
			}
		})
	}
	// TALA marks a container it lays out in layers on its own with a
	// Hierarchy.
	t.Run("hierarchy picked by TALA", func(t *testing.T) {
		g := directionTestInput(t, body).graph
		for _, n := range g.Nodes {
			if n.IsContainer() {
				n.Hierarchy = layoutgraph.NewHierarchy()
			}
		}
		if declaresDirection(g) {
			t.Fatal("a hierarchy that TALA picked declares a direction")
		}
	})
}

func directionTestInput(t *testing.T, source string) seedInput {
	t.Helper()
	g, _, err := d2compiler.Compile("direction.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	return input
}
