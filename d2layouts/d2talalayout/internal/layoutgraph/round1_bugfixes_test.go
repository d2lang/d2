package layoutgraph

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// Regression test for #3293 and #3296: GraphState rollback must restore
// RootHierarchyKeyword and RootKeepsDirection alongside IsRootHierarchy.
func TestGraphSnapshotRestoresRootHierarchyAndDirectionFlags(t *testing.T) {
	g := NewGraph()
	g.IsRootHierarchy = true
	g.RootHierarchyKeyword = true
	g.RootKeepsDirection = true
	g.AddNode(NewNode(1, 60, 44))

	guard, err := limits.NewWorkGuard(context.Background(), "TestGraphSnapshotRestoresRootHierarchyAndDirectionFlags", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	gs := NewGraphStateSnapshot(GraphStateSnapshotOptions{CaptureTopology: true})
	if err := gs.UpdateWithWorkGuard(g, guard); err != nil {
		t.Fatal(err)
	}
	g.IsRootHierarchy = false
	g.RootHierarchyKeyword = false
	g.RootKeepsDirection = false

	RestoreGraphState(g, gs)
	if !g.IsRootHierarchy || !g.RootHierarchyKeyword || !g.RootKeepsDirection {
		t.Fatalf("Restore dropped root flags: force=%v kw=%v keeps=%v",
			g.IsRootHierarchy, g.RootHierarchyKeyword, g.RootKeepsDirection)
	}
}
