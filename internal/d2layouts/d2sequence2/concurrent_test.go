package sequencediagram_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
)

func TestMeasuredLoopBeforeReply(t *testing.T) {
	const src = `vertical-gap: 0
Client; API; Worker
Client -> API: Query {height: 160; vertical-gap: -%d}
Worker -> Worker: Decode {source-arrowhead: raw; target-arrowhead: parsed; vertical-gap: 0}
API -> Client: Response {label.near: outside-bottom-center}`
	for _, remaining := range []int{32, 33, 50, 75, 76} {
		g := compile(t, fmt.Sprintf(src, remaining))
		finiteBounds(t, g)
		es := messages(g)
		loop := es[1].Route
		arrival, reply := es[0].Route[1].Y, es[2].Route[0].Y
		if arrival-loop[0].Y != float64(remaining) || reply != loop[3].Y || reply-arrival != 76-float64(remaining) {
			t.Errorf("remaining %d: arrival %g, loop %v, reply %g", remaining, arrival, loop, reply)
		}
	}
	err := layoutError(t, fmt.Sprintf(src, 77))
	var located d2ast.Error
	if !errors.As(err, &located) || located.Range.Start.Line != 5 || !strings.Contains(err.Error(), "message in flight") {
		t.Fatalf("reply one pixel too early: %v", err)
	}
	// An arrival exactly at the return instant still has to use the
	// same endpoint. A later send from either end is independent.
	retry := strings.Replace(src, "API -> Client: Response", "Client -> API: Retry", 1)
	if err := layoutError(t, fmt.Sprintf(retry, 76)); err == nil || !strings.Contains(err.Error(), "shared row") {
		t.Errorf("retry at arrival: %v", err)
	}
	finiteBounds(t, compile(t, fmt.Sprintf(retry, 75)))
	inline := strings.Replace(src, "Decode {source-arrowhead: raw; target-arrowhead: parsed;", `"Read\nParse\nValidate\nCache" {label.near: center-center;`, 1)
	finiteBounds(t, compile(t, fmt.Sprintf(inline, 50)))
}

func TestEventDuringFlight(t *testing.T) {
	for _, order := range []string{"Client; Server", "Server; Client"} {
		for _, send := range []string{"Client <- Server", "Server -> Client"} {
			for _, actor := range []string{"Client", "Server"} {
				src := fmt.Sprintf(`%s
Client -> Server: Fetch
%s: Result {height: 180; vertical-gap: -90}
%s.limit: Timeout {shape: diamond}
Client -> Client: Discard`, order, send, actor)
				g := compile(t, src)
				finiteBounds(t, g)
				es := messages(g)
				a, b := es[1].Route[0], es[1].Route[1]
				event := obj(t, g, actor+".limit")
				if event.Center().Y != min(a.Y, b.Y)+90 || event.Center().Y != max(a.Y, b.Y)-90 || event.Center().X != obj(t, g, actor).Center().X || es[2].Route[0].Y <= max(a.Y, b.Y) {
					t.Errorf("%s: event %v, flight %v, next %v", src, event.Box, es[1].Route, es[2].Route)
				}
			}
		}
	}
	for _, input := range []string{
		"A -> B: Data {height: 180; vertical-gap: -10}\nB.limit: Timeout {shape: diamond}",
		"A -> B: Data {height: 180; vertical-gap: -174}\nA.limit: Timeout {shape: circle}",
		"A -> B: Data {height: 180; vertical-gap: -60}\nB.limit: Timeout {shape: rectangle; height: 155}",
	} {
		err := layoutError(t, input)
		var located d2ast.Error
		if !errors.As(err, &located) || located.Range.Start.Line != 2 || !strings.Contains(err.Error(), "event overlaps") {
			t.Errorf("expected error on overlapping event, got %v", err)
		}
	}
}

func TestCrossedMessages(t *testing.T) {
	for _, order := range []string{"Buyer; Store", "Store; Buyer"} {
		for _, send := range [][2]string{{"Store -> Buyer", "Buyer -> Store"}, {"Buyer <- Store", "Store <- Buyer"}, {"Store.s -> Buyer.b", "Buyer.b -> Store.s"}} {
			for _, height := range []int{60, 120, 155} {
				src := fmt.Sprintf(`%s
Storefront: {
 shape: edge-group
 %s: Shipped {height: 120; vertical-gap: -80}
 %s: Cancel {height: %d}
}
Store -> Buyer: Too late`, order, send[0], send[1], height)
				g := compile(t, src)
				finiteBounds(t, g)
				es := messages(g)
				first, second := d2exporter.ToConnection(es[0], nil), d2exporter.ToConnection(es[1], nil)
				a, b := first.Route[0], first.Route[1]
				c, d := second.Route[0], second.Route[1]
				if a.Y > b.Y {
					a, b = b, a
				}
				if c.Y > d.Y {
					c, d = d, c
				}
				if a.X != d.X || b.X != c.X || b.Y-a.Y != 120 || c.Y-a.Y != 40 || d.Y-c.Y != float64(height) || es[2].Route[0].Y <= max(d.Y, b.Y) {
					t.Fatalf("%s: incorrect crossing %v / %v", src, first.Route, second.Route)
				}
				if first.GetLabelTopLeft().Y >= (a.Y+b.Y)/2 || second.GetLabelTopLeft().Y <= (c.Y+d.Y)/2 {
					t.Errorf("expected captions outside the crossing: %s", src)
				}
			}
		}
	}
	for _, side := range []string{"outside-top-center", "outside-bottom-center"} {
		g := compile(t, `A -> B: Sent {height: 120; vertical-gap: -80}
B -> A: Cancel {height: 120; label.near: `+side+"}")
		e := d2exporter.ToConnection(messages(g)[1], nil)
		if (e.GetLabelTopLeft().Y > (e.Route[0].Y+e.Route[1].Y)/2) != strings.Contains(side, "bottom") {
			t.Errorf("did not preserve %s", side)
		}
	}
	err := layoutError(t, "A -> B: Sent {height: 120; vertical-gap: -1}\nB -> A: Cancel {height: 120}")
	if err == nil || !strings.Contains(err.Error(), "arrowhead") {
		t.Errorf("crowded crossing: %v", err)
	}
}

func TestSenderRetirementDuringDelivery(t *testing.T) {
	for _, order := range []string{"Client; Worker; Pool", "Pool; Worker; Client"} {
		for _, send := range []string{"Worker -> Client", "Client <- Worker"} {
			for _, retire := range []string{"Pool -> Worker.delete", "Worker.delete <- Pool"} {
				for _, gap := range []int{-90, 0, 1} {
					src := fmt.Sprintf("%s\n%s: Result {height: 180; vertical-gap: %d}\n%s: Retire", order, send, gap, retire)
					g := compile(t, src)
					finiteBounds(t, g)
					es := messages(g)
					a, b := es[0].Route[0], es[0].Route[1]
					cross := obj(t, g, "Worker.delete")
					if max(a.Y, b.Y)-min(a.Y, b.Y) != 180 || cross.Center().Y != max(a.Y, b.Y)+float64(gap) ||
						cross.Center().Y != es[1].Route[0].Y || cross.Center().X != obj(t, g, "Worker").Center().X {
						t.Fatalf("%s: dispatch %v, retirement %v, cross %v", src, es[0].Route, es[1].Route, cross.Box)
					}
				}
			}
		}
	}
	for _, src := range []string{
		"Client; Worker; Pool\nWorker -> Client: Result {height: 180; vertical-gap: -179}\nPool -> Worker.delete: Retire",
		"Pool; Worker; Client\nClient <- Worker: Result {height: 180; vertical-gap: -165}\nWorker.delete <- Pool: Retire",
	} {
		err := layoutError(t, src)
		var d d2ast.Error
		if !errors.As(err, &d) || d.Range.Start.Line != 3 || !strings.Contains(d.Message, "deletion overlaps a message in flight") {
			t.Errorf("%s: expected located cross collision, got %v", src, err)
		}
	}
}
