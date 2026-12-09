package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// The two servers must keep their headers clear even as the split and
// join move apart vertically to enter and leave the two private lanes.
func TestPathLanesAcrossFrames(t *testing.T) {
	t.Parallel()
	d := compileDefaultMode(t, "west.server -> alpha -> east.server\nwest.server -> beta -> east.server")
	if routeBends(d) != 4 {
		t.Fatalf("expected one bend per link, got %d", routeBends(d))
	}
	boxes := make(map[string]d2target.Shape)
	for _, s := range d.Shapes {
		boxes[s.ID] = s
	}
	a, b := boxes["alpha"], boxes["beta"]
	if a.Pos.Y+a.Height >= b.Pos.Y {
		t.Fatalf("lost top-to-bottom lane order: %v, %v", a.Pos, b.Pos)
	}
	for _, e := range d.Connections {
		if len(e.Route) != 3 {
			t.Fatalf("expected one turn in %s", e.ID)
		}
		var frame d2target.Shape
		if e.Src == "west.server" {
			frame = boxes["west"]
		} else {
			frame = boxes["east"]
		}
		turn := e.Route[1]
		if turn.Y < float64(frame.Pos.Y+frame.LabelHeight+20) || turn.Y > float64(frame.Pos.Y+frame.Height-20) {
			t.Fatalf("turn %v crowds %q", turn, frame.ID)
		}
	}
}

func TestPathLanesRoundTrip(t *testing.T) {
	t.Parallel()
	const dsl = `Client <-> Service.Router: request
Service.Pool: {
  results.shape: queue
  priority.shape: queue
  regular.shape: queue
  low.shape: queue
  background.shape: queue
}
Service.Router -> Service.Pool.priority -> A -> Service.Pool.results
Service.Router -> Service.Pool.regular -> B -> Service.Pool.results
Service.Router -> Service.Pool.low -> C -> Service.Pool.results
Service.Router -> Service.Pool.background -> D -> Service.Pool.results
Service.Pool.results -> Service.Router`
	d := compileDefaultMode(t, dsl)
	var previous geo.Route
	returns := 0
	for _, e := range d.Connections {
		if e.Dst != "Service.Pool.results" {
			continue
		}
		if len(e.Route) != 4 || previous != nil && (e.Route[0].Y <= previous[0].Y || e.Route[1].X > previous[1].X-20 || e.Route[3].Y > previous[3].Y-20) {
			t.Fatalf("return %s did not nest: %v, previous %v", e.ID, e.Route, previous)
		}
		previous = e.Route
		returns++
	}
	if returns != 4 {
		t.Fatalf("got %d paths", returns)
	}
}
