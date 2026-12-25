package hierarchy

import (
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func crossingFixture(rng *rand.Rand, width, degree int, nested bool) map[int][]*placementNode {
	levels := make(map[int][]*placementNode)
	for level := 0; level < 3; level++ {
		for range width {
			levels[level] = append(levels[level], newPlacementNode(level, nil))
		}
	}
	if nested {
		for i, n := range levels[1] {
			if i%2 == 0 {
				continue
			}
			for j := 0; j <= i%4; j++ {
				c := newPlacementNode(1, nil)
				c.container = n
				n.children = append(n.children, c)
				if j == 0 {
					d := newPlacementNode(1, nil)
					d.container = c
					c.children = []*placementNode{d}
				}
			}
		}
	}
	initializeRanks(levels)
	iterAllDescendants(levels[1], func(n *placementNode) {
		for range degree {
			n.connect(levels[2*rng.Intn(2)][rng.Intn(width)])
		}
	})
	return levels
}

func TestCrossingRowExchanges(t *testing.T) {
	rng := rand.New(rand.NewSource(235))
	var scratch, full crossingScratch
	for trial := range 37 {
		width, degree := 2+rng.Intn(10), trial%6
		if trial == 36 {
			// Several hundred connections, but few on each sibling
			width, degree = 60, 4
		}
		levels := crossingFixture(rng, width, degree, true)
		for _, nodes := range [][]*placementNode{levels[1], levels[1][1].children} {
			for _, sides := range [][2]bool{{true, true}, {true, false}, {false, true}} {
				row, initial := scratch.row(nodes, sides[0], sides[1])
				if row.blocks == nil {
					t.Fatal("expected contiguous sibling blocks")
				}
				for move := range 32 {
					if move > 0 {
						row.swap(rng.Intn(len(nodes)), rng.Intn(len(nodes)))
						computeLevelRanks(levels[1])
					}
					seg := full.crossLevelSegments(nodes, sides[0], sides[1])
					want, dist := layoutgraph.CountSegmentCrossings(seg), addLengths(seg)
					got, length := row.score(math.MaxInt64)
					if got != want || math.Float64bits(length) != math.Float64bits(dist) || move == 0 && initial != dist {
						t.Fatalf("trial %d sides %v move %d: got (%d, %g), want (%d, %g)", trial, sides, move, got, length, want, dist)
					}
					if c, d := row.score(want - 1); c != want || !math.IsInf(d, 1) {
						t.Fatal("expected rejected move to skip length calculation")
					}
				}
			}
		}
	}
}

func TestCrossingRowFallback(t *testing.T) {
	rng := rand.New(rand.NewSource(123))
	for _, kind := range []string{"long", "tied", "dense"} {
		t.Run(kind, func(t *testing.T) {
			levels := crossingFixture(rng, 6, 3, false)
			switch kind {
			case "long":
				levels[1][0].connect(newPlacementNode(3, nil))
			case "tied":
				levels[1][2].rank = 1
			case "dense":
				levels = crossingFixture(rng, 20, 40, false)
			}
			var scratch, full crossingScratch
			nodes := levels[1]
			row, _ := scratch.row(nodes, true, true)
			if row.blocks != nil {
				t.Fatal("expected full recount")
			}
			row.swap(0, 3)
			computeLevelRanks(nodes)
			seg := full.crossLevelSegments(nodes, true, true)
			c, d := row.score(math.MaxInt64)
			if c != layoutgraph.CountSegmentCrossings(seg) || d != addLengths(seg) {
				t.Fatal("recount differs from geometry")
			}
		})
	}
}

func BenchmarkCrossingRow(b *testing.B) {
	for _, mode := range []string{"recount", "exchange"} {
		b.Run(mode, func(b *testing.B) {
			levels := crossingFixture(rand.New(rand.NewSource(1)), 12, 4, true)
			nodes := levels[1]
			var scratch crossingScratch
			b.ReportAllocs()
			for b.Loop() {
				if mode == "exchange" {
					row, _ := scratch.row(nodes, true, true)
					for i := range len(nodes) - 1 {
						row.swap(i, i+1)
						computeLevelRanks(nodes)
						row.score(math.MaxInt64)
					}
				} else {
					for i := -1; i < len(nodes)-1; i++ {
						if i >= 0 {
							nodes[i], nodes[i+1] = nodes[i+1], nodes[i]
							computeLevelRanks(nodes)
						}
						seg := scratch.crossLevelSegments(nodes, true, true)
						scratch.countCrossings(seg)
						addLengths(seg)
					}
				}
			}
		})
	}
}
