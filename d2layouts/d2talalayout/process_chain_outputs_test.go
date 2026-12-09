package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// Each stage has its own output. Turning the unpinned chain lets the three
// outputs run to the right while the stages connect vertically.
func TestProcessChainWithDistinctOutputs(t *testing.T) {
	diagram := compileDefaultMode(t, `direction: right
pipeline: Processing { receive -> verify -> archive }
pipeline.receive -> acknowledgments
pipeline.verify -> ledger
pipeline.archive -> store
`)
	sources := map[string]string{
		"pipeline.verify":  "pipeline.receive",
		"pipeline.archive": "pipeline.verify",
		"acknowledgments":  "pipeline.receive",
		"ledger":           "pipeline.verify",
		"store":            "pipeline.archive",
	}
	for _, c := range diagram.Connections {
		if src, ok := sources[c.Dst]; !ok || src != c.Src {
			t.Fatalf("unexpected connection %s -> %s", c.Src, c.Dst)
		}
		delete(sources, c.Dst)
		if c.Opacity == 0 || len(c.Route) < 2 {
			t.Fatalf("%s -> %s has no visible route", c.Src, c.Dst)
		}
		lo, hi := geo.Route(c.Route).GetBoundingBox()
		if lo.Equals(hi) || (lo.X != hi.X && lo.Y != hi.Y) {
			t.Errorf("%s -> %s should run straight, got %s", c.Src, c.Dst, geo.Points(c.Route).ToString())
		}
	}
	if len(sources) != 0 {
		t.Errorf("missing connections to %v", sources)
	}
}
