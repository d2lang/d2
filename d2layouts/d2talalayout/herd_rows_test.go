package d2talalayout_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// childrenInOneLine reports whether every shape directly inside container has
// the same top, or every one the same left side.
func childrenInOneLine(t *testing.T, diagram *d2target.Diagram, container string) bool {
	t.Helper()
	var children []d2target.Shape
	for _, shape := range diagram.Shapes {
		if rest, ok := strings.CutPrefix(shape.ID, container+"."); ok && !strings.Contains(rest, ".") {
			children = append(children, shape)
		}
	}
	if len(children) < 2 {
		t.Fatalf("%s has %d children, want at least 2", container, len(children))
	}
	sameTop, sameLeft := true, true
	for _, child := range children[1:] {
		sameTop = sameTop && child.Pos.Y == children[0].Pos.Y
		sameLeft = sameLeft && child.Pos.X == children[0].Pos.X
	}
	return sameTop || sameLeft
}

// Each child of a container is connected only to its twin in a sibling
// container. Placement keeps such children together on the side that faces
// the sibling, but it looks for a child's place around the middle of the
// others, so one of five stayed a row behind: the container doubled in height
// and its connection ran past the row. The search now also offers the free
// places at either end of the row.
func TestChildrenFacingASiblingShareOneRow(t *testing.T) {
	for _, tc := range []struct {
		name       string
		source     string
		containers []string
	}{{
		name: "pairs",
		source: `a: { 1; 2; 3; 4; 5 }
b: { 1; 2; 3; 4; 5 }
a.1 -> b.1
a.2 -> b.2
a.3 -> b.3
a.4 -> b.4
a.5 -> b.5
`,
		containers: []string{"a", "b"},
	}, {
		name: "labelled pairs",
		source: `start: ""
end: ""
start.1 <-> end.1: 1
start.2 <-> end.2: 2
start.4 <-> end.4: 4
start.8 <-> end.8: 8
start.15 <-> end.15: 15
`,
		containers: []string{"start", "end"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileDefaultMode(t, tc.source)
			for _, container := range tc.containers {
				if !childrenInOneLine(t, diagram, container) {
					t.Errorf("the children of %s are not on one row or column", container)
				}
			}
			if bends := routeBends(diagram); bends != 0 {
				t.Errorf("the pairs have %d bends, want every connection straight", bends)
			}
		})
	}
}
