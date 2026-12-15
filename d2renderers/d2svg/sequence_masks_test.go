package d2svg

import (
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestSequenceMaskFallbacks(t *testing.T) {
	c := *d2target.BaseConnection()
	c.SequenceRole = "message"
	c.Route = []*geo.Point{{X: 10, Y: 0}, {X: 400, Y: 0}}
	d := d2target.NewDiagram()
	for range 32 {
		d.Connections = append(d.Connections, c)
	}
	v := crossingViewport{-100, -333, 1000, 8192}
	m := v.sequenceMasks(d)
	if m == nil || m.mask("board", &c) == "board" {
		t.Fatal("expected a local mask for a horizontal sequence message")
	}
	for _, change := range []func(*d2target.Connection){
		func(c *d2target.Connection) { c.StrokeWidth = 200 },
		func(c *d2target.Connection) { c.IsCurve = true },
		func(c *d2target.Connection) { c.SequenceRole = "lifeline" },
		func(c *d2target.Connection) { c.Route = []*geo.Point{{X: 10}, {X: 30, Y: 1024}} },
	} {
		other := c
		change(&other)
		if m.mask("board", &other) != "board" {
			t.Fatalf("unsafe local mask for %+v", other)
		}
	}
	for _, height := range []int{1024, 1 << 30} {
		other := v
		other.height = height
		if other.sequenceMasks(d) != nil {
			t.Errorf("unexpected mask table for height %d", height)
		}
	}
	for _, change := range []func(*d2target.Connection){
		func(c *d2target.Connection) { c.SequenceRole = "" },
		func(c *d2target.Connection) { c.LabelHeight = labelBandHeight },
		func(c *d2target.Connection) { c.MotionClip = &d2target.MotionClip{} },
	} {
		d.Connections[0] = c
		change(&d.Connections[0])
		if v.sequenceMasks(d) != nil {
			t.Fatal("expected board mask")
		}
	}
	d.Connections[0] = c
	s := d2target.BaseShape()
	s.Label, s.LabelPosition = "caption", "BORDER_TOP_CENTER"
	d.Shapes = []d2target.Shape{*s}
	if v.sequenceMasks(d) != nil {
		t.Fatal("shape border mask must stay on the board")
	}
}
