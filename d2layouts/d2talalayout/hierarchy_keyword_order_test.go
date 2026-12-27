package d2talalayout_test

import (
	"fmt"
	"strings"
	"testing"
)

// keywordScopeSource ranks links among names with layout: hierarchical, on the
// diagram or inside a container, writing the links in the given order. A
// tooltip on an unconnected shape turns off the route refinements, among them
// a later reorder trial that can find a better order in small diagrams, so the
// drawing shows the order the ranks got when they were placed.
func keywordScopeSource(names []string, links [][2]int, order []int, inContainer, tooltip bool) string {
	var source strings.Builder
	source.WriteString("vars: {d2-config: {data: {tala-seeds: [1;2;3]}}}\n")
	indent := ""
	if inContainer {
		source.WriteString("team: {\n  layout: hierarchical\n")
		indent = "  "
	} else {
		source.WriteString("layout: hierarchical\n")
	}
	for _, i := range order {
		fmt.Fprintf(&source, "%s%s -> %s\n", indent, names[links[i][0]], names[links[i][1]])
	}
	if inContainer {
		source.WriteString("}\n")
	}
	if tooltip {
		source.WriteString("note: {tooltip: Invented services}\n")
	}
	return source.String()
}

// The links join three ranks of three shapes. The fewest crossings any order of
// the ranks allows is 2; one top-down sweep often leaves 4. A scope the author
// ranked with the keyword is drawn with 2, whatever the names, the order the
// links are written in, and whether the scope is the diagram or a container.
func TestKeywordScopeDrawsFewestCrossings(t *testing.T) {
	links := [][2]int{{0, 3}, {0, 4}, {0, 5}, {1, 4}, {2, 3}, {2, 5}, {3, 6}, {4, 7}, {4, 8}, {5, 7}, {5, 8}}
	namings := [][]string{
		{"a", "b", "c", "d", "e", "f", "g", "h", "i"},
		{"i", "h", "g", "f", "e", "d", "c", "b", "a"},
		{"api", "web", "cli", "auth", "billing", "search", "store", "queue", "cache"},
		{"z1", "m4", "q2", "k7", "b3", "x9", "c5", "p8", "a6"},
	}
	orders := [][]int{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
		{10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0},
		{6, 0, 9, 3, 7, 1, 10, 4, 2, 8, 5},
	}
	for _, names := range namings {
		for _, order := range orders {
			for _, inContainer := range []bool{false, true} {
				for _, tooltip := range []bool{false, true} {
					source := keywordScopeSource(names, links, order, inContainer, tooltip)
					diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
					if crossings := fanRouteCrossings(diagram.Connections); crossings != 2 {
						t.Errorf("%d crossings, want 2:\n%s", crossings, source)
					}
				}
			}
		}
	}
}
