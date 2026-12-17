package d2lib

import "testing"

func TestGridSpanningOvalKeepsMarkers(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"neighbors", `layout: grid {
  gap: 1
  widths: 4 4 4 1
  map: |
    EU  EU  Login  Cache
    US  US  Login  Cache
  |
}
EU.shape: hexagon
Login.shape: oval
Cache.shape: diamond
EU <- US: cache miss
Login <-> Cache`},
		{"narrow hole", `layout: grid {
  gap: 1
  widths: 80 80 80 1 20
  map: |
    EU  EU  Login  _  Cache
    US  US  Login  _  Cache
  |
}
EU.shape: hexagon
Login.shape: oval
Cache.shape: diamond
EU <- US: cache miss
Login <-> Cache`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			// "cache miss" makes Login taller and therefore wider.
			a, b := g.Root.Children["login"], g.Root.Children["cache"]
			if gap := b.TopLeft.X - a.TopLeft.X - a.Width; gap < 26 {
				t.Errorf("Login to Cache has %g pixels for both markers, want at least 26", gap)
			}
			checkGridCaptionWires(t, d)
		})
	}
}

func TestGridInterlockingSpansKeepMarkers(t *testing.T) {
	// The request opens a column gap inside API. The taller API needs
	// room below it, which makes Node wider. Making room beside Node
	// in turn makes East taller.
	d, g := compileSizedGrid(t, `layout: grid {
  gap: 1
  map: |
    Header  Header  Login  _
    Node    API     API    Price
    Node    DB      DB     Cache
    East    East    Z      Zone
    West    West    _      _
    Spare   Mid     More   _
  |
}
Node.shape: square
API.shape: square
East.shape: square
Zone.height: 558
Price.height: 212
Cache.height: 212
Spare.width: 450
Mid.width: 100
More.width: 100
Header -> Login: request
API <-> DB
Node <-> DB
East <-> West`)
	c := g.Root.Children
	for name, gap := range map[string]float64{
		"API to DB":    c["db"].TopLeft.Y - c["api"].TopLeft.Y - c["api"].Height,
		"Node to DB":   c["db"].TopLeft.X - c["node"].TopLeft.X - c["node"].Width,
		"East to West": c["west"].TopLeft.Y - c["east"].TopLeft.Y - c["east"].Height,
	} {
		if gap < 26 {
			t.Errorf("%s has %g pixels for both markers, want at least 26", name, gap)
		}
	}
	checkGridArrowSpacing(t, d, "DB", 2)
	checkGridCaptionWires(t, d)
}
