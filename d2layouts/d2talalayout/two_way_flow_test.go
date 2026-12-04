package d2talalayout_test

import (
	"testing"
)

// A flow whose first step has a two-way link to the next (portal <->
// reports.plan beside portal -> reports.check) has no shape that only sends
// arrows, so discovery left it to free placement. That stacked its two
// containers into a column more than twice as tall as wide, with connections
// crossing. The flow is now also laid out ranked, and that drawing wins.
// Whether free placement crosses the connections depends on the names: it did
// for 12 of 24 renamings of this flow. Ranked, none of them crosses.
func TestTwoWayFlowIsNotACrossedColumn(t *testing.T) {
	diagram := compileDefaultMode(t, `
portal -> reports.check
portal <-> reports.plan
reports.check -> support.load
reports.check -> support.post
reports.check -> support.queue
reports.plan -> support.queue
`)
	if crossings := fanRouteCrossings(diagram.Connections); crossings != 0 {
		t.Fatalf("connections cross %d times, want none", crossings)
	}
	tl, br := diagram.BoundingBox()
	if width, height := br.X-tl.X, br.Y-tl.Y; height > 2*width {
		t.Fatalf("the flow is drawn %dx%d, more than twice as tall as wide", width, height)
	}
}

// Free placement draws this flow, whose first step also has a two-way link,
// with every connection straight. Ranked, the same flow takes seven bends, so
// the free drawing stays.
func TestTwoWayFlowKeepsItsStraightConnections(t *testing.T) {
	diagram := compileDefaultMode(t, `
api <-> auth.login
api -> orders.create
auth.login -> billing.charge
orders.create -> billing.charge
billing.charge -> audit
`)
	if bends := routeBends(diagram); bends != 0 {
		t.Fatalf("the flow has %d bends, want every connection straight", bends)
	}
}
