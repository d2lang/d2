package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/label"
)

func TestSequenceGroupTitleIcons(t *testing.T) {
	g := compile(t, `App
shop: Order processing services {shape: actor-group; icon: ./shop.svg; cart}
App -> shop.cart: Add
frame: Outcome {
  shape: edge-group {branched: true}
  icon: ./result.svg
  ok: Stored {shop.cart -> App: Receipt}
  fail: Offline {shop.cart -> App: Retry}
}
tab: Check inventory at all locations before reserving {
  shape: edge-group
  icon: ./query.svg
  App -> shop.cart: Verify
}`)
	finiteBounds(t, g)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]label.Position{
		"shop": label.InsideTopCenter, "frame": label.BorderTopCenter, "tab": label.InsideTopLeft,
	}
	for _, s := range d.Shapes {
		pos, ok := want[s.ID]
		if !ok {
			continue
		}
		delete(want, s.ID)
		if s.LabelPosition != pos.String() || !s.HasSequenceTitleIcon() {
			t.Fatalf("%s title position %s, want icon at %s", s.ID, s.LabelPosition, pos)
		}
		outline := s.Geometry()
		icon := s.IconBounds(outline)
		text := s.LabelTopLeft(pos, s.LabelBox(pos, outline))
		if icon.Width != 20 || icon.Height != 20 || icon.TopLeft.X+26 != text.X || icon.Center().Y != text.Y+float64(s.LabelHeight)/2 {
			t.Errorf("%s: icon %v must align with text at %v", s.ID, icon, text)
		}
		if icon.TopLeft.X < float64(s.Pos.X) || text.X+float64(s.LabelWidth) > float64(s.Pos.X+s.Width) {
			t.Errorf("%s: icon and text escape the frame", s.ID)
		}
		if pos == label.InsideTopLeft {
			tab := s.LabelFillBox(text)
			if tab.TopLeft.X > icon.TopLeft.X || tab.TopLeft.X+tab.Width < text.X+float64(s.LabelWidth) {
				t.Error("title tab should back both the icon and text")
			}
		} else if icon.TopLeft.X+text.X+float64(s.LabelWidth) != float64(2*s.Pos.X+s.Width) {
			t.Errorf("%s: icon and title should be centered together", s.ID)
		}
		if pos == label.BorderTopCenter {
			_, gap := s.SequenceFrameMask(false)
			if gap.Box.TopLeft.X >= icon.TopLeft.X || gap.Box.TopLeft.X+gap.Box.Width <= text.X+float64(s.LabelWidth) {
				t.Error("frame border should leave a gap for both icon and title")
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing groups %v", want)
	}
}

func TestSequenceIconOnlyGroupTitle(t *testing.T) {
	g := compile(t, `store: "" {shape: actor-group; icon: ./store.svg; cart; orders}
pay: "" {shape: edge-group; icon: ./pay.svg; store.cart -> store.orders: Save}`)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, s := range d.Shapes {
		if s.ID != "store" && s.ID != "pay" {
			continue
		}
		found++
		icon := s.IconBounds(s.Geometry())
		next := obj(t, g, "store.cart").TopLeft.Y
		if s.ID == "pay" {
			e := messages(g)[0]
			next = e.Route[0].Y - float64(e.LabelDimensions.Height)
		}
		if icon.Center().X != float64(s.Pos.X)+float64(s.Width)/2 || icon.TopLeft.Y+icon.Height >= next {
			t.Errorf("%s icon %v should be centered above the first row at %g", s.ID, icon, next)
		}
	}
	if found != 2 {
		t.Fatal("missing an untitled group")
	}
}

func TestSequenceGroupIconPositions(t *testing.T) {
	g := compile(t, `horizontal-gap: 8
App
store: Shop {shape: actor-group; icon: ./shop.svg; label.near: outside-left-center; cart}
bank: Bank {shape: actor-group; icon: ./bank.svg; icon.near: outside-right-center; ledger}`)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range d.Shapes {
		switch s.ID {
		case "store":
			app := obj(t, g, "App")
			if icon := s.IconBounds(s.Geometry()); icon.TopLeft.X < app.TopLeft.X+app.Width+8 {
				t.Error("outside title icon collides with previous actor")
			}
		case "bank":
			if s.HasSequenceTitleIcon() || s.IconBounds(s.Geometry()).TopLeft.X < float64(s.Pos.X+s.Width) {
				t.Error("explicit icon.near should keep the icon outside its group")
			}
		}
	}
}
