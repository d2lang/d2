package hierarchy

import "github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"

// IsHorizontal reports the orientation shared by hierarchy placement and
// hierarchy-aware routing. A scope whose source writes `shape: hierarchy` or
// a direction runs along its direction, down when none is written. Any other
// scope that holds a table, as an entity-relationship diagram does, runs
// left to right.
func IsHorizontal(nodes []*layoutgraph.Node) bool {
	if len(nodes) == 0 {
		return false
	}
	if nodes[0].ContainerDirection().IsHorizontal() {
		return true
	}
	if nodes[0].ContainerKeepsDirection() {
		return false
	}
	for _, node := range nodes {
		if node != nil && node.IsTable() {
			return true
		}
	}
	return false
}
