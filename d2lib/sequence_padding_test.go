package d2lib

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/util-go/go2"
)

func TestStandaloneSequencePadding(t *testing.T) {
	const sequence = "layout: sequence\na -> b: call"
	for _, tc := range []struct {
		name, input string
		override    *int64
		want        int64
	}{
		{"default", sequence, nil, 24},
		{"source", "vars.d2-config.pad: 0\n" + sequence, nil, 0},
		{"explicit", "vars.d2-config.pad: 8\n" + sequence, go2.Pointer(int64(100)), 100},
		{"ordinary", "a -> b", nil, 100},
		{"nested", "s: {" + sequence + "}", nil, 100},
		{"nested unnumbered", "s: {layout: sequence {numbered: false}; a -> b: call}", nil, 100},
		{"multiple boards", sequence + "\nlayers: {map: {a -> b}}", nil, 100},
		{"shared canvas", sequence + "\nsteps: {more: {b -> a: reply}}", nil, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, err := Compile(t.Context(), tc.input, &CompileOptions{LayoutFunc: d2talalayout.DefaultLayout, Pad: tc.override})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == 100 && tc.override == nil && d.Config.Pad != nil {
				t.Fatalf("unexpected padding override %d", *d.Config.Pad)
			}
			got, err := d2svg.Render(d, nil)
			if err != nil {
				t.Fatal(err)
			}
			explicit, err := d2svg.Render(d, &d2svg.RenderOpts{Pad: &tc.want})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(explicit) {
				t.Fatalf("implicit rendering differs from pad=%d", tc.want)
			}
		})
	}
}

func TestSequenceContainerIconClearsTimeline(t *testing.T) {
	for _, attrs := range []string{
		`""`, `Pay`, `Everything that happens between checkout and the courier's first scan`,
		`Pay {label.near: top-left}`, `Pay {icon.near: bottom-right}`, `Pay {icon.near: center-left}`,
		`Everything that happens between checkout and the courier's first scan {shape: rectangle}`,
	} {
		d, _, _ := sequenceAtWidth(t, `pay: `+attrs+`
pay: {
  layout: sequence
  icon: ./card.svg
  shop -> bank: Charge
  bank -> ledger: Record
}`, CompileOptions{})
		pay := &d.Shapes[0]
		icon := pay.IconBounds(pay.Geometry())
		if pay.Label != "" {
			pos := label.FromString(pay.LabelPosition)
			title := geo.NewBox(pay.LabelTopLeft(pos, pay.LabelBox(pos, pay.Geometry())), float64(pay.LabelWidth), float64(pay.LabelHeight))
			if icon.Overlaps(*title) {
				t.Errorf("%s: icon %v covers the title %v", attrs, icon, title)
			}
		}
		for _, s := range d.Shapes[1:] {
			box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
			if icon.Overlaps(*box) {
				t.Errorf("%s: icon %v covers %s at %v", attrs, icon, s.ID, box)
			}
		}
		for _, c := range d.Connections {
			if len(c.Route) == 2 && len(icon.Intersections(*geo.NewSegment(c.Route[0], c.Route[1]))) > 0 {
				t.Errorf("%s: icon %v is crossed by %s", attrs, icon, c.ID)
			}
		}
	}
}

func TestSequenceContainerIconBesideTitle(t *testing.T) {
	for _, tc := range []struct {
		attrs string
		wider bool
	}{
		{"label.near: top-center", true},
		{"label.near: outside-top-center", false},
		{"shape: rectangle; label.near: top-center", true},
		{"shape: rectangle; label.near: outside-top-center", false},
		{"shape: rectangle; label.near: bottom-center", false},
		{"shape: package; label.near: outside-top-center", false},
	} {
		src := "pay: Checkout and delivery {layout: sequence; shop -> bank: Charge; " + tc.attrs
		plain, _, _ := sequenceAtWidth(t, src+"}", CompileOptions{})
		d, _, _ := sequenceAtWidth(t, src+"; icon: ./card.svg}", CompileOptions{})
		pay, shop, bank := d.Shapes[0], d.Shapes[1], d.Shapes[2]
		if wider := pay.Width > plain.Shapes[0].Width; wider != tc.wider {
			t.Errorf("%s: the icon changed the width from %d to %d", tc.attrs, plain.Shapes[0].Width, pay.Width)
		}
		left, right := shop.Pos.X-pay.Pos.X, pay.Pos.X+pay.Width-bank.Pos.X-bank.Width
		if left < right-1 || left > right+1 {
			t.Errorf("%s: margins %d and %d: the timeline is off center", tc.attrs, left, right)
		}
	}
}
