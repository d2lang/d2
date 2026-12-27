package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
)

func TestLifetimeEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		reversed   bool
	}{
		{"forward", "Queue -> Worker.create: Create worker; Worker -> Queue: Ready; Queue -> Worker.delete: Delete worker", false},
		{"reverse", "Worker.create <- Queue: Create worker; Worker -> Queue: Ready; Worker.delete <- Queue: Delete worker", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, `Queue; Worker: Long worker {width: 200; height: 74}
Queue -> Client: First
`+tc.code+`
Queue -> Client: Last`)
			finiteBounds(t, g)
			w, end := obj(t, g, "Worker"), obj(t, g, "Worker.delete")
			es := messages(g)
			tip := func(e *d2graph.Edge) (float64, float64) {
				p := e.Route[1]
				if tc.reversed {
					p = e.Route[0]
				}
				return p.X, p.Y
			}
			if x, y := tip(es[1]); x != w.TopLeft.X || y != w.Center().Y {
				t.Fatalf("start arrow misses header: %v,%v header=%v", x, y, w.Box)
			}
			if x, y := tip(es[3]); x != end.TopLeft.X || y != end.Center().Y || w.Center().X != end.Center().X {
				t.Fatalf("stop arrow misses cross: %v,%v end=%v", x, y, end.Box)
			}
			if w.TopLeft.Y <= es[0].Route[0].Y || w.TopLeft.Y+w.Height >= es[2].Route[0].Y {
				t.Fatal("header overlaps adjacent messages")
			}
			var lines int
			for _, e := range g.Edges {
				if e.Src == w && d2sequence.IsLifelineEnd(e.Dst) {
					lines++
					if e.Route[0].Y != w.TopLeft.Y+w.Height || e.Route[1].Y != end.TopLeft.Y {
						t.Fatalf("lifeline escaped worker lifetime: %v", e.Route)
					}
				}
			}
			if lines != 1 {
				t.Fatalf("worker has %d guides", lines)
			}
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var marker bool
			for _, s := range d.Shapes {
				if s.ID == "Worker.create" || s.SequenceRole == "span" {
					t.Fatalf("duplicate header or stray span: %s", s.ID)
				}
				if s.ID == "Worker.delete" && s.SequenceRole == "delete" && s.StrokeWidth == 2 {
					marker = true
				}
			}
			if !marker {
				t.Fatal("missing termination marker")
			}
			for _, c := range d.Connections {
				if c.SequenceRole != "message" {
					continue
				}
				target := c.Dst
				if c.SrcArrow != d2target.NoArrowhead {
					target = c.Src
				}
				if c.Label == "Create worker" && target != "Worker" || c.Label == "Delete worker" && target != "Worker.delete" {
					t.Fatalf("%s target: %s", c.Label, target)
				}
			}
		})
	}
}

func TestCreationClearsOutsideLabel(t *testing.T) {
	for _, tc := range []struct {
		actors, near, call string
		reversed, fromLeft bool
	}{
		{"Queue; Worker", "outside-left-center", "Queue -> Worker.create", false, true},
		{"Queue; Worker", "outside-left-center", "Worker.create <- Queue", true, true},
		{"Worker; Queue", "outside-right-center", "Queue -> Worker.create", false, false},
		{"Worker; Queue", "outside-right-center", "Worker.create <- Queue", true, false},
	} {
		g := compile(t, tc.actors+"\nWorker: PDF worker {width: 58; height: 52; label.near: "+tc.near+"}\n"+tc.call+": Start {height: 24}\nWorker -> Queue: PDF ready")
		finiteBounds(t, g)
		w := obj(t, g, "Worker")
		e := messages(g)[0]
		tip, tail := e.Route[1], e.Route[0]
		if tc.reversed {
			tip, tail = tail, tip
		}
		if tip.Y != w.Center().Y || tip.Y-tail.Y != 24 {
			t.Fatalf("incorrect arrival time on %s: %v", tc.call, e.Route)
		}
		clearance := tip.X - w.TopLeft.X - w.Width
		if tc.fromLeft {
			clearance = w.TopLeft.X - tip.X
		}
		if clearance < float64(w.LabelDimensions.Width)+5 || math.Abs(tail.X-tip.X) < float64(e.LabelDimensions.Width)+48 {
			t.Fatalf("%s: missing room for the label or arrow: %v, worker %v", tc.call, e.Route, w.Box)
		}
	}
	// A label on the other side must not move the tip away from the shape.
	g := compile(t, "Queue; Worker: PDF worker {label.near: outside-right-center}\nQueue -> Worker.create: Start")
	if messages(g)[0].Route[1].X != obj(t, g, "Worker").TopLeft.X {
		t.Fatal("far-side caption moved the creation tip")
	}
}

func TestLifetimeSelfDelete(t *testing.T) {
	for _, src := range []string{"Worker -> Worker.delete: Exit", "Worker.delete <- Worker: Exit"} {
		g := compile(t, src)
		finiteBounds(t, g)
		end := obj(t, g, "Worker.delete")
		e := messages(g)[0]
		from, to := e.Route[0], e.Route[3]
		if e.SrcArrow {
			from, to = to, from
		}
		if from.Y >= to.Y || to.Y != end.Center().Y || to.X != end.TopLeft.X+end.Width || from.X != end.Center().X {
			t.Fatalf("%s: exit %v to %v, cross %v", src, from, to, end.Box)
		}
		c := d2exporter.ToConnection(e, nil)
		p := c.GetLabelTopLeft()
		if p.Y+float64(c.LabelHeight) > from.Y {
			t.Fatalf("label intersects self-call: %v", p)
		}
	}
}

func TestLifetimeRepeatsAndGroups(t *testing.T) {
	g := compile(t, `layout.mirrored: true
Queue
pool: Workers {shape: actor-group; w: Worker {style.stroke: red}}
before: {shape: sequence-diagram-checkpoint}
frame: Start {
  shape: edge-group
  Queue -> pool.w.create: Launch
}
during: {shape: sequence-diagram-checkpoint}
Queue -> pool.w.job: Run
pool.w.job -> Queue: Done
Queue -> pool.w.delete: Stop
after: {shape: sequence-diagram-checkpoint}`)
	finiteBounds(t, g)
	w, frame, end := obj(t, g, "pool.w"), obj(t, g, "frame"), obj(t, g, "pool.w.delete")
	if pool := obj(t, g, "pool"); pool.TopLeft.Y+float64(pool.LabelDimensions.Height) >= frame.TopLeft.Y {
		t.Fatal("participant group title covered by start frame")
	}
	if w.TopLeft.Y < frame.TopLeft.Y || w.TopLeft.Y+w.Height > frame.TopLeft.Y+frame.Height {
		t.Fatal("start frame missed the header")
	}
	header := obj(t, g, "pool.w.during")
	if header.TopLeft.Y <= w.Center().Y || header.TopLeft.Y >= end.Center().Y {
		t.Fatal("checkpoint outside lifetime")
	}
	obj(t, g, "Queue.mirror")
	for _, o := range g.Objects {
		switch o.AbsID() {
		case "pool.w.before", "pool.w.after", "pool.w.mirror":
			t.Fatalf("out-of-lifetime repeat %s", o.AbsID())
		}
	}
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range d.Shapes {
		if s.SequenceRole == "delete" && s.Stroke != "red" {
			t.Fatal("marker lost actor stroke")
		}
	}
}

func TestLifetimeAfterNoteReflow(t *testing.T) {
	g := compile(t, `Queue; Worker; Store
Queue -> Worker.create: Start
Queue -> Worker.job: Work
Worker.n: Awaiting the server {shape: page}
Worker.job -> Store: Get
Worker.job -> Queue: Done
Queue -> Worker.delete: Stop`)
	finiteBounds(t, g)
	if w, e := obj(t, g, "Worker"), messages(g)[0]; math.Abs(w.Center().Y-e.Route[1].Y) > .01 || w.TopLeft.X != e.Route[1].X {
		t.Fatalf("displaced note reset header %v, arrow %v", w.Box, e.Route)
	}
}

func TestLifetimeCheckpointHeight(t *testing.T) {
	var beforeGap, afterGap float64
	for i, height := range []string{"60", "500"} {
		g := compile(t, `Queue: {height: 60}
Worker: {height: `+height+`}
before: {shape: sequence-diagram-checkpoint}
Queue -> Worker.create
during: {shape: sequence-diagram-checkpoint}
Queue -> Worker.delete
after: {shape: sequence-diagram-checkpoint}`)
		finiteBounds(t, g)
		before, after := obj(t, g, "Queue.before"), obj(t, g, "Queue.after")
		queue, worker, end := obj(t, g, "Queue"), obj(t, g, "Worker"), obj(t, g, "Worker.delete")
		b, a := before.TopLeft.Y-queue.TopLeft.Y-queue.Height, after.TopLeft.Y-end.TopLeft.Y-end.Height
		if i == 0 {
			beforeGap, afterGap = b, a
		} else if b != beforeGap || a != afterGap {
			t.Fatalf("resizing absent worker changed checkpoint gaps from (%g, %g) to (%g, %g)", beforeGap, afterGap, b, a)
		}
		during := obj(t, g, "Worker.during")
		if during.TopLeft.Y < worker.TopLeft.Y+worker.Height || during.TopLeft.Y+during.Height > end.TopLeft.Y {
			t.Fatal("live worker overlaps adjacent messages")
		}
	}
}

func TestLifetimeSharedSelfDelete(t *testing.T) {
	for _, src := range []string{"Worker -> Worker.delete: Exit", "Worker.delete <- Worker: Exit"} {
		g := compile(t, "Queue -> Worker: Stop {vertical-gap: 0}\n"+src)
		finiteBounds(t, g)
		es := messages(g)
		request, exit := es[0], es[1]
		start, end := exit.Route[0], exit.Route[3]
		if exit.SrcArrow {
			start, end = end, start
		}
		cross := obj(t, g, "Worker.delete")
		if request.Route[1].X != start.X || request.Route[1].Y != start.Y || start.Y >= cross.TopLeft.Y || end.Y != cross.Center().Y {
			t.Fatalf("%s: request at %v, exit at %v to %v, cross at %v", src, request.Route[1], start, end, cross.Center())
		}
	}
}
