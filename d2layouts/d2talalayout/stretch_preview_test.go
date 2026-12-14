package d2talalayout

import (
	"context"
	"maps"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

func TestStretchPreviewInputs(t *testing.T) {
	p := &stretchPreview{
		seed: 7,
		caps: map[layoutgraph.EntityID]placement.AxisPrescale{
			1: {Width: 150, Height: 100},
			2: {Width: 120, Height: 100, KeepFontSize: true},
		},
		graph: new(layoutgraph.Graph),
	}
	if p.result(7, maps.Clone(p.caps)) != p.graph {
		t.Fatal("missed an identical plan")
	}
	if p.result(9, p.caps) != nil || p.result(7, nil) != nil {
		t.Fatal("reused a different seed or empty plan")
	}
	for _, other := range []placement.AxisPrescale{
		{Width: 150.125, Height: 100},
		{Width: 150, Height: 99.875},
		{Width: 150, Height: 100, KeepFontSize: true},
	} {
		changed := maps.Clone(p.caps)
		changed[1] = other
		if p.result(7, changed) != nil {
			t.Fatalf("reused a changed cap: %+v", other)
		}
	}
}

func TestStretchPreviewAfterTrim(t *testing.T) {
	ctx := context.WithValue(t.Context(), trialWorkersKey{}, 2)
	g, input, current := selectedSeed(t, ctx, `a -- b -- c -- d -- a
a -- b
a -- b
a -- b
a -- c
a -- d
a -- e -- f -- g -- a`)
	var p stretchPreview
	if p.prepare(t.Context(), input, current) {
		t.Fatal("prepared a preview without workers")
	}
	trimmed, err := considerPrescaleTrim(context.WithValue(ctx, stretchPreviewKey{}, &p), g, input, current, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !seedsRunConcurrently {
		if p.graph != nil {
			t.Fatal("started a preview without a scheduler")
		}
		return
	}
	if p.graph == nil {
		t.Fatal("missing resize preview")
	}
	trimmed.flags |= seedElasticAllowRelayout
	plan, err := planElasticStretch(ctx, input, trimmed)
	if err != nil || plan == nil || p.result(trimmed.seed, plan.feedback) == nil {
		t.Fatal("preview did not match the actual feedback plan", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	q := stretchPreview{seed: p.seed, caps: p.caps}
	q.run(cancelled, input)
	if q.graph != nil {
		t.Fatal("kept the cancelled result")
	}
}

func TestAnchorStretchReleasesWorkers(t *testing.T) {
	if !seedsRunConcurrently {
		t.Skip("requires concurrent trials")
	}
	synctest.Test(t, func(t *testing.T) {
		var spare atomic.Int32
		spare.Store(1)
		ctx := context.WithValue(t.Context(), trialWorkersKey{}, 1)
		ctx = context.WithValue(ctx, anchorSpareKey{}, &spare)
		start := time.Now()
		var starts [4]time.Duration
		var calls [4]int
		if !runStretchTrials(ctx, 4, new(layoutgraph.Graph), func(i int) {
			calls[i]++
			starts[i] = time.Since(start)
			time.Sleep(time.Duration(i+1) * time.Second)
			if i == 1 && spare.Load() != 1 {
				t.Error("kept borrowed worker until the whole batch finished")
			}
		}) {
			t.Fatal("skipped anchor trials")
		}
		// The worker on job 2 finishes after 3s and takes job 1. The worker on job 3
		// finishes a second later and can help another anchor immediately.
		if starts != [4]time.Duration{5 * time.Second, 3 * time.Second, 0, 0} || calls != [4]int{1, 1, 1, 1} || spare.Load() != 1 {
			t.Fatalf("starts=%v calls=%v idle=%d", starts, calls, spare.Load())
		}
	})
}
