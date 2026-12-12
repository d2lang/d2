package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// A shared face is too narrow to fan these four splines through the same
// gap. The return wire has to stay clear of all three outgoing captions.
func TestNonOrthogonalParallelLabelLanes(t *testing.T) {
	for _, dir := range []string{"down", "right"} {
		t.Run(dir, func(t *testing.T) {
			_, edges := scopeDrawing(t, "shape: hierarchy {orthogonal: false}\ndirection: "+dir+`
Client -> Server: sessions issued
Client -> Server: refresh token
Client -> Server: request
Server -> Client: response
`)
			if len(edges) != 4 {
				t.Fatalf("got %d connections, want four", len(edges))
			}
			requireCurvedIn(t, edges, "")
			if n := crossingsOf(edges); n != 0 {
				t.Fatalf("parallel connections cross %d times", n)
			}
			for i, e := range edges {
				if e.Label == "" || e.GetLabelTopLeft() == nil {
					t.Fatalf("%s lost its caption", e.ID)
				}
				box := geo.NewBox(e.GetLabelTopLeft(), float64(e.LabelWidth), float64(e.LabelHeight))
				for j, other := range edges {
					if j == i {
						continue
					}
					for _, p := range sampleCubics(other.Route, 64) {
						if box.Contains(&p) {
							t.Fatalf("%s passes through %q", other.ID, e.Label)
						}
					}
				}
			}
		})
	}
}

func TestCurvePlacementGuard(t *testing.T) {
	before := curveMeasure{area: 100, wire: 100, crossings: 3, labels: 1}
	clean := curveMeasure{area: 120, wire: 105}
	if !clean.improves(before) {
		t.Fatal("rejected a clear drawing")
	}
	for _, test := range []struct {
		name   string
		change func(*curveMeasure)
	}{
		{"label still cut", func(m *curveMeasure) { m.labels = 1 }},
		{"extra crossings", func(m *curveMeasure) { m.crossings = 4 }},
		{"obstructed route", func(m *curveMeasure) { m.boxes = 1 }},
		{"coincident arrows", func(m *curveMeasure) { m.tips = 1 }},
		{"overlapping text", func(m *curveMeasure) { m.TextOcclusions = 1 }},
		{"extra area", func(m *curveMeasure) { m.area = 200 }},
		{"longer routes", func(m *curveMeasure) { m.wire = 175 }},
	} {
		after := clean
		test.change(&after)
		if after.improves(before) {
			t.Errorf("accepted %s", test.name)
		}
	}
	if clean.improves(clean) {
		t.Fatal("replaced an equally clear drawing")
	}
}
