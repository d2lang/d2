package d2talalayout

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

func TestAnchorGapReplay(t *testing.T) {
	_, input := directionTestInput(t, "a.b -> c.d")
	ctx := placement.WithPlacementMemo(t.Context())
	var spare atomic.Int32
	run := func(workers int32) seedResult {
		t.Helper()
		spare.Store(workers)
		ctx := context.WithValue(ctx, anchorSpareKey{}, &spare)
		a := runLocalSeedOptions(ctx, input, 0, 1, true, nil)
		if a.err != nil || a.result.resumeGaps == nil {
			t.Fatalf("missing checkpoint, error %v", a.err)
		}
		if spare.Load() != workers {
			t.Fatal("anchor returned without joining the replay")
		}
		closer, got, err := considerTightGaps(ctx, input, a.result)
		if err != nil || closer == ctx || got.resumeGaps != nil {
			t.Fatalf("expected the tighter drawing, error %v", err)
		}
		return got
	}
	want := run(0)
	got := run(1)
	if got.score.compare(want.score) != 0 {
		t.Fatal("score changed")
	}
	for i, n := range want.graph.Nodes {
		if !reflect.DeepEqual(n.Box, got.graph.Nodes[i].Box) {
			t.Fatalf("node %d moved", i)
		}
	}
	for i, e := range want.graph.Edges {
		if !reflect.DeepEqual(e.Points, got.graph.Edges[i].Points) {
			t.Fatalf("edge %d moved", i)
		}
	}
	guarded, _, err := layoutgraph.EnsureTransactionWorkGuard(context.WithValue(ctx, anchorSpareKey{}, &spare), "shared")
	if err != nil {
		t.Fatal(err)
	}
	a := runLocalSeedOptions(guarded, input, 0, 1, true, nil)
	if a.err != nil || a.result.resumeGaps != nil {
		t.Fatalf("shared budget captured a checkpoint or failed, error %v", a.err)
	}
}

func TestAnchorGapReplayRetry(t *testing.T) {
	if !seedsRunConcurrently {
		t.Skip("no scheduler")
	}
	var spare atomic.Int32
	spare.Store(1)
	a := anchorGapReplay{spare: &spare}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	first := a.start(canceled, new(engine.PreGapCheckpoint))
	a.work.Wait()
	if !a.started || spare.Load() != 1 {
		t.Fatal("canceled worker did not return its slot")
	}
	if _, _, err := first(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost replay error %v", err)
	}
	if a.start(t.Context(), nil) != nil {
		t.Fatal("retry retained old checkpoint")
	}
	// The second checkpoint must run on demand, with the consumer's context.
	again := a.start(t.Context(), new(engine.PreGapCheckpoint))
	if _, _, err := again(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("did not use the new checkpoint, error %v", err)
	}
}
