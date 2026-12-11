package hierarchy

import "context"

type keywordOrderKey struct{}

// WithKeywordOrder marks a layout as a keyword-order trial: in a scope where
// the author wrote shape: hierarchy, the ranks are ordered with both sweeps,
// each followed by sifting and by untangling neighbouring ranks (see
// sweepBothWays). The order differs from the single sweep's only where that
// counts fewer crossings between ranks. The step counts straight lines between
// rank slots, not the routed drawing, so the coordinator lays the selected seed
// out this way too when its ordinary attempt found such a scope, and keeps the
// drawing only when the score of the finished layout prefers it.
func WithKeywordOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, keywordOrderKey{}, true)
}

// KeywordOrderProbe records whether a keyword-order trial would order some
// scope of an ordinary seed attempt differently. Each attempt owns its probe.
type KeywordOrderProbe struct {
	CanDiffer bool
}

// WithKeywordOrderProbe observes an ordinary placement without changing its
// order. Inside a keyword-order trial there is nothing left to observe.
func WithKeywordOrderProbe(ctx context.Context, probe *KeywordOrderProbe) context.Context {
	if ordersKeywordScopes(ctx) {
		return ctx
	}
	return context.WithValue(ctx, keywordOrderKey{}, probe)
}

func ordersKeywordScopes(ctx context.Context) bool {
	return ctx.Value(keywordOrderKey{}) == true
}

// keywordOrderProbe returns the probe of an ordinary attempt that has not yet
// found a scope to order differently.
func keywordOrderProbe(ctx context.Context) *KeywordOrderProbe {
	probe, _ := ctx.Value(keywordOrderKey{}).(*KeywordOrderProbe)
	if probe == nil || probe.CanDiffer {
		return nil
	}
	return probe
}

// bothSweepsFindFewer reports whether sweepBothWays, started from initial,
// would order byLevel with fewer crossings than its present order, the single
// top-down sweep's after sifting. byLevel keeps its present order.
func bothSweepsFindFewer(ctx context.Context, byLevel map[int][]*placementNode, initial hierarchyOrderSnapshot) (bool, error) {
	var scratch crossingScratch
	single, _ := totalHierarchyCrossings(byLevel, &scratch)
	if single == 0 {
		return false, nil
	}
	present := snapshotHierarchyOrder(byLevel)
	defer func() {
		restoreHierarchyOrder(byLevel, present)
		initializeRanks(byLevel)
	}()
	// The top-down pass of sweepBothWays is the present order, untangled.
	if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
		return false, err
	}
	if crossings, _ := totalHierarchyCrossings(byLevel, &scratch); crossings < single {
		return true, nil
	}
	restoreHierarchyOrder(byLevel, initial)
	initializeRanks(byLevel)
	minimizeHierarchyCrossings(byLevel, true)
	if err := globalSifting(byLevel); err != nil {
		return false, err
	}
	if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
		return false, err
	}
	crossings, _ := totalHierarchyCrossings(byLevel, &scratch)
	if crossings < single {
		return true, nil
	}
	restoreHierarchyOrder(byLevel, initial)
	initializeRanks(byLevel)
	if err := optimizeDirectedCrossings(ctx, byLevel, true); err != nil {
		return false, err
	}
	crossings, _ = totalHierarchyCrossings(byLevel, &scratch)
	return crossings < single, nil
}
