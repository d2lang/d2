package sequencediagram_test

import "testing"

func TestConcurrentNotesFollowTheirOwnActivation(t *testing.T) {
	for _, actors := range []string{"Web; API; Mobile", "Mobile; API; Web"} {
		g := compile(t, actors+`
Web -> API.name: Change name
Mobile -> API.photo: Upload photo
API.name.check: Valid {shape: page}
API.photo.check: Valid {shape: page}
API.name -> Web: Saved
API.photo -> Mobile: Saved`)
		finiteBounds(t, g)
		for id, peer := range map[string]string{"API.name": "Web", "API.photo": "Mobile"} {
			bar, note := obj(t, g, id), obj(t, g, id+".check")
			if obj(t, g, peer).Center().X < bar.Center().X {
				if note.TopLeft.X+note.Width >= bar.TopLeft.X {
					t.Fatalf("%s must sit left of %s", note.AbsID(), id)
				}
			} else if note.TopLeft.X <= bar.TopLeft.X+bar.Width {
				t.Fatalf("%s must sit right of %s", note.AbsID(), id)
			}
		}
		if obj(t, g, "API.name.check").Center().Y >= obj(t, g, "API.photo.check").Center().Y {
			t.Fatal("placing notes changed source order")
		}
	}
}

func TestNoteUsesSpareLaneSpace(t *testing.T) {
	const call = "Checkout -> Bank.auth: Authorize payment for order 410\n"
	const note = "Bank.hold: Hold expires at noon {shape: page}\n"
	const reply = "Bank.auth -> Checkout: Approved"
	g := compile(t, call+note+reply)
	finiteBounds(t, g)
	page, bar := obj(t, g, "Bank.hold"), obj(t, g, "Bank.auth")
	if page.TopLeft.X+page.Width >= bar.TopLeft.X {
		t.Fatal("expected page in the gap left of the bank activation")
	}
	if without := compile(t, call+reply); g.Root.Width != without.Root.Width {
		t.Errorf("placing an expiry note widened the diagram from %g to %g", without.Root.Width, g.Root.Width)
	}

	// An existing self-call consumes the space before Bank. If there is
	// ample space on both sides, the default right side also wins.
	for _, tail := range []string{
		"Checkout -> Checkout: Check local payment balance\n",
		"Bank.auth -> Ledger: Record payment authorization details\n",
	} {
		g := compile(t, call+tail+note+reply)
		finiteBounds(t, g)
		page, bar := obj(t, g, "Bank.hold"), obj(t, g, "Bank.auth")
		if page.TopLeft.X <= bar.TopLeft.X+bar.Width {
			t.Fatalf("prefer right side with %s", tail)
		}
	}
}

func TestFixedIntervalBetweenPages(t *testing.T) {
	g := compile(t, `Client -> API.work: Hold
API.work.a: Reserved {shape: page; vertical-gap: 18}
API.b: Expires soon {shape: page}
API.work -> Client: Confirm`)
	first, second := obj(t, g, "API.work.a"), obj(t, g, "API.b")
	if first.Box.Overlaps(*second.Box) || second.Center().Y-first.Center().Y != 18 {
		t.Fatal("nearby notes must remain readable without moving their rows")
	}
	finiteBounds(t, g)
}
