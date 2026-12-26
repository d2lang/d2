package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

const matchedBranchDiagram = `
Build: {
  start -> draft -> bundle
  start -> check -> report
  start -> copy -> archive
  start -> sign -> release
  start -> lint -> review
}
Publish: {
  web -> online -> done
  history -> index -> done
  app -> store -> done
  status -> alert -> done
  log -> record -> done
  history: Version history
}
Build.bundle -> Publish.web: files
Build.report -> Publish.status: alerts
Build.archive -> Publish.history: backup
Build.release -> Publish.app: build
Build.review -> Publish.log: notes
`

func TestMatchedBranchesAcrossScopes(t *testing.T) {
	for _, tc := range []struct{ name, directive string }{
		{"default", ""},
		{"root", "layout: hierarchical"},
		{"recursive", "layout: hierarchical\nBuild.layout: hierarchical\nPublish.layout: hierarchical"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := handoffGraph(t, matchedBranchDiagram+tc.directive)
			if err := Layout(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			for _, e := range g.Edges {
				if e.Src.Parent == e.Dst.Parent {
					continue
				}
				if len(e.Route) != 2 || math.Abs(e.Route[0].X-e.Route[1].X) > 1 {
					t.Errorf("expected straight handoff from %s to %s, got %v", e.Src.ID, e.Dst.ID, e.Route)
				}
			}
		})
	}
}

func TestMatchedBranchTrial(t *testing.T) {
	ctx := t.Context()
	g := handoffGraph(t, matchedBranchDiagram)
	in, err := newSeedInput(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := runLocalSeeds(ctx, in, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	trial, err := engine.MatchedBranchesCandidate(ctx, seed.graph)
	if err != nil {
		t.Fatal(err)
	}
	if trial == seed.graph {
		t.Fatal("no matched branch trial")
	}
	m, err := quality.Inspect(ctx, trial)
	if err != nil {
		t.Fatal(err)
	}
	if m.Crossings != 0 || m.InteriorCrossings != 0 || m.HiddenTerminals != 0 ||
		m.NodeOverlaps != 0 || m.RouteObstructions != 0 || m.TextOcclusions != 0 {
		t.Fatalf("expected clean parallel paths, got %+v", m)
	}
	shared, err := routing.UnrelatedSharedPairs(ctx, trial)
	if err != nil || shared != 0 {
		t.Fatalf("unrelated shared paths: %d, err %v", shared, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := engine.MatchedBranchesCandidate(cancelled, seed.graph); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestMatchedBranchesRejectIncompatiblePaths(t *testing.T) {
	for name, src := range map[string]string{
		"extra link": matchedBranchDiagram + "Build.check -> Publish.log",
		"cycle":      matchedBranchDiagram + "Build.one -> Build.two -> Build.one",
		"depth":      strings.Replace(matchedBranchDiagram, "copy -> archive", "copy -> tag -> archive", 1),
		"shape":      matchedBranchDiagram + "Publish.web.shape: oval",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			in, err := newSeedInput(ctx, handoffGraph(t, src))
			if err != nil {
				t.Fatal(err)
			}
			seed, err := runLocalSeeds(ctx, in, []int64{1}, 1)
			if err != nil {
				t.Fatal(err)
			}
			if hierarchy.HasMatchedBranches(seed.graph) {
				t.Fatal("unexpected matched branch candidate")
			}
		})
	}
}

// A compact horizontal layout of a small fan also has four turns. A tie
// on bends must not let the vertical candidate displace shorter paths.
func TestMatchedBranchesKeepCompactLanes(t *testing.T) {
	g := handoffGraph(t, `
In: {
  read -> a -> key
  read -> b -> via
  read -> c -> log
}
Out: {
  one -> x -> save
  two -> y -> save
  six -> z -> save
}
In.key -> Out.two
In.via -> Out.one
In.log -> Out.six
`)
	if err := Layout(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Edges {
		if e.Src.Parent != e.Dst.Parent && (len(e.Route) != 2 || e.Route[0].Y != e.Route[1].Y) {
			t.Errorf("expected short horizontal handoff from %s to %s, got %v", e.Src.ID, e.Dst.ID, e.Route)
		}
	}
}

func TestMatchedBranchesReserveWideFanPorts(t *testing.T) {
	for _, count := range []int{9, 12} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var src strings.Builder
			for i := 0; i < count; i++ {
				fmt.Fprintf(&src, "Scan.start -> Scan.page%d\nSave.key%d -> Save.done\n", i, i)
			}
			for i := 0; i < count; i++ {
				fmt.Fprintf(&src, "Scan.page%d -> Save.key%d: id%d\n", i, count-i-1, i)
			}
			ctx := t.Context()
			in, err := newSeedInput(ctx, handoffGraph(t, src.String()))
			if err != nil {
				t.Fatal(err)
			}
			seed, err := runLocalSeeds(ctx, in, []int64{1}, 1)
			if err != nil {
				t.Fatal(err)
			}
			trial, err := engine.MatchedBranchesCandidate(ctx, seed.graph)
			if err != nil {
				t.Fatal(err)
			}
			if trial == seed.graph {
				t.Fatal("expected a private fan placement")
			}
			report, err := quality.Inspect(ctx, trial)
			if err != nil || report.Crossings != 0 || report.HiddenTerminals != 0 || report.TextOcclusions != 0 ||
				report.NodeOverlaps != 0 || report.RouteObstructions != 0 {
				t.Fatalf("wide fan has defects: %+v, error %v", report, err)
			}
			sources, targets := map[float64]bool{}, map[float64]bool{}
			for _, e := range trial.Edges {
				if len(e.From.Edges) == count {
					sources[e.Points[0].X] = true
				}
				if len(e.To.Edges) == count {
					targets[e.Points[len(e.Points)-1].X] = true
				}
			}
			if len(sources) != count || len(targets) != count {
				t.Errorf("expected %d distinct ports per hub, got %d and %d", count, len(sources), len(targets))
			}
		})
	}
}

func TestMatchedBranchesPreferClearWideFan(t *testing.T) {
	// A compact placement wraps branches around the fork and join. Allow
	// the clean two-row layout to spend extra space for a clear handoff.
	destinations := []int{12, 5, 11, 2, 6, 0, 8, 9, 3, 7, 1, 10, 4}
	var src strings.Builder
	src.WriteString("Source: {\n")
	for i := range destinations {
		fmt.Fprintf(&src, "begin -> A%02d_0\n", i)
	}
	src.WriteString("}\nTarget: {\n")
	for i := range destinations {
		fmt.Fprintf(&src, "B%02d_0 -> finish\nB%02d_0: Item%s\n", i, i, strings.Repeat("M", i%7))
	}
	src.WriteString("}\n")
	for i, j := range destinations {
		fmt.Fprintf(&src, "Source.A%02d_0 -> Target.B%02d_0: Job\n", i, j)
	}
	g := handoffGraph(t, src.String())
	if err := Layout(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Edges {
		if e.Src.Parent != e.Dst.Parent && (len(e.Route) != 2 || math.Abs(e.Route[0].X-e.Route[1].X) > 1) {
			t.Errorf("expected a straight vertical handoff for %s, got %d points", e.AbsID(), len(e.Route))
		}
	}
}
