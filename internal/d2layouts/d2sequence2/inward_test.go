package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
)

func TestSelfCallFitsInsideLastLane(t *testing.T) {
	for _, action := range []string{
		"API -> API: Validate", "API <- API: Validate", "API -> API.job: Validate",
		"API -> API: Hash {icon.shape: circle; label.near: outside-bottom-center}",
		"API -> API: Hash {target-arrowhead: code; source-arrowhead: raw}",
		"API <- API: Hash {target-arrowhead: code; source-arrowhead: raw}",
	} {
		t.Run(action, func(t *testing.T) {
			src := "App -> API: Request report\n" + action + "\nAPI -> App: Report ready {style.stroke-dash: 3}"
			for _, width := range []int64{0, 640, 320} {
				g, _ := lostMessageLayout(t, src, width)
				es := messages(g)
				if len(es) != 3 {
					t.Fatalf("layout left %d messages", len(es))
				}
				for _, e := range es {
					if e.WrappedLabel != "" {
						t.Fatalf("unnecessary break at %d: %q", width, e.WrappedLabel)
					}
				}
				c := d2exporter.ToConnection(es[1], g.Theme)
				r := c.Route
				if len(r) != 4 || (r[1].X < r[0].X) != (width == 320) || r[1].X != r[2].X || r[1].X <= obj(t, g, "App").Center().X {
					t.Fatalf("wrong bend at %d: %v", width, r)
				}
				top, bottom := min(r[0].Y, r[3].Y), max(r[0].Y, r[3].Y)
				p := c.GetLabelTopLeft()
				if c.IconShape != "" {
					if p.Y <= bottom || c.GetIconPosition().Y <= bottom {
						t.Fatalf("caption or icon left the pinned lower leg: %v", p)
					}
				} else if p.Y+float64(c.LabelHeight) >= top {
					t.Fatalf("expected caption above the loop: %v", p)
				}
				if c.SrcLabel != nil {
					for _, dst := range []bool{false, true} {
						y := c.GetArrowheadLabelPosition(dst).Y
						if y <= top || y+float64(c.SrcLabel.LabelHeight) >= bottom {
							t.Fatalf("endpoint outside loop at width %d: %v", width, y)
						}
					}
				}
			}
		})
	}
}

func TestSelfCallKeepsClearSide(t *testing.T) {
	for _, src := range []string{
		"API -> API: Validate signature",
		"App; API; DB\nApp -> API: Request report\nAPI -> API: Validate",
		"App -> API: Request report {vertical-gap: 0}\nAPI -> API: Validate\nAPI -> App: Report ready",
		"App -> API: Request report\nAPI -> API: Validate {vertical-gap: 0}\nAPI -> App: Report ready",
		"App -> API.work: Request report\nAPI.work -> API.work.hash: Hash\nAPI.work.hash -> App: Verify\nAPI.work -> App: Report ready",
		"App -> API: Request report\nAPI -> API.delete: Exit",
	} {
		g, _ := lostMessageLayout(t, src, 320)
		loops := 0
		for _, e := range messages(g) {
			if len(e.Route) == 4 {
				loops++
				if e.Route[1].X <= e.Route[0].X {
					t.Errorf("turned into an occupied or unavailable lane: %s", src)
				}
			}
		}
		if loops != 1 {
			t.Fatalf("got %d loops for %s", loops, src)
		}
	}
}
