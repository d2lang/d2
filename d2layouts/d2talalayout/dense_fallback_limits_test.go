package d2talalayout

import (
	"fmt"
	"strings"
	"testing"
)

// fullyConnectedRanks lays ranks of width shapes under head, each shape joined
// to every shape of the next rank.
func fullyConnectedRanks(head string, ranks, width int) string {
	var b strings.Builder
	b.WriteString(head)
	for r := 0; r+1 < ranks; r++ {
		for c := 0; c < width; c++ {
			for k := 0; k < width; k++ {
				fmt.Fprintf(&b, "L%d_%d -> L%d_%d\n", r, c, r+1, k)
			}
		}
	}
	return b.String()
}

// Running out of the router's route-search budget is one of its resource
// limits, as running out of the OVG's is, so Layout falls back on it.
func TestRouteSearchLimitIsAResourceLimit(t *testing.T) {
	skipSlowUnderRace(t, 10)
	g := compileAuditD2Graph(t, fullyConnectedRanks("direction: down\n", 10, 10))
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err == nil || !strings.Contains(err.Error(), "route-search work limit") {
		t.Fatalf("the regular layout must run out of its route-search budget on this drawing, got %v", err)
	}
	if !isOVGOrRouteLimitError(err) {
		t.Errorf("not taken for a resource limit: %v", err)
	}
}

// Through Layout: a drawing without the option that runs out of the
// route-search budget is drawn by the dense fallback, not failed. The person
// keeps the dense layout from going first. The fallback curves the
// connections, the drawing being dense, where the regular layout's routes are
// orthogonal: so the test also fails if any seed of the regular layout gets
// through.
func TestOverTheRouteBudgetFallsBackToTheDenseLayout(t *testing.T) {
	skipSlowUnderRace(t, 20)
	src := fullyConnectedRanks("direction: down\n", 10, 10) + "u: {shape: person}\nu -> L0_0\n"
	requireRegularLayoutFails(t, src, "route-search work limit")
	g := compileAuditD2Graph(t, src)
	if err := Layout(t.Context(), g, nil); err != nil {
		t.Fatalf("Layout failed instead of falling back to the dense layout: %v", err)
	}
	for _, e := range g.Edges {
		if len(e.Route) < 2 || !e.IsCurve {
			t.Fatalf("%s is not curved as the dense fallback curves it (%d points)", e.AbsID(), len(e.Route))
		}
	}
}

// requireRegularLayoutFails checks that the regular layout fails on src with
// an error that mentions what, so that a test built on that failure notices
// if a change to TALA's limits lets the drawing through.
func requireRegularLayoutFails(t *testing.T, src, what string) {
	t.Helper()
	input, err := newSeedInput(t.Context(), compileAuditD2Graph(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runLocalSeeds(t.Context(), input, []int64{1}, 1); err == nil || !strings.Contains(err.Error(), what) {
		t.Fatalf("the regular layout must fail on this drawing with %q, got %v", what, err)
	}
}
