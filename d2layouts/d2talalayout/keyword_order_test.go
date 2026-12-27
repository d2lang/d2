package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Links of ranked diagrams in which the selected seed attempt leaves a scope
// that both sweeps order with fewer crossings between ranks. They were
// generated so that the finished drawing in that order scores better for some
// and worse for others, and so that for some the comparison as first placed
// would go the other way.
var keywordOrderTrialLinks = []string{
	"n6 -> n0\nn15 -> n2\nn2 -> n3\nn2 -> n4\nn9 -> n5\nn7 -> n6\nn8 -> n9\nn0 -> n11\nn14 -> n12\nn0 -> n13\nn10 -> n14\nn10 -> n15\nn7 -> n15\nn5 -> n3\nn8 -> n6\nn0 -> n4\nn12 -> n4\n",
	"n1 -> n0\nn2 -> n1\nn10 -> n2\nn2 -> n3\nn9 -> n4\nn7 -> n6\nn2 -> n7\nn3 -> n8\nn5 -> n9\nn10 -> n12\nn1 -> n8\nn3 -> n6\nn5 -> n2\nn12 -> n3\nn1 -> n6\nn12 -> n1\nn11 -> n12\n",
	"n1 -> n2\nn0 -> n3\nn12 -> n4\nn8 -> n6\nn8 -> n7\nn5 -> n8\nn12 -> n9\nn7 -> n11\nn8 -> n12\nn5 -> n3\nn2 -> n6\nn12 -> n11\nn3 -> n12\nn3 -> n6\nn6 -> n11\n",
	"n10 -> n0\nn0 -> n1\nn1 -> n2\nn5 -> n3\nn11 -> n4\nn11 -> n8\nn4 -> n9\nn7 -> n11\nn4 -> n12\nn3 -> n1\nn3 -> n4\nn0 -> n8\nn7 -> n3\nn6 -> n3\nn3 -> n8\nn1 -> n12\nn8 -> n9\n",
	"n1 -> n0\nn10 -> n1\nn7 -> n2\nn11 -> n3\nn10 -> n7\nn7 -> n8\nn11 -> n9\nn7 -> n12\nn1 -> n8\nn6 -> n9\nn11 -> n7\nn3 -> n8\nn5 -> n3\nn9 -> n0\nn11 -> n1\n",
	"n11 -> n0\nn8 -> n1\nn0 -> n2\nn8 -> n3\nn12 -> n4\nn3 -> n5\nn3 -> n6\nn1 -> n10\nn3 -> n13\nn12 -> n14\nn1 -> n13\nn1 -> n6\nn0 -> n13\nn9 -> n4\nn9 -> n3\nn14 -> n6\nn7 -> n3\nn4 -> n10\n",
}

// selectedSeed runs every configured seed without screening and returns
// the selected attempt with its graph and input before later passes.
func selectedSeed(t *testing.T, ctx context.Context, source string) (*d2graph.Graph, seedInput, seedResult) {
	t.Helper()
	g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	input, err := newSeedInput(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	seeds, concurrency, err := layoutPlan(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := runLocalSeeds(probeKeywordOrders(ctx), input, seeds, concurrency)
	if err != nil {
		t.Fatal(err)
	}
	return g, input, selected
}

// Where the selected seed has a keyworded scope that both sweeps order with
// fewer crossings, finishLayout finishes the seed in both orders and keeps the
// finished drawing the score prefers, which is not always the one that scored
// better as first placed.
func TestKeywordOrdersKeepTheBetterFinishedDrawing(t *testing.T) {
	ctx := context.Background()
	won, lost, turned := 0, 0, 0
	for i, links := range keywordOrderTrialLinks {
		g, input, selected := selectedSeed(t, ctx, "layout: hierarchical\n"+links)
		if !selected.has(seedKeywordOrderDiffers) {
			t.Errorf("source %d: the selected attempt found no scope to order differently", i)
			continue
		}
		ordered := hierarchy.WithKeywordOrder(ctx)
		placed := runLocalSeed(ordered, input, 0, selected.seed)
		if placed.err != nil {
			t.Fatal(placed.err)
		}
		orderedDrawing := placed.result
		orderedDrawing.seed = selected.seed
		if err := finishPasses(ordered, g, input, &orderedDrawing); err != nil {
			t.Fatal(err)
		}
		ordinaryDrawing := selected
		if err := finishPasses(ctx, g, input, &ordinaryDrawing); err != nil {
			t.Fatal(err)
		}

		got := selected
		if err := finishLayout(ctx, g, input, &got); err != nil {
			t.Fatal(err)
		}
		orderedWins := orderedDrawing.score.compare(ordinaryDrawing.score) < 0
		want, name := ordinaryDrawing, "ordinary"
		if orderedWins {
			want, name = orderedDrawing, "ordered"
			won++
		} else {
			lost++
		}
		if got.score.compare(want.score) != 0 {
			t.Errorf("source %d: the finished %s drawing scores better, but finishLayout kept another", i, name)
		}
		if orderedWins != (placed.result.score.compare(selected.score) < 0) {
			turned++
		}
	}
	if won == 0 || lost == 0 || turned == 0 {
		t.Errorf("the ordered drawing won for %d sources and lost for %d, against the first placement for %d; want some of each", won, lost, turned)
	}
}

// Only the attempts Layout selects from are probed, so the second drawing is
// paid only where the orders can differ, and once per layout at most: never
// for a source without the keyword, however its scopes are ranked, never for
// a keyworded scope that one sweep orders without crossings, and never for a
// placement that follows the selection.
func TestKeywordOrdersAreProbedOnlyForTheSelection(t *testing.T) {
	ctx := context.Background()
	for i, links := range keywordOrderTrialLinks {
		if _, _, selected := selectedSeed(t, ctx, links); selected.has(seedKeywordOrderDiffers) {
			t.Errorf("source %d without the keyword: the selected attempt found a scope to order differently", i)
		}
		_, input, selected := selectedSeed(t, ctx, "layout: hierarchical\n"+links)
		if later := runLocalSeed(ctx, input, 0, selected.seed); later.err != nil || later.result.has(seedKeywordOrderDiffers) {
			t.Errorf("source %d: a placement after the selection was probed again (error %v)", i, later.err)
		}
	}
	tree := "layout: hierarchical\nmill -> barn\nmill -> silo\nbarn -> hay\nbarn -> oats\nsilo -> corn\nsilo -> rye\n"
	if _, _, selected := selectedSeed(t, ctx, tree); selected.has(seedKeywordOrderDiffers) {
		t.Error("a keyworded tree: the selected attempt found a scope to order differently")
	}
}
