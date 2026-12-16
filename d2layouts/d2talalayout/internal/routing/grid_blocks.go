package routing

import (
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// Group neighboring objects in their original order. Most blocks cover just a
// row or a few panels. A miss skips that whole block without sorting, copying
// geometry, or changing the order of the remaining exact intersection tests.
const gridBlockSize = 16

func largeGrid(nodes []*layoutgraph.Node) bool {
	return len(nodes) >= layoutgraph.MinIndexedGridNodes && slices.ContainsFunc(nodes, func(n *layoutgraph.Node) bool { return n != nil && n.GridCell })
}

func gridBlocks(n int, step func() error, include func(int, *layoutgraph.RouteBounds)) ([]layoutgraph.RouteBounds, error) {
	blocks := make([]layoutgraph.RouteBounds, (n+gridBlockSize-1)/gridBlockSize)
	for i := range blocks {
		b := layoutgraph.NewRouteBounds()
		for j := i * gridBlockSize; j < min(n, (i+1)*gridBlockSize); j++ {
			if err := step(); err != nil {
				return nil, err
			}
			include(j, &b)
		}
		blocks[i] = b
	}
	return blocks, nil
}
