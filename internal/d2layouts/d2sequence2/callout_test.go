package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestPositionedTooltipsReserveSequenceSpace(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	const text = "Checkout service"
	w, h, err := textmeasure.MeasureMarkdown(text, ruler, nil, nil, d2fonts.FONT_SIZE_M)
	if err != nil {
		t.Fatal(err)
	}
	// The callout is offset by 10 and has 10 pixels of padding on each side.
	width, height := float64(w+30), float64(h+30)
	t.Run("beside header", func(t *testing.T) {
		g := compile(t, "Shop: {tooltip: "+text+"; tooltip.near: center-right}\nShop -> Bank: Pay")
		shop, bank := obj(t, g, "Shop"), obj(t, g, "Bank")
		if shop.Center().Y != bank.Center().Y || bank.TopLeft.X < shop.TopLeft.X+shop.Width+width {
			t.Fatal("the callout must clear Bank and keep the headers aligned")
		}
	})
	t.Run("below header", func(t *testing.T) {
		g := compile(t, "Shop: {tooltip: "+text+"; tooltip.near: bottom-center}\nShop -> Bank: Pay")
		shop := obj(t, g, "Shop")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		if c.GetLabelTopLeft().Y < shop.TopLeft.Y+shop.Height+height {
			t.Fatal("the first message must clear the callout")
		}
	})
	t.Run("repeated header", func(t *testing.T) {
		g := compile(t, "Shop: {tooltip: "+text+"; tooltip.near: bottom-center}\nShop -> Bank: Pay\nShop.again: {shape: actor}\nShop -> Bank: Retry")
		repeat := obj(t, g, "Shop.again")
		c := d2exporter.ToConnection(messages(g)[1], nil)
		if c.GetLabelTopLeft().Y < repeat.TopLeft.Y+repeat.Height+height {
			t.Fatal("the retry must clear the repeated tooltip")
		}
	})
	t.Run("creation", func(t *testing.T) {
		for _, side := range []string{"left", "right"} {
			order := "Queue; Worker"
			if side == "right" {
				order = "Worker; Queue"
			}
			g := compile(t, order+"\nWorker: {tooltip: "+text+"; tooltip.near: center-"+side+"}\nQueue -> Worker.create: Start")
			worker := obj(t, g, "Worker")
			tip := messages(g)[0].Route[1]
			if side == "left" && tip.X > worker.TopLeft.X-width || side == "right" && tip.X < worker.TopLeft.X+worker.Width+width {
				t.Fatalf("creation arrow enters the tooltip on the %s", side)
			}
		}
	})
	t.Run("slanted creation", func(t *testing.T) {
		const name = "Payment reconciliation worker"
		w, _, err := textmeasure.MeasureMarkdown(name, ruler, nil, nil, d2fonts.FONT_SIZE_M)
		if err != nil {
			t.Fatal(err)
		}
		g := compile(t, "Queue; Worker\nWorker: {tooltip: "+name+"; tooltip.near: top-center}\nQueue -> Worker.create: Start {height: 60}")
		worker := obj(t, g, "Worker")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		left := worker.Center().X - float64(w+20)/2
		if c.GetLabelTopLeft().X+float64(c.LabelWidth) > left || c.Route[1].Y-c.Route[0].Y != 60 {
			t.Fatal("the creation caption must clear the tooltip without changing the arrival time")
		}
	})
	t.Run("under event", func(t *testing.T) {
		g := compile(t, "Shop -> Bank: Pay\nBank.limit: Timeout {shape: diamond; tooltip: "+text+"; tooltip.near: bottom-center}\nShop -> Bank: Retry")
		event := obj(t, g, "Bank.limit")
		c := d2exporter.ToConnection(messages(g)[1], nil)
		if c.GetLabelTopLeft().Y < event.TopLeft.Y+event.Height+height {
			t.Fatal("the retry arrow and caption must clear the callout")
		}
	})
}
