package sequencediagram_test

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
	"github.com/d2lang/d2/lib/label"
)

func exportedPages(t *testing.T, g *d2graph.Graph) []d2target.Shape {
	t.Helper()
	finiteBounds(t, g)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pages []d2target.Shape
	for _, s := range d.Shapes {
		if s.Type == d2target.ShapePage {
			pages = append(pages, s)
		}
	}
	return pages
}

func TestSharedNote(t *testing.T) {
	const label = "Hold H7 expires at noon"
	for _, tc := range []struct {
		name   string
		actors []string
	}{
		{"adjacent", []string{"shop", "bank"}},
		{"reverse", []string{"bank", "shop"}},
		{"three", []string{"shop", "bank", "ledger"}},
		{"extend both ends", []string{"bank", "ledger", "shop"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.actors[0] + ".expiry"
			source := "app: App; shop; bank; ledger\nshop -> bank: Reserve\n" + id + ": " + label + " {shape: page}\n"
			for _, actor := range tc.actors[1:] {
				source += actor + ".expiry: {shape: page}\n"
			}
			g := compile(t, source+"bank -> shop: Confirm")
			pages := exportedPages(t, g)
			if len(pages) != 1 {
				t.Fatalf("got %d pages, want one shared page", len(pages))
			}
			if p := pages[0]; p.ID != id || p.Label != label || p.SequenceRole != "note" {
				t.Fatalf("got %s %q (%s), want note %s %q", p.ID, p.Label, p.SequenceRole, id, label)
			}
			n := obj(t, g, id)
			if n.Width < float64(n.LabelDimensions.Width) {
				t.Fatalf("page width %.1f smaller than text width %d", n.Width, n.LabelDimensions.Width)
			}
			es := messages(g)
			if len(es) != 2 || es[0].SequenceNumber != 1 || es[1].SequenceNumber != 2 ||
				es[0].Route[0].Y >= n.TopLeft.Y || es[1].Route[0].Y <= n.TopLeft.Y+n.Height {
				t.Fatal("shared note must lie between messages 1 and 2")
			}
			segments := map[string]int{}
			for _, e := range g.Edges {
				if !d2sequence.IsLifelineEnd(e.Dst) {
					continue
				}
				actor := e.Src.ID
				segments[actor]++
				if slices.Contains(tc.actors, actor) && e.Route[0].Y < n.TopLeft.Y+n.Height && e.Route[1].Y > n.TopLeft.Y {
					t.Errorf("%s lifeline crosses shared note", actor)
				}
			}
			for _, actor := range []string{"app", "shop", "bank", "ledger"} {
				x := obj(t, g, actor).Center().X
				covered := n.TopLeft.X < x && x < n.TopLeft.X+n.Width
				if covered != slices.Contains(tc.actors, actor) {
					t.Errorf("note %v covers %s at %.1f = %t, expected actors %v", n.Box, actor, x, covered, tc.actors)
				}
				want := 1
				if covered {
					want = 2
				}
				if segments[actor] != want {
					t.Errorf("%s has %d lifeline segments, want %d", actor, segments[actor], want)
				}
			}
		})
	}
}

func TestSharedNoteBoundaries(t *testing.T) {
	const first = "shop.expiry: Hold {shape: page}"
	const next = "bank.expiry: {shape: page}"
	for _, tc := range []struct{ name, script string }{
		{"different ID", first + "; bank.other: {shape: page}"},
		{"second label", first + "; bank.expiry: Released {shape: page}"},
		{"explicit empty", first + `; bank.expiry: "" {shape: page}`},
		{"explicit ID", first + "; bank.expiry: expiry {shape: page}"},
		{"label property", first + "; bank.expiry: {shape: page; label: expiry}"},
		{"annotation", first + "; bank.expiry: {shape: page; annotation: Second note}"},
		{"tooltip", first + "; bank.expiry: {shape: page; tooltip: Second note}"},
		{"link", first + "; bank.expiry: {shape: page; link: https://example.com}"},
		{"unlabeled first", "shop.expiry: {shape: page}; " + next},
		{"empty first", `shop.expiry: "" {shape: page}; ` + next},
		{"span child", "shop.work.expiry: Hold {shape: page}; " + next},
		{"different shape", first + "; bank.expiry: {shape: diamond}; ledger.expiry: {shape: page}"},
		{"nonadjacent", first + "; ledger.expiry: {shape: page}"},
		{"message between", first + "; shop -> bank: Renew; " + next},
		{"frame", first + "; f: {shape: edge-group; " + next + "}"},
		{"branches", "f: {shape: edge-group {branched: true}; yes: {" + first + "}; no: {" + next + "}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, "shop; bank; ledger\n"+tc.script)
			if pages := exportedPages(t, g); len(pages) != 2 {
				t.Fatalf("got %d pages, want two separate notes", len(pages))
			}
		})
	}
}

func TestSharedNoteInFrame(t *testing.T) {
	g := compile(t, `team: {shape: actor-group; shop; bank}
ledger
client
hold: {
  shape: edge-group
  team.bank.expiry: Payment authorization expires at noon {shape: page; vertical-gap: 0}
  ledger.expiry: {shape: page}
  client.wait: Waiting {shape: page}
}`)
	if pages := exportedPages(t, g); len(pages) != 2 {
		t.Fatalf("got %d pages, want shared and standalone notes", len(pages))
	}
	note, wait := obj(t, g, "team.bank.expiry"), obj(t, g, "client.wait")
	if note.Center().Y != wait.Center().Y || note.TopLeft.X+note.Width >= wait.TopLeft.X {
		t.Fatal("the neighboring page must share the row without overlapping")
	}
	team, bank, ledger := obj(t, g, "team"), obj(t, g, "team.bank"), obj(t, g, "ledger")
	if note.TopLeft.X != bank.TopLeft.X || note.TopLeft.X+note.Width != ledger.TopLeft.X+ledger.Width ||
		note.Width < float64(note.LabelDimensions.Width) {
		t.Fatal("page must fit its text and line up with the two outer header edges")
	}
	if team.TopLeft.X+team.Width >= ledger.TopLeft.X {
		t.Fatal("shared note pulled ledger into the actor group")
	}
	frame := obj(t, g, "hold")
	if note.TopLeft.X <= frame.TopLeft.X || note.TopLeft.Y <= frame.TopLeft.Y ||
		note.TopLeft.Y+note.Height >= frame.TopLeft.Y+frame.Height {
		t.Fatal("the shared page must fit inside its message frame")
	}
}

func TestSharedNoteAcrossActivations(t *testing.T) {
	g := compile(t, `a.work -> b.work: Begin
a.n: "Hold H7 expires\nat noon" {shape: page}
b.n: {shape: page}
b.work -> a.work: Done`)
	n := obj(t, g, "a.n")
	for _, id := range []string{"a.work", "b.work"} {
		bar := obj(t, g, id)
		if !n.Box.Contains(bar.Center()) || bar.TopLeft.Y >= n.TopLeft.Y || bar.TopLeft.Y+bar.Height <= n.TopLeft.Y+n.Height {
			t.Fatalf("expected the shared note to cover the middle of %s", id)
		}
	}
}

func TestSharedNoteClearsCaptions(t *testing.T) {
	for _, tc := range []struct {
		name, hint string
		position   label.Position
	}{
		{"automatic", "", label.OutsideRightMiddle},
		{"pinned", "{label.near: center-center}", label.InsideMiddleCenter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, "layout.numbered: false; a; b; a.work: Processing "+tc.hint+`
b -> a.work
a.n: Hold {shape: page}
b.n: {shape: page}
a.work -> b`)
			caption := checkActivationCaption(t, g, "a.work", tc.position)
			if caption.Overlaps(*obj(t, g, "a.n").Box) {
				t.Fatal("shared page obscures the activation caption")
			}
		})
	}
}
