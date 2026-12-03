package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

// Two of the connections to the load balancer meet at a corner where they
// turn away from each other. A port swap used to treat that touch as a
// crossing and exchange their ports, which made them really cross.
func TestTouchingRoutesAreNotSwappedIntoACrossing(t *testing.T) {
	const source = `zone-A: {
  machine A
  machine B: {
    submachine A
    submachine B
  }
}

zone-A.** -> load balancer
`
	diagram := compileDefaultMode(t, source)
	shapes := make(map[string]d2target.Shape, len(diagram.Shapes))
	for _, shape := range diagram.Shapes {
		shapes[shape.ID] = shape
	}
	for index, gaps := range d2target.ConnectionCrossings(diagram.Connections, shapes, false, nil) {
		if len(gaps) != 0 {
			connection := diagram.Connections[index]
			t.Fatalf("%s -> %s is crossed %d times, want no crossings", connection.Src, connection.Dst, len(gaps))
		}
	}
}
