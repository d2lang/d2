package packing

import (
	"math"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// candidateOrderingDisabled makes prepare decline, so tests can compare the
// plain loop with the ordered one. Production code never sets it.
var candidateOrderingDisabled bool

// packTrial is a candidate position (its index in the candidate list) and
// the score of the packing with the subgraph there.
type packTrial struct {
	index int
	score packingScore
}

// candidateOrdering is BinPack's score-ordered candidate validation, with
// scratch reused across the subgraphs of one packGuarded call.
//
// BinPack keeps the valid candidate with the lowest score (the first in
// candidate order among equal scores), where a candidate is valid when its
// transaction commits and the checks after the commit pass, and its score is
// the packing frame score after the commit. Committing every candidate is the
// expensive part. Instead, prepare drops the candidates whose commit is
// certain to be rejected (Transaction.PlacementRejected) and scores the
// others on the translated geometry without a transaction; the caller then
// validates them in ascending order of score, stable in candidate order, and
// stops at the first valid one: no candidate with a lower score is valid, and
// none earlier in candidate order with the same score. Candidates whose score
// is NaN or +Inf can never be chosen (the choice needs score < best, which
// starts at +Inf) and are dropped. This changes which commits run, so only
// the work charged to the budgets changes.
type candidateOrdering struct {
	trials   []packTrial // the candidates kept, in candidate order
	order    []int32     // indices into trials, by ascending score
	topLefts []geo.Point
	saved    []geo.Point
}

// prepare fills o.trials and o.order for currPacking's candidate positions.
// A transaction here only moves the packing and synchronizes groups.
// Score translations directly when there are no groups to synchronize
// or a leaf sweep can perform the synchronization just once.
func (o *candidateOrdering) prepare(
	txn *layoutgraph.Transaction,
	g *layoutgraph.Graph,
	candidates []geo.Point,
	currPacking layoutgraph.Nodes,
	currTL geo.Point,
	packedWithCurr layoutgraph.Nodes,
	frame packingFrame,
	guard *limits.WorkGuard,
) (bool, error) {
	o.trials = o.trials[:0]
	o.order = o.order[:0]
	if candidateOrderingDisabled || len(g.Sequences) != 0 {
		return false, nil
	}
	for _, n := range currPacking {
		if n == nil || n.TopLeft == nil {
			// The translation fails inside the commit, as it did.
			return false, nil
		}
	}
	// All positions are saved before any moves: nodes that share a top-left
	// point are translated once each, as the commit's operation does.
	var sweep layoutgraph.LeafSweep
	var batched bool
	// Preparing a sweep compares every two nodes. Few positions don't pay for it.
	if len(currPacking) == 1 && len(candidates) >= max(12, len(g.Nodes)/8) && len(g.Nodes) >= 8 {
		if len(g.Clusters) > 0 {
			defer txn.Rollback()
		}
		sweep, batched = txn.PrepareLeafSweep(currPacking[0])
	}
	if !batched && len(g.Clusters) != 0 {
		return false, nil
	}
	var prefix stationaryPacking
	if batched {
		prefix.enabled = canReusePackingBounds(packedWithCurr, currPacking[0])
	}
	o.saved = o.saved[:0]
	for _, n := range currPacking {
		o.saved = append(o.saved, *n.TopLeft)
	}
	for index, p := range candidates {
		if err := guard.Step(); err != nil {
			return false, err
		}
		offsetX := p.X - currTL.X
		offsetY := p.Y - currTL.Y
		o.topLefts = o.topLefts[:0]
		for _, n := range currPacking {
			o.topLefts = append(o.topLefts, geo.Point{X: n.TopLeft.X + offsetX, Y: n.TopLeft.Y + offsetY})
		}
		if batched {
			if sweep.Rejects(o.topLefts[0]) {
				continue
			}
		} else if txn.PlacementRejected(currPacking, o.topLefts) {
			continue
		}
		for _, n := range currPacking {
			n.Translate(offsetX, offsetY)
		}
		score, err := prefix.score(frame, packedWithCurr, guard)
		for k, n := range currPacking {
			*n.TopLeft = o.saved[k]
		}
		if err != nil {
			return false, err
		}
		if !score.usable() {
			continue
		}
		o.trials = append(o.trials, packTrial{index: index, score: score})
	}
	// A stable sort's result depends only on the keys, so sorting indices
	// gives the order sorting the trials would, with the sort that []int32
	// already instantiates.
	for k := range o.trials {
		o.order = append(o.order, int32(k))
	}
	xsort.StableFunc(o.order, func(a, b int32) int {
		return o.trials[a].score.compare(o.trials[b].score)
	})
	return true, nil
}

// A leaf sweep moves only the last box. Outside labels can change their
// padding when a *different* box moves, so retain the full scan for them.
// At the root with no fixed origin the two bounds functions agree.
func canReusePackingBounds(nodes layoutgraph.Nodes, leaf *layoutgraph.Node) bool {
	if len(nodes) < 8 || nodes[len(nodes)-1] != leaf {
		return false
	}
	for i, n := range nodes {
		if n == nil || n.TopLeft == nil || n.OwningContainer() != nil || n.FixedTopLeft != nil ||
			n.Label != nil && n.Label.Position.IsOutside() || i < len(nodes)-1 && n.TopLeft == leaf.TopLeft {
			return false
		}
	}
	return true
}

type stationaryPacking struct {
	enabled, ready bool
	low, high      geo.Point
}

func (p *stationaryPacking) score(frame packingFrame, nodes layoutgraph.Nodes, guard *limits.WorkGuard) (packingScore, error) {
	if !p.enabled {
		return frame.score(nodes, guard)
	}
	last := len(nodes) - 1
	if !p.ready {
		var err error
		p.low, p.high, err = packBoundingBox(nodes[:last], guard)
		if err != nil {
			return packingScore{}, err
		}
		p.ready = true
	} else if err := guard.Add(int64(last)); err != nil {
		return packingScore{}, err
	}
	low, high, err := packNodeBoundingBox(nodes[last], nodes, guard)
	if err != nil {
		return packingScore{}, err
	}
	if err := guard.Finish(); err != nil {
		return packingScore{}, err
	}
	if !frame.useCanvasBounds {
		// packFixedOrigin visits the first root and then every box.
		if err := guard.Add(1 + int64(len(nodes))); err != nil {
			return packingScore{}, err
		}
		if err := guard.Finish(); err != nil {
			return packingScore{}, err
		}
	}
	low.X, low.Y = math.Min(p.low.X, low.X), math.Min(p.low.Y, low.Y)
	high.X, high.Y = math.Max(p.high.X, high.X), math.Max(p.high.Y, high.Y)
	return frame.scoreBounds(low, high, guard)
}
