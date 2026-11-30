package svgtheme

import (
	"testing"

	"github.com/d2lang/d2/d2themes"

	"github.com/d2lang/d2/d2target"
)

func TestBorderCoversDivider(t *testing.T) {
	s := *d2target.BaseShape()
	s.Type, s.Width, s.Height, s.StrokeWidth, s.Fill = d2target.ShapeSQLTable, 200, 80, 2, "B1"
	var light, dark d2themes.Theme
	light.Colors.B1, dark.Colors.B1 = "black", "transparent"
	if !BorderCoversDivider(&s, 80, 2, light) {
		t.Fatal("expected a single opaque bottom border")
	}
	if BorderCoversDivider(&s, 80, 2, light, dark) || BorderCoversDivider(&s, 79.9999, 2, light) || BorderCoversDivider(&s, 80, 1, light) {
		t.Fatal("a different divider needs independent paint")
	}
	s.BorderRadius = 90
	if BorderCoversDivider(&s, 80, 2, light) {
		t.Fatal("an inset divider that can extend past the bottom edge needs its own stroke")
	}
	s.BorderRadius = 0
	s.RowReveal = &d2target.SQLRowReveal{FullHeight: 100}
	if BorderCoversDivider(&s, 80, 2, light) {
		t.Fatal("a revealing row needs its divider")
	}
}
