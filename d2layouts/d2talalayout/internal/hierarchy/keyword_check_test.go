package hierarchy

import (
	"context"
	"slices"
	"sync"
	"testing"
)

func TestKeywordOrderCheck(t *testing.T) {
	ctx, same := WithKeywordOrderCheck(WithOrderMemo(t.Context()))
	if !same() || beginOrderCheck(t.Context(), nil) != nil {
		t.Fatal("empty layout should be equivalent without a probe")
	}
	var wg sync.WaitGroup
	for worker := range 6 {
		levels := orderFixture(4, 6)
		levels[1][1].rank = 0 // A dummy can arrive with a non-canonical rank.
		check := beginOrderCheck(ctx, levels)
		if check == nil || same() {
			t.Fatal("certified a pending scope")
		}
		wg.Go(func() {
			if err := sweepBothWays(ctx, levels, true); err != nil {
				t.Error(err)
				return
			}
			want := orderIDs(levels)
			check()
			if !slices.Equal(want, orderIDs(levels)) {
				t.Errorf("scope %d changed order", worker)
			}
		})
	}
	wg.Wait()
	if !same() {
		t.Fatal("matching scopes were not recognized")
	}
}

func TestKeywordOrderCheckRejectsDivergence(t *testing.T) {
	for _, name := range []string{"rank", "children", "canceled", "missing level"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx, same := WithKeywordOrderCheck(WithOrderMemo(ctx))
			levels := orderFixture(4, 6)
			if name == "missing level" {
				delete(levels, 1)
				if beginOrderCheck(ctx, levels) != nil || same() {
					t.Fatal("incomplete levels certified")
				}
				return
			}
			check := beginOrderCheck(ctx, levels)
			if err := sweepBothWays(ctx, levels, true); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "rank":
				levels[1][0].rank++
			case "children":
				for _, p := range levels[1] {
					if len(p.children) > 1 {
						p.children[0], p.children[1] = p.children[1], p.children[0]
						break
					}
				}
			case "canceled":
				cancel()
			}
			want := orderIDs(levels)
			check()
			if same() {
				t.Fatal("unverified result allowed reuse")
			}
			if !slices.Equal(want, orderIDs(levels)) {
				t.Fatal("failed check did not restore rank slots")
			}
		})
	}
}
