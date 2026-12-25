package color

import (
	"strings"
	"testing"

	"golang.org/x/image/colornames"
)

func TestName2RGB(t *testing.T) {
	want := map[string]RGB{
		"rebeccapurple": {Red: 102, Green: 51, Blue: 153}, // newer than the SVG 1.1 names
		"currentcolor":  {},
		"transparent":   {},
	}
	for name, c := range colornames.Map {
		want[name] = RGB{Red: c.R, Green: c.G, Blue: c.B}
	}
	if len(NamedColors) != len(want) {
		t.Errorf("%d named colors, want %d", len(NamedColors), len(want))
	}
	for _, name := range NamedColors {
		rgb, ok := want[name]
		if got := Name2RGB(name); !ok || got != rgb {
			t.Errorf("Name2RGB(%q) = %v, want %v", name, got, rgb)
		}
		if got := Name2RGB(strings.ToUpper(name)); got != rgb {
			t.Errorf("Name2RGB(%q) = %v, want %v", strings.ToUpper(name), got, rgb)
		}
	}
	for _, name := range []string{"", "nocolor", "#ffffff"} {
		if got := Name2RGB(name); got != (RGB{}) {
			t.Errorf("Name2RGB(%q) = %v, want none", name, got)
		}
	}
}
