package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestSequenceActorGroupFooterAfterDeletion(t *testing.T) {
	for _, near := range []string{"bottom-center", "border-bottom-center", "outside-bottom-center"} {
		g := compile(t, `Client; pool: Workers {shape: actor-group; label.near: `+near+`; Job}; Store
Client -> pool.Job.delete: Stop
Client -> Store: Next check
Store -> Client: Final answer`)
		title := outsideText(obj(t, g, "pool"))
		if end := messages(g)[2].Route[0].Y; title.TopLeft.Y <= end {
			t.Errorf("%s: footer starts at %g before final reply at %g", near, title.TopLeft.Y, end)
		}
	}
}

func TestSequenceActorGroupMiddleClearance(t *testing.T) {
	for _, tc := range []struct{ input, obstacle string }{
		{"", "pool.Job"},
		{"Store -> Log: Collect", "pool.Job"},
		{"Client -> pool.Job.run: Start\npool.Job.run -> Client: Complete {height: 110}", "pool.Job.run"},
	} {
		for _, mirror := range []string{"", "layout.mirrored: true\n"} {
			g := compile(t, mirror+"Client; pool: Workers {shape: actor-group; label.near: center-center; Job}; Store; Log\n"+tc.input)
			finiteBounds(t, g)
			title := outsideText(obj(t, g, "pool"))
			if title.Overlaps(*obj(t, g, tc.obstacle).Box) {
				t.Errorf("%s: group title covers %s", tc.input, tc.obstacle)
			}
		}
	}
}

func TestSequenceMiddleTitleAboveBranchDivider(t *testing.T) {
	for _, near := range []string{"center-left", "border-left-center", "center-center", "center-right"} {
		g := compile(t, `Client; Server
result: Decision {
 shape: edge-group {branched: true}
 label.near: `+near+`
 hit: Hit {Server -> Client: Cached}
 miss: Miss {Server -> Client: Fresh}
}`)
		title := outsideText(obj(t, g, "result"))
		for _, branch := range []string{"result.hit", "result.miss"} {
			if title.Overlaps(*obj(t, g, branch).Box) {
				t.Errorf("%s: title covers %s", near, branch)
			}
		}
		y := obj(t, g, "result.miss").TopLeft.Y
		if y >= title.TopLeft.Y && y <= title.TopLeft.Y+title.Height {
			t.Errorf("%s: branch divider crosses title", near)
		}
	}
}

func TestSequenceShapedHeaderClearance(t *testing.T) {
	for _, attrs := range []string{
		"width: 36; height: 22; icon: ./x.svg; icon.near: outside-right-center",
		"shape: person; label.near: top-left",
	} {
		t.Run(attrs, func(t *testing.T) {
			g := compile(t, `layout.mirrored: true
A: Customer support {`+attrs+`}
B: Order fulfillment {`+attrs+`}
A -> B: Order
phase: {shape: sequence-diagram-checkpoint}`)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, s := range d.Shapes {
				if s.ID != "A" && s.ID != "A.phase" && s.ID != "A.mirror" {
					continue
				}
				seen++
				pos := label.FromString(s.LabelPosition)
				text := geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
				if s.Icon != nil && text.Overlaps(*s.IconBounds(s.Geometry())) {
					t.Errorf("%s: label crosses its side icon", s.ID)
				}
				// The default gap is 16 px before integer export.
				if text.TopLeft.X+text.Width > obj(t, g, "B").TopLeft.X-15 {
					t.Errorf("%s: label crosses the adjacent lane", s.ID)
				}
			}
			if seen != 3 {
				t.Fatalf("expected three headers, got %d", seen)
			}
		})
	}
}
