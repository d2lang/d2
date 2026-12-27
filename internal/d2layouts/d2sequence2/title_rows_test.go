package sequencediagram_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestPinnedTitleRows(t *testing.T) {
	for _, align := range []string{"left", "center", "right"} {
		for _, side := range []string{"top", "bottom"} {
			for _, anchor := range []string{"", "outside-", "border-"} {
				near := anchor + side + "-" + align
				t.Run(near, func(t *testing.T) {
					g := compile(t, `Client; API
Client -> API: Start
outer: Stage {
  shape: edge-group
  f: "Submit\norder" {
    shape: edge-group
    icon: ./order.svg
    label.near: `+near+`
    Client -> API: Send
    API -> Client: Accepted {style.stroke-dash: 3; target-arrowhead: 202}
  }
}
API -> Client: Receipt`)
					finiteBounds(t, g)
					f, outer := obj(t, g, "outer.f"), obj(t, g, "outer")
					pos := d2ast.LabelPositionsMapping[near]
					if *f.LabelPosition != pos.String() {
						t.Fatalf("lost %s", near)
					}
					h := float64(f.LabelDimensions.Height)
					y := pos.GetPointOnBox(f.Box, label.PADDING, float64(f.LabelDimensions.Width), h).Y
					if y <= outer.TopLeft.Y || y+h >= outer.TopLeft.Y+outer.Height {
						t.Fatalf("title %v..%v escapes %v", y, y+h, outer.Box)
					}
					edges := messages(g)
					if side == "top" {
						inside := d2exporter.ToConnection(edges[1], nil)
						if y <= edges[0].Route[0].Y || y+h >= inside.GetLabelTopLeft().Y || y <= outer.TopLeft.Y+float64(outer.LabelDimensions.Height)/2 {
							t.Fatalf("title %v..%v collides with opening row", y, y+h)
						}
					} else {
						reply := d2exporter.ToConnection(edges[2], nil)
						start := reply.GetArrowheadLabelPosition(true).Y + float64(reply.DstLabel.LabelHeight)
						next := d2exporter.ToConnection(edges[3], nil)
						if y <= start || y+h >= next.GetLabelTopLeft().Y {
							t.Fatalf("title %v..%v should lie between 202 (%v) and Receipt (%v)", y, y+h, start, next.GetLabelTopLeft().Y)
						}
					}
				})
			}
		}
	}
}

func TestEmptyFrameOutsideTitle(t *testing.T) {
	for _, near := range []string{"outside-top-center", "outside-bottom-center", "border-top-left", "border-bottom-right"} {
		g := compile(t, `a -> b: Before
phase: "Awaiting\napproval" {shape: edge-group; label.near: `+near+`}
b -> a: After`)
		frame := obj(t, g, "phase")
		h := float64(frame.LabelDimensions.Height)
		y := label.FromString(*frame.LabelPosition).GetPointOnBox(frame.Box, label.PADDING, float64(frame.LabelDimensions.Width), h).Y
		first, second := messages(g)[0], messages(g)[1]
		after := d2exporter.ToConnection(second, nil)
		if y <= first.Route[0].Y || y+h >= after.GetLabelTopLeft().Y {
			t.Errorf("%s: empty frame title overlaps a message", near)
		}
	}
}

func TestActorGroupTitleRows(t *testing.T) {
	for _, near := range []string{"", "top-left", "bottom-center", "outside-bottom-center", "outside-top-center", "border-top-center", "border-bottom-center"} {
		t.Run(near, func(t *testing.T) {
			position := ""
			if near != "" {
				position = "; label.near: " + near
			}
			g := compile(t, `layout.mirrored: true
business: Business {shape: actor-group
 store: Shop {shape: actor-group`+position+`; icon: ./shop.svg; Cart; Orders}
 bank: Bank {shape: actor-group`+position+`; API; Ledger: {shape: cylinder}}
}
business.store.Cart -> business.bank.API: Charge
business.bank.API -> business.bank.Ledger: Record
business.bank.API -> business.store.Orders: Paid {style.stroke-dash: 3}`)
			finiteBounds(t, g)
			parent := obj(t, g, "business")
			var row float64
			for i, name := range []string{"business.store", "business.bank"} {
				f := obj(t, g, name)
				pos := label.FromString(*f.LabelPosition)
				if near != "" && pos != d2ast.LabelPositionsMapping[near] {
					t.Fatalf("lost %s", near)
				}
				h := float64(f.LabelDimensions.Height)
				y := pos.GetPointOnBox(f.Box, label.PADDING, float64(f.LabelDimensions.Width), h).Y
				if i > 0 && math.Abs(y-row) > 0.01 {
					t.Fatalf("sibling headings at %v and %v", row, y)
				}
				row = y
				if y <= parent.TopLeft.Y+float64(parent.LabelDimensions.Height)+label.PADDING || y+h >= parent.TopLeft.Y+parent.Height {
					t.Errorf("title %s at %v..%v conflicts with enclosing group %v", name, y, y+h, parent.Box)
				}
				for _, child := range f.ChildrenArray {
					actor := child
					if strings.Contains(near, "bottom") {
						actor = obj(t, g, child.AbsID()+".mirror")
					}
					if y < actor.TopLeft.Y+actor.Height && y+h > actor.TopLeft.Y {
						t.Errorf("title %v..%v crosses %s at %v", y, y+h, actor.AbsID(), actor.Box)
					}
				}
			}
		})
	}
}

func TestWideGuardsAvoidActivations(t *testing.T) {
	for _, src := range []string{
		"App -> API.read: Find",
		"App -> API.read: Find\nAPI.read: Processing {label.near: top-left}",
	} {
		g := compile(t, "App; API; Cache; DB\n"+src+`
lookup: Read profile {
  shape: edge-group {branched: true}
  hit: Profile in cache {Cache -> API.read: Found}
  miss: Cache miss {API.read -> DB: Fetch}
}
API.read -> App: Profile`)
		frame, bar := obj(t, g, "lookup"), obj(t, g, "API.read")
		hit, miss := obj(t, g, "lookup.hit"), obj(t, g, "lookup.miss")
		if hit.TopLeft.X != miss.TopLeft.X {
			t.Errorf("misaligned guard labels %v and %v", hit.Box, miss.Box)
		}
		for _, guard := range []*geo.Box{hit.Box, miss.Box} {
			if guard.Overlaps(*bar.Box) || guard.TopLeft.X < frame.TopLeft.X || guard.TopLeft.X+guard.Width > frame.TopLeft.X+frame.Width {
				t.Fatalf("guard %v crosses bar %v or escapes frame %v", guard, bar.Box, frame.Box)
			}
		}
	}
}

// Move only the automatic member of each pair. Measure the painted icon
// and text independently so a good combined width cannot hide an overlap.
func TestSinglePinnedLabelOrIcon(t *testing.T) {
	for _, tc := range []struct{ name, id, src string }{
		{"actor", "API", "App; API: Verified {%s}; App -> API: Submit; API -> App: Accepted"},
		{"event", "API.ready", "App -> API: Submit; API.ready: Verified {shape: rectangle; %s}; API -> App: Accepted"},
		{"note", "API.ready", "App -> API: Submit; API.ready: Verified {shape: page; %s}; API -> App: Accepted"},
		{"frame", "f", "App -> API: Submit; f: Verified {shape: edge-group; %s; App -> API: Load}; API -> App: Accepted"},
		{"group", "f", "App; f: Verified {shape: actor-group; %s; API}; App -> f.API: Submit; f.API -> App: Accepted"},
	} {
		for near, want := range d2ast.LabelPositionsMapping {
			for _, attr := range []string{"label.near", "icon.near"} {
				t.Run(tc.name+"/"+attr+"/"+near, func(t *testing.T) {
					g := compile(t, fmt.Sprintf(tc.src, "icon: ./logo.svg; "+attr+": "+near))
					d, err := d2exporter.Export(t.Context(), g, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					for _, s := range d.Shapes {
						if s.ID != tc.id {
							continue
						}
						pin := s.LabelPosition
						if attr == "icon.near" {
							pin = s.IconPosition
						}
						if pin != want.String() {
							t.Fatalf("pin moved to %s", pin)
						}
						pos := label.FromString(s.LabelPosition)
						icon := s.IconBounds(s.Geometry())
						text := geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
						if icon.Overlaps(*text) {
							t.Errorf("icon %v covers title %v", icon, text)
						}
						for _, e := range messages(g) {
							c := d2exporter.ToConnection(e, nil)
							box := geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))
							if icon.Overlaps(*box) || text.Overlaps(*box) {
								t.Errorf("icon %v or title %v covers %q at %v", icon, text, e.Label.Value, box)
							}
						}
						return
					}
					t.Fatalf("missing shape %s", tc.id)
				})
			}
		}
	}
}

func TestMiddleTitlePreservesSharedRow(t *testing.T) {
	g := compile(t, `App; API; Cache; DB
f: Sync {
  shape: edge-group
  label.near: center-center
  App -> API: Read {vertical-gap: 0}
  Cache -> DB: Store
}
DB -> App: Ready`)
	edges := messages(g)
	if edges[0].Route[0].Y != edges[1].Route[0].Y {
		t.Error("centered frame title split a simultaneous pair")
	}
	frame := obj(t, g, "f")
	first := d2exporter.ToConnection(edges[0], nil)
	if frame.Center().Y+float64(frame.LabelDimensions.Height)/2 >= first.GetLabelTopLeft().Y {
		t.Error("frame title did not get its own row")
	}
}

func TestFrameSideTitleClearsAdjacentLanes(t *testing.T) {
	for _, side := range []string{"left", "right"} {
		g := compile(t, "App; API; Cache; DB\nf: Authorize funds {shape: edge-group; icon: ./logo.svg; label.near: outside-"+side+"-center; API -> Cache: Load}")
		d, err := d2exporter.Export(t.Context(), g, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range d.Shapes {
			if s.ID != "f" {
				continue
			}
			pos := label.FromString(s.LabelPosition)
			icon := s.IconBounds(s.Geometry())
			text := s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
			if icon.TopLeft.X <= obj(t, g, "App").Center().X || text.X+float64(s.LabelWidth) >= obj(t, g, "DB").Center().X {
				t.Errorf("title crosses a neighboring lifeline: icon %v, text %v", icon, text)
			}
		}
	}
}
