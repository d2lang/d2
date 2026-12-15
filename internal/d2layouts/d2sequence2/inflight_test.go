package sequencediagram_test

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	sequencediagram "github.com/d2lang/d2/internal/d2layouts/d2sequence2"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestLostMessageDirection(t *testing.T) {
	for _, order := range []string{"Client; Server", "Server; Client"} {
		for _, script := range []string{
			"Server -> Client: 201 {target-arrowhead.shape: cross; width: 90; height: 20}",
			"Client <- Server: 201 {source-arrowhead.shape: cross; width: 90; height: 20}",
		} {
			t.Run(order+"/"+script[:16], func(t *testing.T) {
				g := compile(t, order+"\n"+script+"\nClient -- Client: Timeout\nClient -> Server: Retry")
				finiteBounds(t, g)
				client, server := obj(t, g, "Client"), obj(t, g, "Server")
				e := messages(g)[0]
				sender, receiver, a, b := e.Src, e.Dst, e.Route[0], e.Route[1]
				if e.SrcArrow {
					sender, receiver, a, b = receiver, sender, b, a
				}
				if sender != server || receiver != client || a.X != server.Center().X ||
					b.X != a.X+math.Copysign(90, client.Center().X-a.X) || b.Y != a.Y+20 {
					t.Fatalf("unexpected endpoints %s %v to %s %v, caption %v", sender.ID, a, receiver.ID, b, e.LabelDimensions)
				}
				c := d2exporter.ToConnection(e, nil)
				p := c.GetLabelTopLeft()
				if p.X < min(a.X, b.X) || p.X+float64(c.LabelWidth) > max(a.X, b.X) {
					t.Fatal("caption extends past the visible leg")
				}
			})
		}
	}
	g := compile(t, `classes.missing: {target-arrowhead.shape: cross; width: 60}
a.work -> b: {class: missing}
a.work -> b: {target-arrowhead.shape: cross}
a.work -> b: {width: 60}
a.work -> b.delete: {target-arrowhead.shape: cross; width: 60}`)
	es := messages(g)
	if es[0].Route[0].X != obj(t, g, "a.work").TopLeft.X+obj(t, g, "a.work").Width || es[0].Route[1].X-es[0].Route[0].X != 60 {
		t.Fatal("distance must start at the sending activation")
	}
	for _, e := range es[1:3] {
		if e.Route[1].X != obj(t, g, "b").Center().X {
			t.Errorf("unrelated message %s did not reach the actor", e.AbsID())
		}
	}
	if es[3].Route[1].X != obj(t, g, "b.delete").TopLeft.X {
		t.Fatal("width changed a deletion endpoint")
	}
}

func lostMessageLayout(t *testing.T, src string, width int64) (*d2graph.Graph, []d2ast.Error) {
	t.Helper()
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	g, _, err := d2compiler.Compile("example.d2", strings.NewReader("shape: sequence-diagram\n"+src), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true})
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	if width > 0 {
		err = sequencediagram.LayoutToWidth(ctx, g, sequencediagram.FitOptions{Width: width, Pad: 24, Ruler: ruler}, nil)
	} else {
		err = sequencediagram.Layout(ctx, g)
	}
	if err != nil {
		t.Fatal(err)
	}
	finiteBounds(t, g)
	return g, warnings
}

func TestLostMessageWidthWarnings(t *testing.T) {
	for _, tc := range []struct{ message, reason string }{
		{"201 {width: 90; target-arrowhead.shape: cross}", ""},
		{"Too long to fit {width: 30; target-arrowhead.shape: cross}", "fit the caption"},
		{"201 {width: 1000; target-arrowhead.shape: cross}", "clear of the recipient"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			src := "a -> b: " + tc.message + "\na -> b: Another much longer message to make the layout try several wraps"
			g, warnings := lostMessageLayout(t, src, 360)
			if tc.reason == "" {
				if len(warnings) > 0 {
					t.Fatal(warnings)
				}
			} else if len(warnings) != 1 || warnings[0].Code != "sequence-message-width" || warnings[0].Range.Path != "example.d2" || !strings.Contains(warnings[0].Message, tc.reason) {
				t.Fatalf("warnings: %v", warnings)
			}
			e := messages(g)[0]
			if e.Route[1].X >= obj(t, g, "b").Center().X || e.Route[1].X-e.Route[0].X < float64(e.LabelDimensions.Width) {
				t.Fatal("adjusted leg must fit and stop short of the recipient")
			}
		})
	}
}

func TestLostMessageClearsMiddleLane(t *testing.T) {
	for _, order := range []string{"A; B; C", "C; B; A"} {
		for _, msg := range []string{"A -> C: Lost {width: 131; target-arrowhead.shape: cross}", "C <- A: Lost {width: 131; source-arrowhead.shape: cross}"} {
			for _, bar := range []bool{false, true} {
				src := order + "\n" + msg
				if bar {
					src = order + "\nB.work.width: 36\nA -> B.work\n" + msg + "\nB.work -> C"
				}
				g, ws := lostMessageLayout(t, src, 0)
				if len(ws) != 1 || ws[0].Code != "sequence-message-width" || !strings.Contains(ws[0].Message, "intervening") {
					t.Fatalf("%s: warnings %v", src, ws)
				}
				e := messages(g)[0]
				middle := obj(t, g, "B").Center().X
				clearance := 0.
				if bar {
					e = messages(g)[1]
					s := obj(t, g, "B.work")
					middle, clearance = s.Center().X, s.Width/2
				}
				c := d2exporter.ToConnection(e, nil)
				srcAdj, dstAdj := c.ArrowheadAdjustmentsForWidths(e.EndpointStrokeWidths())
				a, b, adjustment := e.Route[0], e.Route[1], dstAdj
				if e.SrcArrow {
					a, b, adjustment = b, a, srcAdj
				}
				w, _ := d2target.CrossArrowhead.Dimensions(c.StrokeWidth)
				center := b.X + adjustment.X - math.Copysign(w/2-1.5*c.StrokeWidth, b.X-a.X)
				if math.Abs(center-middle) < clearance+w/2+5 {
					t.Fatalf("%s: cross at %g overlaps lane %g", src, center, middle)
				}
				if diff := math.Abs(math.Abs(b.X-a.X) - 131); diff > clearance+w/2+7 {
					t.Fatalf("%s: adjusted width by %g px, beyond nearest gap", src, diff)
				}
			}
		}
	}
}

func TestLostMessageClearsRecipientActivation(t *testing.T) {
	g, ws := lostMessageLayout(t, `A; B
B.work.width: 80
A -> B.work
A -> B: {width: 90; target-arrowhead.shape: cross}
B.work -> A`, 0)
	bar := obj(t, g, "B.work")
	tip := messages(g)[1].Route[1]
	if len(ws) != 1 || tip.X >= bar.TopLeft.X {
		t.Fatalf("cross at %v should clear the bar at %v, warnings %v", tip, bar.TopLeft, ws)
	}
}

func TestLostMessageClearRunIsUnchanged(t *testing.T) {
	g, ws := lostMessageLayout(t, `A; B; C
A -> C: Lost {width: 170; target-arrowhead.shape: cross}
A -> C: Lost {width: 100; target-arrowhead.shape: cross}`, 0)
	for i, want := range []float64{170, 100} {
		e := messages(g)[i]
		if len(ws) != 0 || e.Route[1].X-e.Route[0].X != want {
			t.Fatalf("unobstructed leg %d changed: %v", i, ws)
		}
	}
}

func TestSlantedTurnaround(t *testing.T) {
	for _, order := range []string{"app; router; ledger", "ledger; router; app"} {
		for _, reply := range []string{"ledger -> router", "router <- ledger"} {
			t.Run(order+"/"+reply, func(t *testing.T) {
				g := compile(t, order+`
app -> router: Ping {height: 80; vertical-gap: 0}
ledger <- router: Forward {height: 80; vertical-gap: 0}
`+reply+`: Reply {height: 80; vertical-gap: 0; style.stroke-dash: 3}
router -> app: Pong {height: 80}`)
				finiteBounds(t, g)
				es := messages(g)
				end := es[0].Route[0]
				for _, e := range es {
					a, b := e.Route[0], e.Route[1]
					if e.SrcArrow {
						a, b = b, a
					}
					if *a != *end || b.Y != a.Y+80 {
						t.Fatalf("expected exact turn at %v, got %v -> %v", end, a, b)
					}
					end = b
				}
			})
		}
	}
}

func TestShallowTurnaroundCaptions(t *testing.T) {
	for _, opt := range []string{"", "; icon: ./ok.svg", "; label.near: outside-top-center"} {
		g := compile(t, `a -> b.work: Request {height: 14; vertical-gap: 0}
b.work -> a: Reply {height: 14`+opt+`}`)
		finiteBounds(t, g)
		es := messages(g)
		if *es[0].Route[1] != *es[1].Route[0] {
			t.Fatal("changed the receipt time or attachment to make the caption fit")
		}
		reply := d2exporter.ToConnection(es[1], nil)
		below := reply.GetLabelTopLeft().Y > es[1].Route[0].Y
		if below == strings.Contains(opt, "outside-top") {
			t.Errorf("unexpected side of turnaround for %q", opt)
		}
	}
}
