package hierarchy

import (
	"math"
	"slices"
	"sort"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Packing narrows the rows inside the containers nested in a free container
// but leaves those containers where they are, so their rows are placed as
// packing would place them. The free container's own row keeps the spacing
// alignment keeps between the shapes of a container: a tighter row would be
// narrower than any alignment of it, and compaction would move contents that
// alignment did not spread.
func TestFreeContainerRowsPackOnlyNestedContainers(t *testing.T) {
	for _, order := range [][]string{
		{"leaf", "nested", "other"},
		{"nested", "leaf", "other"},
		{"leaf", "other", "nested"},
	} {
		t.Run(order[0]+"_"+order[1]+"_"+order[2], func(t *testing.T) {
			g := layoutgraph.NewGraph()
			free := g.AddNode(layoutgraph.NewNode(1, 0, 0))
			nodes := map[string]*layoutgraph.Node{
				"leaf":   g.AddNode(layoutgraph.NewNode(2, 80, 44)),
				"nested": g.AddNode(layoutgraph.NewNode(3, 0, 0)),
				"other":  g.AddNode(layoutgraph.NewNode(4, 50, 44)),
			}
			inner := []*layoutgraph.Node{
				g.AddNode(layoutgraph.NewNode(5, 60, 44)),
				g.AddNode(layoutgraph.NewNode(6, 0, 0)),
				g.AddNode(layoutgraph.NewNode(7, 45, 44)),
			}
			innermost := g.AddNode(layoutgraph.NewNode(8, 70, 44))

			pn := func(n *layoutgraph.Node, children ...*placementNode) *placementNode {
				return &placementNode{graphNode: n, isContainer: len(children) > 0, children: children}
			}
			innermostPN := pn(innermost)
			innerPNs := []*placementNode{pn(inner[0]), pn(inner[1], innermostPN), pn(inner[2])}
			freePN := pn(free)
			var ownRow []*layoutgraph.Node
			for _, name := range order {
				n := nodes[name]
				ownRow = append(ownRow, n)
				if name == "nested" {
					freePN.children = append(freePN.children, pn(n, innerPNs...))
				} else {
					freePN.children = append(freePN.children, pn(n))
				}
			}
			freePN.isContainer = true

			for _, n := range ownRow {
				n.Container = free
			}
			for _, n := range inner {
				n.Container = nodes["nested"]
			}
			innermost.Container = inner[1]
			g.Containers[nil] = []*layoutgraph.Node{free}
			g.Containers[free] = ownRow
			g.Containers[nodes["nested"]] = inner
			g.Containers[inner[1]] = []*layoutgraph.Node{innermost}
			free.TopLeft = geo.NewPoint(0, 0)

			placeDescendantsInRow(g, freePN, true, false)

			if got := rowGaps(ownRow); !allNear(got, siblingSpacing) {
				t.Errorf("free container's own row has gaps %v, want %v", got, siblingSpacing)
			}
			if got := rowGaps(inner); !allNear(got, layoutgraph.NodeGap) {
				t.Errorf("nested container's row has gaps %v, want %v", got, layoutgraph.NodeGap)
			}
		})
	}
}

// Compaction puts the shapes of a container back in their row, so it takes
// only containers whose contents have no connections: a shape with one keeps
// the place alignment gave it beside the shape it connects to. A container
// that holds such a shape at any depth is left as aligned, and so is one that
// a long connection crosses; a free container nested in either is taken.
func TestFreeInteriorsTakeOnlyUnconnectedContents(t *testing.T) {
	for _, side := range []string{"above", "below"} {
		for _, at := range []string{"first", "last"} {
			for _, reversed := range []bool{false, true} {
				name := side + "/" + at
				if reversed {
					name += "/reversed"
				}
				t.Run(name, func(t *testing.T) {
					var id layoutgraph.EntityID
					leaf := func() *placementNode {
						id++
						n := layoutgraph.NewNode(id, 40, 44)
						n.TopLeft = geo.NewPoint(float64(100*id), 0)
						return &placementNode{graphNode: n}
					}
					container := func(children ...*placementNode) *placementNode {
						id++
						c := &placementNode{graphNode: layoutgraph.NewNode(id, 0, 0), isContainer: true, children: children}
						c.graphNode.TopLeft = geo.NewPoint(0, 0)
						for _, child := range children {
							child.container = c
						}
						return c
					}
					connect := func(children []*placementNode) {
						pn := children[0]
						if at == "last" {
							pn = children[len(children)-1]
						}
						other := map[*placementNode]struct{}{leaf(): {}}
						if side == "above" {
							pn.aboves = other
						} else {
							pn.belows = other
						}
					}

					free := container(leaf(), leaf(), leaf())
					fedRow := []*placementNode{leaf(), leaf(), leaf()}
					connect(fedRow)
					fed := container(fedRow...)
					deepRow := []*placementNode{leaf(), leaf()}
					connect(deepRow)
					deep := container(leaf(), container(deepRow...))
					lane := container(leaf(), &placementNode{graphNode: layoutgraph.NewNode(99, 0, 0), isDummy: true}, leaf())
					inner := container(leaf(), leaf())
					outerRow := []*placementNode{leaf(), inner}
					connect(outerRow[:1])
					outer := container(outerRow...)

					level := []*placementNode{free, fed, deep, lane, outer}
					if reversed {
						slices.Reverse(level)
					}
					names := map[*placementNode]string{
						free: "free", fed: "fed", deep: "deep", lane: "lane", inner: "inner", outer: "outer",
					}
					var got []string
					for _, interior := range recordFreeInteriors(map[int][]*placementNode{0: level}) {
						for pn, name := range names {
							if slices.Equal(interior.shapes, appendInteriorShapes(pn, nil)) {
								got = append(got, name)
							}
						}
					}
					slices.Sort(got)
					if want := []string{"free", "inner"}; !slices.Equal(got, want) {
						t.Errorf("free interiors %v, want %v", got, want)
					}
				})
			}
		}
	}
}

func rowGaps(nodes []*layoutgraph.Node) []float64 {
	sorted := append([]*layoutgraph.Node(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TopLeft.X < sorted[j].TopLeft.X })
	var gaps []float64
	for i := 1; i < len(sorted); i++ {
		gaps = append(gaps, sorted[i].TopLeft.X-(sorted[i-1].TopLeft.X+sorted[i-1].Width))
	}
	return gaps
}

func allNear(values []float64, want float64) bool {
	for _, v := range values {
		if math.Abs(v-want) > 1 {
			return false
		}
	}
	return len(values) > 0
}
