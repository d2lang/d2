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
		if edge.Label.Value == "" {
			continue
		}
		c := d2exporter.ToConnection(edge, nil)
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
	g := compile(t, `shape.numbered: true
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
			a, b := e.Route[0], e.Route[1]
			wire := geo.NewBox(geo.NewPoint(min(a.X, b.X), a.Y-1), math.Abs(a.X-b.X), 2)
			if box.Overlaps(*wire) {
				t.Fatalf("%s crosses message %q", id, e.Label.Value)
			}
		}
		captions = append(captions, box)
	}
}
