package d2talalayout_test

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestStraightHierarchyRetainsMeasuredText(t *testing.T) {
	const nodes = "open: Open\nreview: Review\ncheck: Check\nship: Ship\nreview.style.font-size: 19\n"
	plain := compileRoutingDiagram(t, t.Context(), nodes, 1, nil)
	d := compileRoutingDiagram(t, t.Context(), "layout: hierarchical\n"+nodes+"open -> review -> check -> ship\ncheck -> review: retry\n", 1, nil)
	for _, n := range d.Shapes {
		for _, m := range plain.Shapes {
			if m.ID == n.ID && (n.Width != m.Width || n.Height != m.Height || n.FontSize != m.FontSize || n.LabelWidth != m.LabelWidth || n.LabelHeight != m.LabelHeight) {
				t.Errorf("%s has size %dx%d at %dpt, measured %dx%d at %dpt", n.ID, n.Width, n.Height, n.FontSize, m.Width, m.Height, m.FontSize)
			}
		}
	}
	for _, e := range d.Connections {
		if len(e.Route) != 2 {
			t.Errorf("%s to %s needs %d route points, want a straight connection", e.Src, e.Dst, len(e.Route))
		}
	}
}

func TestHierarchyUsesAvailableFaceIntervals(t *testing.T) {
	for _, direction := range []string{"up", "down", "left", "right"} {
		t.Run(direction, func(t *testing.T) {
			horizontal := direction == "left" || direction == "right"
			breadth := "width"
			if horizontal {
				breadth = "height"
			}
			for _, count := range []int{2, 3, 5} {
				source := fmt.Sprintf("layout: hierarchical\ndirection: %s\nsource: {%s: %d}\nsink: {%s: %d}\n", direction, breadth, count*140, breadth, count*140)
				for i := range count {
					source += fmt.Sprintf("source -> worker%d -> sink\n", i)
				}
				diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
				ports := make(map[float64]bool)
				for _, edge := range diagram.Connections {
					r := edge.Route
					start, end := r[0], r[len(r)-1]
					cross, other := start.X, end.X
					if horizontal {
						cross, other = start.Y, end.Y
					}
					if len(r) != 2 || cross != other {
						t.Fatalf("%d workers: %s → %s uses %v", count, edge.Src, edge.Dst, r)
					}
					if edge.Src == "source" {
						if ports[cross] {
							t.Fatalf("two workers use source port %v", cross)
						}
						ports[cross] = true
					}
				}
			}
		})
	}
}

func TestHierarchyThroughLaneSizesFacesForCaptions(t *testing.T) {
	for _, dir := range []string{"down", "up", "left", "right"} {
		t.Run(dir, func(t *testing.T) {
			const edges = `Request -> Check: plain
Request -> Check: signed
Check -> Store: accepted
Check -> Store: skipped
Request -> Store: cached`
			d := compileRoutingDiagram(t, t.Context(), "layout: hierarchical\ndirection: "+dir+"\n"+edges, 1, nil)
			for _, n := range d.Shapes {
				if n.FontSize != 16 || n.Height > 75 || n.Width > 110 {
					t.Errorf("%s inflated to %d×%d at %d px despite available port lanes", n.ID, n.Width, n.Height, n.FontSize)
				}
			}
			var captions []geo.Box
			for _, e := range d.Connections {
				if len(e.Route) != 2 {
					t.Fatalf("%s: want an unobstructed straight lane, got %v", e.ID, e.Route)
				}
				box := geo.Box{TopLeft: e.GetLabelTopLeft(), Width: float64(e.LabelWidth), Height: float64(e.LabelHeight)}
				for _, prev := range captions {
					if box.Overlaps(prev) {
						t.Errorf("%s has an overlapping caption", e.ID)
					}
				}
				for _, other := range d.Connections {
					if other.ID != e.ID && box.Intersects(*geo.NewSegment(other.Route[0], other.Route[len(other.Route)-1]), 1) {
						t.Errorf("%s caption obscures %s", e.ID, other.ID)
					}
				}
				captions = append(captions, box)
			}
		})
	}
}

func TestHierarchyThroughLaneHonorsAuthoredSizes(t *testing.T) {
	const source = `layout: hierarchical
Gateway: {width: 148; height: 72}
Middle.style.font-size: 19
Release.width: 165
Gateway -> Middle: one
Gateway -> Middle: two
Middle -> Task
Task -> Release: yes
Task -> Release: no
Gateway -> Release: cached`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	for _, n := range d.Shapes {
		if n.ID == "Gateway" && (n.Width != 148 || n.Height != 72) || n.ID == "Release" && n.Width != 165 || n.ID == "Middle" && n.FontSize != 19 {
			t.Errorf("%s has size %d×%d at %d px", n.ID, n.Width, n.Height, n.FontSize)
		}
	}
	for _, e := range d.Connections {
		if len(e.Route) != 2 {
			t.Errorf("%s has %d route points", e.ID, len(e.Route))
		}
	}
}
