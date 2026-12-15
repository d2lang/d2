package sequencediagram_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/label"
)

func TestSequenceLoopBendClearsActivation(t *testing.T) {
	for _, text := range []string{"Validate", "Check purchase details"} {
		g := compile(t, `a -> b.work: request
b.work: `+text+`
b.work -> b.work: validate
b.work -> a: reply`)
		want := label.OutsideRightMiddle
		if text != "Validate" {
			want = label.OutsideLeftMiddle
		}
		caption := checkActivationCaption(t, g, "b.work", want)
		if caption.TopLeft.X+caption.Width >= messages(g)[1].Route[1].X {
			t.Fatal("the loop's vertical segment crosses the activation caption")
		}
	}
}

func TestSequencePinnedActivationEnds(t *testing.T) {
	for _, pos := range []label.Position{label.OutsideTopCenter, label.OutsideLeftTop, label.OutsideRightBottom, label.OutsideBottomLeft} {
		g := compile(t, fmt.Sprintf(`Client; Handler; Worker
Handler.job: Commit transaction {label.near: %s}
Client -> Worker: Before
Client -> Handler.job: Request
Handler.job -> Worker: Finish {source-arrowhead: Ack}
Worker -> Client: After`, strings.ToLower(strings.ReplaceAll(pos.String(), "_", "-"))))
		box := checkActivationCaption(t, g, "Handler.job", pos)
		for _, e := range messages(g) {
			c := d2exporter.ToConnection(e, nil)
			if c.SrcLabel != nil {
				p := c.GetArrowheadLabelPosition(false)
				if box.TopLeft.X+box.Width > p.X && p.X+float64(c.SrcLabel.LabelWidth) > box.TopLeft.X && p.Y+float64(c.SrcLabel.LabelHeight) > box.TopLeft.Y && box.TopLeft.Y+box.Height > p.Y {
					t.Errorf("endpoint label overlaps %v", pos)
				}
			}
		}
	}
}

func TestSequenceTurnaroundEndpointCaptions(t *testing.T) {
	for _, pair := range [][2]string{{"L -> R", "R -> L"}, {"R -> L", "L -> R"}, {"R <- L", "L <- R"}, {"L <- R", "R <- L"}} {
		for _, h := range []int{0, 120} {
			g := compile(t, fmt.Sprintf(`L; R
%s: Request {height: 80; vertical-gap: 0; source-arrowhead: Input; target-arrowhead: Output}
%s: Response {height: %d; source-arrowhead: From; target-arrowhead: To}`, pair[0], pair[1], h))
			finiteBounds(t, g)
			es := messages(g)
			for i, e := range es {
				c := d2exporter.ToConnection(e, nil)
				a, b := c.Route[0], c.Route[1]
				text := c.GetLabelTopLeft()
				for _, dst := range []bool{false, true} {
					tag := c.SrcLabel
					if dst {
						tag = c.DstLabel
					}
					p := c.GetArrowheadLabelPosition(dst)
					y := a.Y + (p.X+float64(tag.LabelWidth)/2-a.X)*(b.Y-a.Y)/(b.X-a.X)
					if i == 0 && p.Y+float64(tag.LabelHeight) >= y || i == 1 && p.Y <= y {
						t.Errorf("%s: %s rests inside turn", pair[i], tag.Label)
					}
					if p.X+float64(tag.LabelWidth) > text.X && text.X+float64(c.LabelWidth) > p.X {
						t.Errorf("caption and %q need separate horizontal runs", tag.Label)
					}
				}
			}
		}
	}
}

func TestSequenceNestedBarBesideWideParent(t *testing.T) {
	g := compile(t, `A; B; C
B.job: Handling upload {label.near: center-center}
B.job.store: Store profile
A -> B.job: Begin
B.job -> B.job.store: Verify
B.job.store -> C: Persist
B.job -> A: Done`)
	parent := obj(t, g, "B.job")
	child := obj(t, g, "B.job.store")
	if child.Center().X < parent.TopLeft.X+parent.Width || child.TopLeft.X > parent.TopLeft.X+parent.Width {
		t.Fatalf("child bar must sit on the visible edge of its parent, got %v / %v", child.Box, parent.Box)
	}
	checkActivationCaption(t, g, "B.job.store", label.OutsideRightMiddle)
}

func TestSequenceImmediateReplyChain(t *testing.T) {
	for _, actors := range []string{"App; DB", "DB; App"} {
		for _, arrow := range []string{"->", "<-"} {
			for _, tc := range []struct {
				height int
				opts   string
			}{
				{20, ""},
				{30, "; icon.shape: diamond"},
				{80, "; source-arrowhead: Start; target-arrowhead: End"},
			} {
				src := actors
				for i, pair := range [][2]string{{"App", "DB"}, {"DB", "App"}, {"App", "DB"}} {
					h, gap := tc.height, "; vertical-gap: 0"
					if i == 0 {
						h = max(42, h)
					}
					if i == 2 {
						h, gap = 0, ""
					}
					src += fmt.Sprintf("\n%s %s %s: Send %d {height: %d%s%s}", pair[0], arrow, pair[1], i, h, gap, tc.opts)
				}
				g := compile(t, src)
				finiteBounds(t, g)
				es := messages(g)
				mid := d2exporter.ToConnection(es[1], nil)
				p := mid.GetLabelTopLeft()
				if p.Y+float64(mid.LabelHeight) >= es[2].Route[0].Y {
					t.Fatalf("middle caption crosses flat reply for %s", src)
				}
				if es[2].Route[0].Y-min(es[0].Route[0].Y, es[0].Route[1].Y) != float64(max(42, tc.height)+tc.height) {
					t.Fatal("clearing the middle caption changed the timing")
				}
				if mid.SrcLabel != nil {
					for j, side := range []string{"top", "split", "bottom"} {
						if es[j].SequenceEndpointSide != side {
							t.Errorf("message %d: want %s, got %q", j, side, es[j].SequenceEndpointSide)
						}
					}
				}
			}
		}
	}
}

func TestSequenceTurnAcrossDifferentLanes(t *testing.T) {
	for _, order := range []string{"B; A; C", "C; A; B"} {
		g := compile(t, order+`
A -> B: Send {height: 80; vertical-gap: 0; label.near: outside-bottom-center}
B -> C: Relay {height: 120; vertical-gap: 0}
C -> B: ACK`)
		finiteBounds(t, g)
		c := d2exporter.ToConnection(messages(g)[0], nil)
		if c.GetLabelTopLeft().Y <= (c.Route[0].Y+c.Route[1].Y)/2 {
			t.Fatal("explicit caption must stay below the first leg")
		}
	}
	err := layoutError(t, `A -> B: Send {height: 42; vertical-gap: 0; source-arrowhead: Info; target-arrowhead: Status}
B -> A: Reply {height: 20; vertical-gap: 0; source-arrowhead: Info; target-arrowhead: Status}
A -> B: Done {source-arrowhead: Info; target-arrowhead: Status}`)
	if err == nil || !strings.Contains(err.Error(), "immediate replies overlap") || !strings.Contains(err.Error(), "shared.d2:") {
		t.Fatalf("expected source location for unreadable reply chain, got %v", err)
	}
}

func TestSequenceStackedTurnPreservesPinnedSide(t *testing.T) {
	for _, top := range []bool{true, false} {
		first, second := "; label.near: outside-bottom-center", ""
		if top {
			first, second = "", "; label.near: outside-top-center"
		}
		g := compile(t, fmt.Sprintf(`a -> b.work: Request {height: 14; vertical-gap: 0%s}
b.work -> a: Reply {height: 14%s}`, first, second))
		finiteBounds(t, g)
		es := messages(g)
		request, reply := d2exporter.ToConnection(es[0], nil), d2exporter.ToConnection(es[1], nil)
		a, b := request.GetLabelTopLeft(), reply.GetLabelTopLeft()
		if a.Y+float64(request.LabelHeight) >= b.Y || top && b.Y+float64(reply.LabelHeight) >= request.Route[0].Y || !top && a.Y <= reply.Route[1].Y {
			t.Errorf("overlapping or misplaced captions at %v and %v", a, b)
		}
	}
}

func TestSequenceReplyAfterNeighborArrival(t *testing.T) {
	g := compile(t, `Client; API; Cache
Client -> API: Receive {height: 110; vertical-gap: -60; target-arrowhead: To}
Cache -> API: Arrive {height: 65; vertical-gap: 0}
API -> Client: Confirm {source-arrowhead: From}`)
	es := messages(g)
	in, out := d2exporter.ToConnection(es[0], nil), d2exporter.ToConnection(es[2], nil)
	if out.Route[0].Y-in.Route[1].Y != 5 || out.GetLabelTopLeft().Y <= out.Route[0].Y || in.GetArrowheadLabelPosition(true).Y+float64(in.DstLabel.LabelHeight) >= out.GetArrowheadLabelPosition(false).Y {
		t.Fatal("nearby arrivals must keep their own time and clear the reply and its endpoint label")
	}
}

func TestSequenceInlineTurnKeepsCompactLanes(t *testing.T) {
	for _, order := range []string{"A; B", "B; A"} {
		g := compile(t, order+`
A -> B: Request {height: 14; vertical-gap: 0; source-arrowhead: Req; target-arrowhead: Res}
B -> A: Reply {height: 14; source-arrowhead: Req; target-arrowhead: Res; label.near: center-center}
A -> B: Next`)
		es := messages(g)
		c := d2exporter.ToConnection(es[1], nil)
		p := c.GetLabelTopLeft()
		center := (c.Route[0].Y + c.Route[1].Y) / 2
		if p.Y >= center || p.Y+float64(c.LabelHeight) <= center || g.Root.Width > 400 {
			t.Fatalf("shallow reply should stay on its wire at a compact width, got %v and width %g", p, g.Root.Width)
		}
	}
}
