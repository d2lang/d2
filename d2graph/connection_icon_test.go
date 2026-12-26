package d2graph

import "testing"

func TestStoppedDotLayoutFootprint(t *testing.T) {
	graph := NewGraph()
	edge := &Edge{Src: graph.Root}
	edge.IconStyle.Animated = &Scalar{Value: "0/s"}
	if edge.HasIcon() {
		t.Fatal("standalone edge reserves space for a dot that never launches")
	}
	graph.Parent = NewGraph()
	if !edge.HasIcon() {
		t.Fatal("related board lost the space for dots in flight")
	}
	graph.Parent = nil
	edge.IconStyle.Animated.Value = "1/s"
	if !edge.HasIcon() {
		t.Fatal("standalone edge lost an active stream")
	}
}
