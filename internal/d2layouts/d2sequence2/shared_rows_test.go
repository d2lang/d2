package sequencediagram_test

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	sequencediagram "github.com/d2lang/d2/internal/d2layouts/d2sequence2"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestFlatTurnaround(t *testing.T) {
	for _, order := range []string{"a; b", "b; a"} {
		for _, request := range []string{"a -> b.work", "b.work <- a"} {
			for _, reply := range []string{"a <- b.work", "b.work -> a"} {
				for _, opt := range []string{"", "icon: ./ok.svg", "label.near: outside-top-center"} {
					g := compile(t, order+"\n"+request+": Request {height: 14; vertical-gap: 0}\n"+reply+": Reply {"+opt+"}")
					finiteBounds(t, g)
					es := messages(g)
					arrival := es[0].Route[1]
					if es[0].SrcArrow {
						arrival = es[0].Route[0]
					}
					a, b := es[1].Route[0], es[1].Route[1]
					if es[1].SrcArrow {
						a, b = b, a
					}
					if *arrival != *a || a.Y != b.Y {
						t.Fatal("changed the receipt time or attachment to make the caption fit")
					}
					resp := d2exporter.ToConnection(es[1], nil)
					if (resp.GetLabelTopLeft().Y > a.Y) == strings.Contains(opt, "outside-top") {
						t.Errorf("unexpected side of flat turnaround for %q", opt)
					}
				}
			}
		}
	}
}

func TestFlatTurnaroundAcrossSharedRow(t *testing.T) {
	for _, run := range []string{
		"a -> b: Ask {height: 80; vertical-gap: 0}\nc -> d: Other {vertical-gap: 0}",
		"a -> b: Ask {height: 80; vertical-gap: -40}\nc -> b: Other {height: 40; vertical-gap: 0}",
	} {
		g := compile(t, "a; b; c; d\n"+run+"\nb -> a: ACK")
		es := messages(g)
		req := es[0].Route[1]
		c := d2exporter.ToConnection(es[2], nil)
		if *req != *es[2].Route[0] || c.GetLabelTopLeft().Y <= req.Y || es[1].Route[1].Y != req.Y {
			t.Fatalf("%s: the intervening message hid the turn", run)
		}
	}
}

func TestShortLostMessageSharesRow(t *testing.T) {
	for _, order := range []string{"App; Hub; DB", "DB; Hub; App"} {
		for _, pair := range []string{
			"App -> DB: Ping {width: 90; target-arrowhead.shape: cross; vertical-gap: 0}\nHub -> DB: Sync",
			"Hub -> DB: Sync {vertical-gap: 0}\nDB <- App: Ping {width: 90; source-arrowhead.shape: cross}",
			"App.work -> DB: Ping {width: 90; target-arrowhead.shape: cross; vertical-gap: 0}\nHub.run -> DB: Sync",
			"App -> DB: Ping {width: 90; target-arrowhead.shape: cross; vertical-gap: 0}\nDB -> App: Sync {width: 90; target-arrowhead.shape: cross}",
		} {
			for _, width := range []int64{0, 250} {
				g, _ := lostMessageLayout(t, order+"\n"+pair, width)
				es := messages(g)
				if es[0].Route[0].Y != es[1].Route[0].Y {
					t.Errorf("%s: messages separated vertically", pair)
				}
				a, b := es[0].Route[0].X, es[0].Route[1].X
				c, d := es[1].Route[0].X, es[1].Route[1].X
				if max(min(a, b), min(c, d)) <= min(max(a, b), max(c, d)) {
					t.Errorf("%s: wires overlap", pair)
				}
				for _, e := range es {
					if e.IsLostSequenceMessage() && math.Abs(e.Route[0].X-e.Route[1].X) != 90 {
						t.Errorf("%s at %d px changed requested lost width", pair, width)
					}
				}
			}
		}
	}
}

func TestNarrowSharedCrossesKeepIntermediateLanesClear(t *testing.T) {
	g, _ := lostMessageLayout(t, `A; M; B; C
M.work.width: 40
A -> M.work: Hold
A.save -> C: Ping {width: 280; target-arrowhead.shape: cross; vertical-gap: 0}
C -> A: Sync {width: 82; target-arrowhead.shape: cross}
M.work -> A: Done`, 265)
	es := messages(g)
	if es[1].Route[1].X >= es[2].Route[1].X {
		t.Fatal("moving an interior lane displaced one cross into another")
	}
}

func TestSharedLostMessageCollision(t *testing.T) {
	for _, src := range []string{
		"App -> DB: Ping {width: 280; target-arrowhead.shape: cross; vertical-gap: 0}\nHub -> DB: Sync",
		"App -> DB: Ping {width: 280; target-arrowhead.shape: cross; vertical-gap: 0}\na -> b: Other {height: 80; vertical-gap: -80}\nHub -> DB: Sync",
		"DB <- App: Ping {width: 280; source-arrowhead.shape: cross; vertical-gap: 0}\nDB -> Hub: Sync",
		"App -> DB: Ping {width: 40; target-arrowhead.shape: cross; vertical-gap: 0; icon: ./icon.svg; style.font-size: 36}\nHub -> DB: Sync",
		"App -> DB: Caption too wide for the first lane {width: 40; target-arrowhead.shape: cross; vertical-gap: 0}\nHub -> DB: Sync",
		"App -> DB: Ping {width: 180; target-arrowhead.shape: cross; vertical-gap: 0}\nDB -> App: Sync {width: 180; target-arrowhead.shape: cross}",
	} {
		err := layoutError(t, "App; Hub; DB\n"+src)
		var d d2ast.Error
		if !errors.As(err, &d) || d.Range.Path != "shared.d2" || !strings.Contains(d.Message, "overlap on a shared row") {
			t.Errorf("%s: expected located overlap, got %v", src, err)
		}
	}
}

func layoutError(t *testing.T, src string) error {
	t.Helper()
	g, _, err := d2compiler.Compile("shared.d2", strings.NewReader("shape: sequence-diagram\n"+src), nil)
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
	return sequencediagram.Layout(t.Context(), g)
}

func TestQuickHorizontalTurnaround(t *testing.T) {
	for _, order := range []string{"Client; API", "API; Client"} {
		for _, reply := range []string{"API -> Client: Response", "Client <- API: Response {style.stroke-dash: 3}"} {
			for _, gap := range []int{8, 16, 20, 48} {
				src := fmt.Sprintf("%s\nClient -> API: Request {vertical-gap: %d}\n%s", order, gap, reply)
				g := compile(t, src)
				finiteBounds(t, g)
				es := messages(g)
				c := d2exporter.ToConnection(es[1], nil)
				request, response := es[0].Route[0].Y, c.Route[0].Y
				y := c.GetLabelTopLeft().Y
				if response-request != float64(gap) || gap < 48 && y <= response || gap == 48 && (y <= request || y+float64(c.LabelHeight) >= response) {
					t.Fatalf("%s: request at %g, response at %g, reply label at %g", src, request, response, y)
				}
			}
		}
	}
	g := compile(t, "Client -> API: Request {vertical-gap: 16}\nAPI -> Client: Response {label.near: outside-top-center}")
	c := d2exporter.ToConnection(messages(g)[1], nil)
	if c.GetLabelTopLeft().Y >= c.Route[0].Y || c.SequenceLabelOffsetY != 0 {
		t.Fatal("pinned reply moved")
	}
}

func TestQuickSuccessiveSends(t *testing.T) {
	for _, tc := range []struct {
		first, second string
	}{
		{"Shop -> Bank: Authorize", "Shop -> Bank: Capture"},
		{"Bank <- Shop: Authorize", "Bank <- Shop: Capture"},
		{"Shop -> Bank: Authorize", "Shop -> Ledger: Record"},
		{"Shop -> Bank.hold: Authorize", "Bank -> Shop: Confirm"},
		{"Shop -> Bank: Authorize", "Shop -> Shop: Save"},
		{"Shop -> Bank: Authorize", "Shop -> Bank: Capture {icon.shape: circle}"},
		{"Shop -> Bank: Authorize", "Shop -> Bank: |md **Capture** |"},
	} {
		for _, gap := range []int{8, 16, 48} {
			src := fmt.Sprintf("Shop; Bank; Ledger\n%s {vertical-gap: %d}\n%s\nShop -> Bank: Check", tc.first, gap, tc.second)
			g := compile(t, src)
			finiteBounds(t, g)
			es := messages(g)
			c := d2exporter.ToConnection(es[1], nil)
			if c.Route[0].Y-es[0].Route[0].Y != float64(gap) {
				t.Fatalf("changed the requested interval in %s", src)
			}
			y := c.GetLabelTopLeft().Y
			if gap < 48 && y <= c.Route[len(c.Route)-1].Y || gap == 48 && y >= c.Route[0].Y {
				t.Fatalf("incorrect caption side at %v on %v for %s", y, c.Route[0], src)
			}
			next := d2exporter.ToConnection(es[2], nil)
			if y+float64(c.LabelHeight) >= next.GetLabelTopLeft().Y {
				t.Fatalf("next caption overlaps in %s", src)
			}
		}
	}
}

func TestShortBurstKeepsMiddleCaptionOnItsOwnArrow(t *testing.T) {
	g := compile(t, "Shop -> Bank: Authorize {vertical-gap: 16}\nShop -> Bank: Capture {vertical-gap: 16}\nShop -> Bank: Refund")
	finiteBounds(t, g)
	es := messages(g)
	for i, e := range es {
		c := d2exporter.ToConnection(e, nil)
		at := c.GetLabelTopLeft()
		top, bottom := at.Y, at.Y+float64(c.LabelHeight)
		if y := c.Route[0].Y; y != es[0].Route[0].Y+16*float64(i) || (i == 0 && bottom > y) || (i == 1 && (top <= y-16 || bottom >= y+16)) || (i == 2 && top < y) {
			t.Fatalf("step %d, label %.1f–%.1f, wire %.1f", i+1, top, bottom, y)
		}
	}
	for _, second := range []string{"Log -> DB: Save", "Shop -> Bank: Charge {label.near: outside-top-center}"} {
		g := compile(t, "Shop; Bank; Log; DB\nShop -> Bank: Authorize {vertical-gap: 16}\n"+second)
		c := d2exporter.ToConnection(messages(g)[1], nil)
		if c.GetLabelTopLeft().Y >= c.Route[0].Y {
			t.Fatalf("moved disjoint or pinned caption %s", second)
		}
	}
}
