package d2talalayout_test

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// childrenOf returns the shapes directly inside container.
func childrenOf(t *testing.T, diagram *d2target.Diagram, container string) []d2target.Shape {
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
	return children
}

// childrenInOneLine reports whether every shape directly inside container has
// the same top, or every one the same left side.
func childrenInOneLine(t *testing.T, diagram *d2target.Diagram, container string) bool {
	t.Helper()
	children := childrenOf(t, diagram, container)
	sameTop, sameLeft := true, true
	for _, child := range children[1:] {
		sameTop = sameTop && child.Pos.Y == children[0].Pos.Y
		sameLeft = sameLeft && child.Pos.X == children[0].Pos.X
	}
	return sameTop || sameLeft
}

// rowHoles counts the gaps between neighbouring children of container, along
// the row they share, that the narrowest child would fit in beside the
// smallest gap.
func rowHoles(t *testing.T, diagram *d2target.Diagram, container string) int {
	t.Helper()
	children := childrenOf(t, diagram, container)
	alongX := true
	for _, child := range children[1:] {
		alongX = alongX && child.Pos.Y == children[0].Pos.Y
	}
	span := func(shape d2target.Shape) (int, int) {
		if alongX {
			return shape.Pos.X, shape.Width
		}
		return shape.Pos.Y, shape.Height
	}
	slices.SortFunc(children, func(a, b d2target.Shape) int {
		start, _ := span(a)
		otherStart, _ := span(b)
		return cmp.Compare(start, otherStart)
	})
	var gaps []int
	_, narrowest := span(children[0])
	for i := 1; i < len(children); i++ {
		start, size := span(children[i])
		previousStart, previousSize := span(children[i-1])
		gaps = append(gaps, start-previousStart-previousSize)
		narrowest = min(narrowest, size)
	}
	smallest := slices.Min(gaps)
	holes := 0
	for _, gap := range gaps {
		if gap >= smallest+narrowest {
			holes++
		}
	}
	return holes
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

// Placement settles the children of two facing containers each into an
// evenly spaced row, but each in its own order. Axis alignment then merged the
// two orders by moving single children onto their twins' lines, which left
// both rows of eight pairs with two gaps a child would fit in, a fifth wider
// than even. Every hole is now closed in both rows together, which also
// lets the lined-up drawing win where the holes made it the larger one.
func TestLinedUpRowsHaveNoHoles(t *testing.T) {
	for _, tc := range []struct {
		name       string
		source     string
		containers []string
	}{{
		name: "eight pairs",
		source: `src: { 1; 2; 3; 4; 5; 6; 7; 8 }
dst: { 1; 2; 3; 4; 5; 6; 7; 8 }
src.1 -> dst.1
src.2 -> dst.2
src.3 -> dst.3
src.4 -> dst.4
src.5 -> dst.5
src.6 -> dst.6
src.7 -> dst.7
src.8 -> dst.8
`,
		containers: []string{"src", "dst"},
	}, {
		name: "labelled pairs with arrowheads, nested",
		source: `arrow: {
  start: ""
  end: ""

  start.1 <-> end.1: 1 {
    style.stroke-width: 1
    source-arrowhead.shape: arrow
    target-arrowhead.shape: arrow
  }
  start.2 <-> end.2: 2 {
    style.stroke-width: 2
    source-arrowhead.shape: arrow
    target-arrowhead.shape: arrow
  }
  start.4 <-> end.4: 4 {
    style.stroke-width: 4
    source-arrowhead.shape: arrow
    target-arrowhead.shape: arrow
  }
  start.8 <-> end.8: 8 {
    style.stroke-width: 8
    source-arrowhead.shape: arrow
    target-arrowhead.shape: arrow
  }
  start.15 <-> end.15: 15 {
    style.stroke-width: 15
    source-arrowhead.shape: arrow
    target-arrowhead.shape: arrow
  }
}
`,
		containers: []string{"arrow.start", "arrow.end"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileDefaultMode(t, tc.source)
			for _, container := range tc.containers {
				if !childrenInOneLine(t, diagram, container) {
					t.Fatalf("the children of %s are not on one row or column", container)
				}
				if holes := rowHoles(t, diagram, container); holes != 0 {
					t.Errorf("the row in %s has %d holes, want none", container, holes)
				}
			}
			if bends := routeBends(diagram); bends != 0 {
				t.Errorf("the pairs have %d bends, want every connection straight", bends)
			}
		})
	}
}
