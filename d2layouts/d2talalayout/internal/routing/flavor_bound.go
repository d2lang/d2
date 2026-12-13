package routing

import (
	"errors"
	"math"
	"sync/atomic"

	"github.com/d2lang/d2/lib/geo"
)

var errDominatedFlavor = errors.New("another routing order already has a lower cost")

// Only a completed route set without blind fallbacks may stop its siblings.
// Distance is a sum of nonnegative path lengths and penalties. A partial
// route can get more expensive or need a blind fallback, never improve.
type flavorBound struct{ distance atomic.Uint64 }

func shareFlavorBound(routers []*ovgEdgeRouter, g *ovgBuildGuard) {
	if len(routers) < 2 || len(routers) > maxRouteSearchFlavors || g.stage == nil || g.tailUnits == 0 || g.stage.limit != maxEdgeRoutingStageWorkUnits {
		return
	}
	// The stage budget covers all connected components. Only stop a
	// search when every remaining worker could spend its full allowance
	// and the stage would still have enough room for restoration. Thus
	// scheduling can never determine whether the stage exceeds its limit.
	room := g.stage.limit - uint64(len(routers))*maxRouteSearchWorkUnits
	if g.tailUnits > room || g.pending > room-g.tailUnits || atomic.LoadUint64(&g.stage.used) > room-g.tailUnits-g.pending {
		return
	}
	for _, r := range routers {
		w := r.work
		if w == nil || w.done == nil || !w.deferAggregate || w.aggregate != g.stage || w.metrics != nil {
			return
		}
		if !(r.turnCost >= 0 && r.crossingCost >= 0 && r.nonCenterPortCost >= 0) {
			return
		}
	}
	b := new(flavorBound)
	b.distance.Store(math.Float64bits(math.Inf(1)))
	for _, r := range routers {
		r.bound = b
	}
}

func (b *flavorBound) completed(resp GenerateRouteResponse) {
	if resp.Err != nil || resp.BlindFallbackCount != 0 || !(resp.Distance >= 0) {
		return
	}
	for old := b.distance.Load(); resp.Distance < math.Float64frombits(old); old = b.distance.Load() {
		if b.distance.CompareAndSwap(old, math.Float64bits(resp.Distance)) {
			return
		}
	}
}

func (b *flavorBound) lost(blind int, d float64) bool {
	best := math.Float64frombits(b.distance.Load())
	if math.IsInf(best, 1) {
		return false
	}
	// Selection compares in fixed order using a tolerance, so a chain
	// of near ties could affect which result becomes the incumbent.
	// Keep every prefix within even a full chain of the published cost.
	return blind > 0 || d-best > maxRouteSearchFlavors*geo.PRECISION
}
