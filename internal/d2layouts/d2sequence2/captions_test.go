package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func checkActivationCaption(t *testing.T, g *d2graph.Graph, name string, want label.Position) *geo.Box {
	t.Helper()
	s := obj(t, g, name)
	if s.LabelPosition == nil || *s.LabelPosition != want.String() {
		t.Fatalf("expected activation label at %s", want)
	}
	w, h := float64(s.LabelDimensions.Width), float64(s.LabelDimensions.Height)
	caption := geo.NewBox(want.GetPointOnBox(s.Box, label.PADDING, w, h), w, h)
	for _, edge := range messages(g) {
		c := d2exporter.ToConnection(edge, nil)
		if !c.HasLabel() {
			continue
		}
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		if caption.Overlaps(*geo.NewBox(geo.NewPoint(x, y), w, h)) {
			t.Errorf("activation caption %v covered by %q", caption, c.Label)
		}
	}
	finiteBounds(t, g)
	return caption
}

func TestActivationCaptionTriesOppositeSideFirst(t *testing.T) {
	const calls = `api.work -> db: SELECT account
db -> api.work: Account`
	g := compile(t, "api.work: Loading account\n"+calls)
	checkActivationCaption(t, g, "api.work", label.OutsideLeftMiddle)
	es := messages(g)
	if got := es[1].Route[0].Y - es[0].Route[0].Y; got != 46 {
		t.Fatalf("clear left side should not change the row spacing, got %v", got)
	}
	explicit := compile(t, "api.work: Loading account {label.near: outside-left-center}\n"+calls)
	if g.Root.Width != explicit.Root.Width || obj(t, g, "db").Center().X != obj(t, explicit, "db").Center().X {
		t.Fatal("the previous caption position still consumes lane space")
	}
}

func TestActivationCaptionClearsSharedRow(t *testing.T) {
	g := compile(t, `client; api; db
api.work: Loading account
client -> api.work: Begin
client -> api.work: Received {vertical-gap: 0}
db -> api.work: Account
api -> client: End
client -> db: Next`)
	checkActivationCaption(t, g, "api.work", label.OutsideRightMiddle)
	es := messages(g)
	if es[1].Route[0].Y != es[2].Route[0].Y || es[4].Route[0].Y-es[3].Route[0].Y != 46 {
		t.Fatal("clearing the activation changed the shared or following row")
	}
}

func TestActivationCaptionHonorsPlacementAndGaps(t *testing.T) {
	g := compile(t, `api.work: Loading account {label.near: outside-right-center}
api.work -> db: SELECT account {vertical-gap: 13}
db -> api.work: Account`)
	if *obj(t, g, "api.work").LabelPosition != label.OutsideRightMiddle.String() || messages(g)[1].Route[0].Y-messages(g)[0].Route[0].Y != 13 {
		t.Fatal("explicit label position and gap should win")
	}
	g = compile(t, `client; api
api.work: Loading account
client -> api.work: Begin
api.work -> client: End`)
	checkActivationCaption(t, g, "api.work", label.OutsideRightMiddle)
}

func TestActivationCaptionClearsSelfMessage(t *testing.T) {
	g := compile(t, `api.work: Loading account
api.work -> api.work: Check {label.near: center-center}`)
	checkActivationCaption(t, g, "api.work", label.OutsideLeftMiddle)
}

func TestActivationCaptionClearsBranchGuard(t *testing.T) {
	g := compile(t, `api; db
api.work: Loading account
api.work -> db: Start
decision: Retry {
 shape: edge-group {branched: true}
 yes: Cached value {api.work -> db: Cached}
 no: Missing value {api.work -> db: Fetch}
}
api.work -> db: Done`)
	s, guard := obj(t, g, "api.work"), obj(t, g, "decision.no")
	w, h := float64(s.LabelDimensions.Width), float64(s.LabelDimensions.Height)
	text := geo.NewBox(label.FromString(*s.LabelPosition).GetPointOnBox(s.Box, label.PADDING, w, h), w, h)
	if text.Overlaps(*guard.Box) {
		t.Fatal("guard obscures activation caption")
	}
	count := 0
	for _, e := range g.Edges {
		if e.Dst == guard {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d branch dividers, want exactly one", count)
	}
	finiteBounds(t, g)
}

func TestNestedActivationCaptionsReserveOppositeSides(t *testing.T) {
	g := compile(t, `layout.numbered: true
client; api; db
api.work: Loading account
api.work.io: Reading storage
client -> api.work.io: Begin
api.work.io -> db: Query the account
db -> api.work.io: Last known profile
api.work.io -> client: Done`)
	outer := checkActivationCaption(t, g, "api.work", label.OutsideLeftMiddle)
	inner := checkActivationCaption(t, g, "api.work.io", label.OutsideRightMiddle)
	if outer.Overlaps(*inner) {
		t.Fatal("nested activation captions overlap")
	}
}

func TestActivationCaptionClearsWideNestedBar(t *testing.T) {
	const start = "App; Shop\nShop.cart: Checkout"
	const calls = `
Shop.cart.tax: Calculate sales tax {label.near: top-left}
App -> Shop.cart: Pay
App -> Shop.cart.tax: Estimate
Shop.cart.tax -> App: $6.80
Shop.cart -> App: Total`
	g := compile(t, start+calls)
	caption := checkActivationCaption(t, g, "Shop.cart", label.OutsideRightBottom)
	if caption.Overlaps(*obj(t, g, "Shop.cart.tax").Box) {
		t.Fatal("nested bar covers the parent caption")
	}
	checkActivationCaption(t, g, "Shop.cart.tax", label.InsideTopLeft)
	pinned := compile(t, start+" {label.near: outside-right-center}"+calls)
	pinnedBox := checkActivationCaption(t, pinned, "Shop.cart", label.OutsideRightMiddle)
	if pinnedBox.Overlaps(*obj(t, pinned, "Shop.cart.tax").Box) {
		t.Fatal("nested bar covers the pinned caption")
	}
	// Only the pinned midpoint needs extra space. Automatic placement
	// should keep the same rows as an unlabeled parent.
	original := messages(compile(t, "App; Shop"+calls))
	for i, e := range messages(g) {
		if e.Route[0].Y != original[i].Route[0].Y {
			t.Fatalf("clearing the parent caption moved %q", e.Label.Value)
		}
	}
}

func TestActivationCaptionWhenNestedBarOccupiesBothEnds(t *testing.T) {
	g := compile(t, `App; Shop
Shop.cart: Checkout
Shop.cart.tax: Calculate sales tax {label.near: top-left}
App -> Shop.cart.tax: Estimate
Shop.cart.tax -> App: $6.80
App -> Shop: Confirm`)
	caption := checkActivationCaption(t, g, "Shop.cart", label.OutsideRightBottom)
	tax := obj(t, g, "Shop.cart.tax")
	if caption.TopLeft.Y < tax.TopLeft.Y+tax.Height+label.PADDING {
		t.Fatal("caption does not clear the nested bar")
	}
}

func TestDeepActivationCaptionClearsMessageLegs(t *testing.T) {
	g := compile(t, `client; api; db
api.work: Loading account
api.work.io: Reading storage
api.work.io.inner: Fetching from disk
db -> api.work.io.inner: Begin
api.work.io.inner -> db: Query the account
db -> api.work.io.inner: Last known profile
api.work.io.inner -> client: Done`)
	checkCaptionClearance(t, g, "api.work", "api.work.io", "api.work.io.inner")
}

func TestSingleMessageNestedActivationCaption(t *testing.T) {
	g := compile(t, `api.work: Updating status
api.work.io: Fetching data
client -> api.work.io: Retrieve package information
api.work -> client: Ready`)
	checkCaptionClearance(t, g, "api.work", "api.work.io")
}

func TestStaggeredActivationCaptionsShareClearance(t *testing.T) {
	g := compile(t, `a; b; c; d
b.work: Updating status
c.work: Fetching data
c.work -> d: Retrieve package information
a -> b.work: Retrieve package information
a -> d: Retrieve package information
a -> d: Retrieve package information
b.work -> c.work: Retrieve package information
a -> b.work: Retrieve package information`)
	checkCaptionClearance(t, g, "b.work", "c.work")
}

func checkCaptionClearance(t *testing.T, g *d2graph.Graph, ids ...string) {
	t.Helper()
	var captions []*geo.Box
	for _, id := range ids {
		pos := label.FromString(*obj(t, g, id).LabelPosition)
		box := checkActivationCaption(t, g, id, pos)
		for _, other := range captions {
			if box.Overlaps(*other) {
				t.Fatalf("%s covers another activation caption", id)
			}
		}
		for _, e := range messages(g) {
			// The return leg of a self-call is the last of its three.
			for i := 1; i < len(e.Route); i += 2 {
				a, b := e.Route[i-1], e.Route[i]
				wire := geo.NewBox(geo.NewPoint(min(a.X, b.X), a.Y-1), math.Abs(a.X-b.X), 2)
				if box.Overlaps(*wire) {
					t.Fatalf("%s crosses message %q", id, e.Label.Value)
				}
			}
		}
		captions = append(captions, box)
	}
}

func TestActivationCaptionClearsRepeatedHeadersAndEvents(t *testing.T) {
	for name, event := range map[string]string{
		"checkpoint": "here: {shape: sequence-diagram-checkpoint}",
		"repeat":     "api.here: {shape: actor}",
		"event":      "api.here: Pause {shape: rectangle}",
	} {
		t.Run(name, func(t *testing.T) {
			const begin = "client -> api.job: Request\napi.job: Validate"
			end := "\n" + event + "\napi.job -> client: Done {style.stroke-dash: 3}"
			g := compile(t, begin+end)
			caption := checkActivationCaption(t, g, "api.job", label.OutsideRightTop)
			if caption.Overlaps(*obj(t, g, "api.here").Box) {
				t.Fatal("timeline item covers activation caption")
			}
			pinned := compile(t, begin+" {label.near: outside-right-center}"+end)
			labelBox := checkActivationCaption(t, pinned, "api.job", label.OutsideRightMiddle)
			if labelBox.Overlaps(*obj(t, pinned, "api.here").Box) {
				t.Fatal("timeline item covers pinned activation caption")
			}
			baseline := compile(t, begin+" {label.near: outside-right-top}"+end)
			if g.Root.Height != baseline.Root.Height || len(g.Objects) != len(pinned.Objects) {
				t.Fatal("switching ends should not add space or duplicate headers")
			}
		})
	}
}

func TestActivationCaptionsClearSiblingBars(t *testing.T) {
	for _, extra := range []string{"", "api.queue: Queue\nweb -> api.queue: Write\n"} {
		g := compile(t, "web; api; mobile\napi.read: Read\napi.save: Save\nweb -> api.read: Read profile\nmobile -> api.save: Change avatar\n"+
			extra+"api.read -> web: Profile\napi.save -> mobile: Saved")
		names := []string{"api.read", "api.save"}
		if extra != "" {
			names = append(names, "api.queue")
		}
		checkCaptionClearance(t, g, names...)
		edges := messages(g)
		if height := edges[len(edges)-1].Route[0].Y - edges[0].Route[0].Y; height > float64(len(edges))*55 {
			t.Fatalf("caption clearance reserved the full activation height: %g", height)
		}
		for _, name := range names {
			span := obj(t, g, name)
			caption := checkActivationCaption(t, g, name, label.FromString(*span.LabelPosition))
			for _, other := range names {
				if caption.Overlaps(*obj(t, g, other).Box) {
					t.Errorf("%s caption overlaps %s", name, other)
				}
			}
		}
	}
}

func TestActivationWithOnlyOneNestedEvent(t *testing.T) {
	for _, event := range []string{"Received {shape: diamond}", "{shape: actor}"} {
		g := compile(t, "Checkout.work: Verify order\nCheckout.work.ready: "+event+"\nCheckout -> Bank: Authorize")
		caption := checkActivationCaption(t, g, "Checkout.work", label.OutsideRightBottom)
		if caption.Overlaps(*obj(t, g, "Checkout.work.ready").Box) {
			t.Fatalf("caption covers its only child %s", event)
		}
	}
}

func TestSingleRowActivationClearsSimultaneousFlight(t *testing.T) {
	g := compile(t, `layout.numbered: false
Client; API; Worker
API.read -> Client: Found {vertical-gap: 0}
API -> Worker: Refresh {height: 64}
API.read: Authorize payment`)
	es := messages(g)
	if es[0].Route[0].Y != es[1].Route[0].Y || es[1].Route[1].Y-es[1].Route[0].Y != 64 {
		t.Fatal("moved the shared dispatch or the delivery")
	}
	checkActivationCaption(t, g, "API.read", label.OutsideRightMiddle)
}

func TestShortGapsKeepVisibleCaptions(t *testing.T) {
	for name, code := range map[string]string{
		"retry": `Client; API; Store
Store -- Client: Timed out {vertical-gap: 24}
Client -> Store: Try again {vertical-gap: 24}
Store -> API: Next`,
		"send beside loop": `Client; API; Store
Store -- Client: Waiting for reply {vertical-gap: 0}
Store -> Store.work: Check {vertical-gap: 0}
Client.work -> Store: Confirm`,
		"second item on shared row": `B -> E: Hello {vertical-gap: 24}
E.y -- B.job: Notify {vertical-gap: 24}
C -- C.x: Changed {vertical-gap: 0}
B <-> B.y: A`,
		"two waits": `Shop -- Bank: Pending {vertical-gap: 24}
Bank -- Shop: Still waiting\nfor approval`,
	} {
		t.Run(name, func(t *testing.T) {
			g := compile(t, code)
			finiteBounds(t, g)
			var captions []*geo.Box
			var prev *d2graph.Edge
			for _, e := range messages(g) {
				if prev != nil {
					gap := 24.
					if prev.VerticalGap.Value == "0" {
						gap = 0
					}
					if got := e.Route[0].Y - prev.Route[len(prev.Route)-1].Y; got != gap {
						t.Errorf("%s: gap %g, want %g", e.Label.Value, got, gap)
					}
				}
				prev = e
				c := d2exporter.ToConnection(e, nil)
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
				box := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, b := range captions {
					if box.Overlaps(*b) {
						t.Errorf("%s covers an earlier label", e.Label.Value)
					}
				}
				captions = append(captions, box)
			}
		})
	}
}

func TestTightCheckpointAfterWait(t *testing.T) {
	g := compile(t, `Client; API; Worker
Client -- Worker: Waiting for a response {vertical-gap: 24}
step: {shape: sequence-diagram-checkpoint}`)
	e := messages(g)[0]
	c := d2exporter.ToConnection(e, nil)
	p := c.GetLabelTopLeft()
	header := obj(t, g, "API.step")
	if header.Center().Y-e.Route[0].Y != 24 || p.Y+float64(c.LabelHeight) >= header.TopLeft.Y {
		t.Fatal("wait caption must clear the repeated header at its requested time")
	}
	finiteBounds(t, g)
}

func TestImmediateReplyOverForwardedRequest(t *testing.T) {
	g := compile(t, `Client -> Relay -> API.work: Request {height: 14; vertical-gap: 0}
API.work -> Client: Reply {height: 14; label.near: outside-top-center}`)
	es := messages(g)
	reply := d2exporter.ToConnection(es[2], nil)
	top := reply.GetLabelTopLeft().Y
	for i, e := range es[:2] {
		c := d2exporter.ToConnection(e, nil)
		if c.GetLabelTopLeft().Y+float64(c.LabelHeight) >= top {
			t.Fatal("reply covers a leg of the request")
		}
		if e.Route[1].Y-e.Route[0].Y != 14 || e.Route[1].Y != es[i+1].Route[0].Y {
			t.Fatal("forwarding must preserve delivery and dispatch times")
		}
	}
	finiteBounds(t, g)
}

func TestMovedWaitClearsMirror(t *testing.T) {
	g := compile(t, `layout.mirrored: true
A; B; C; D; E
D.y -> C: A {vertical-gap: 24}
A.job -- E: line 1\nline 2`)
	c := d2exporter.ToConnection(messages(g)[1], nil)
	if c.GetLabelTopLeft().Y+float64(c.LabelHeight) >= obj(t, g, "C.mirror").TopLeft.Y {
		t.Fatal("the footer must include the actual position of a displaced wait")
	}
	finiteBounds(t, g)
}
