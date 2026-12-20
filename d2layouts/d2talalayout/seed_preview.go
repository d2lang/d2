package d2talalayout

import (
	"context"
	"errors"
	"math"
	"sync"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
)

// Read the first aligned placement, before normalizing gaps, packing or
// routing. If the centers are off both axes, a wire may need a bend. If
// the boxes also miss each other on both axes, even sliding the ports
// cannot give a straight orthogonal connection at this placement.
type seedPreview struct {
	crossings, offAxis, diagonal int64
	wire, internalWire           float64
}

func previewSeed(ctx context.Context, g *layoutgraph.Graph) (seedPreview, error) {
	var p seedPreview
	for _, e := range g.Edges {
		a, b := e.From, e.To
		if e.IsInvisible || a == nil || b == nil || a == b || a.TopLeft == nil || b.TopLeft == nil {
			continue
		}
		x := math.Abs(a.TopLeft.X + a.Width/2 - (b.TopLeft.X + b.Width/2))
		y := math.Abs(a.TopLeft.Y + a.Height/2 - (b.TopLeft.Y + b.Height/2))
		if x > 0 && y > 0 {
			p.offAxis++
		}
		dx, dy := x-(a.Width+b.Width)/2, y-(a.Height+b.Height)/2
		if dx > 0 && dy > 0 {
			p.diagonal++
		}
		gap := max(0, dx) + max(0, dy)
		p.wire += gap
		if childInScope(a, nil) == childInScope(b, nil) {
			p.internalWire += gap
		}
	}
	x, err := placementcost.GraphEdgeCrossings(ctx, g)
	// Straight segments are poor predictors on very dense graphs.
	// Zero disables screening, including when either reference has
	// no projected crossings at all.
	if x <= int64(len(g.Edges)) {
		p.crossings = x
	}
	return p, err
}

// The estimate can overstate the final cost. Demand a large crossing gap
// (at least six and at least 50%) and 10% more wire than the same
// reference. Both independent starts must have better bend prospects.
func (p seedPreview) trails(refs [2]seedPreview) bool {
	behind := false
	for _, r := range refs {
		// A later row alignment can still fix detours between groups.
		// Preserve starts with shorter routes inside the groups.
		if r.crossings == 0 || p.offAxis <= r.offAxis || p.diagonal <= r.diagonal || p.internalWire < r.internalWire {
			return false
		}
		if p.crossings >= r.crossings+6 && 2*p.crossings >= 3*r.crossings && p.wire > 1.1*r.wire {
			behind = true
		}
	}
	return behind
}

type routedSeed struct {
	clean     bool
	crossings int64
	penalty   float64
}

func (p seedPreview) losesToRouted(refs [2]routedSeed) bool {
	// Use the crossing and half-turn weights from quality.Evaluate. Require
	// the projected score to lose even to the worse of the two routed seeds.
	estimate := float64(p.crossings) + 0.5*float64(p.offAxis)
	for _, r := range refs {
		if !r.clean || p.crossings <= r.crossings || estimate <= 1.1*r.penalty {
			return false
		}
	}
	return true
}

// Workers take indices in order, even with a single worker. Only later
// attempts may wait, and only for the first two. Publish a missing preview
// on early return so a failure cannot strand another worker.
type seedScreen struct {
	ready, finished sync.WaitGroup
	placements      [2]seedPreview
	routed          [2]routedSeed
}

func newSeedScreen(ctx context.Context, g *layoutgraph.Graph, count int) *seedScreen {
	// On smaller diagrams, waiting for two scores can cost as much
	// as routing the candidate. Keep those attempts independent.
	if count < 3 || len(g.Edges) < 40 || len(g.Edges) > 200 || len(g.Nodes) > 200 ||
		g.IsRootHierarchy || g.IsTweenSample || g.HasFixedNode() || layoutgraph.HasTransactionWorkGuard(ctx) {
		return nil
	}
	s := new(seedScreen)
	s.ready.Add(len(s.placements))
	s.finished.Add(len(s.routed))
	return s
}

var errUnpromisingSeed = errors.New("TALA seed screened before routing")

func (s *seedScreen) run(ctx context.Context, input seedInput, i int, seed int64) localSeedAttempt {
	if s == nil {
		return runLocalSeedOptions(ctx, input, i, seed, true, nil)
	}
	if i >= len(s.placements) {
		return runLocalSeedOptions(ctx, input, i, seed, true, s.check)
	}
	var previewed *layoutgraph.Graph
	defer func() {
		if previewed == nil {
			s.ready.Done()
		}
		s.finished.Done()
	}()
	a := runLocalSeedOptions(ctx, input, i, seed, true, func(ctx context.Context, g *layoutgraph.Graph) error {
		p, err := previewSeed(ctx, g)
		if err == nil {
			s.placements[i] = p
			previewed = g
			s.ready.Done()
		}
		return err
	})
	// A split/join overflow can restart the pipeline on a fresh graph.
	// Never pair a failed placement with the retry's score.
	if a.err == nil && previewed != nil && a.result.graph == previewed {
		r := a.result
		s.routed[i] = routedSeed{
			clean:     r.score.hardDefects == 0 && r.metrics.TextOcclusions == 0,
			crossings: r.metrics.InteriorCrossings,
			penalty:   r.score.penalty,
		}
	}
	return a
}

func (s *seedScreen) check(ctx context.Context, g *layoutgraph.Graph) error {
	p, err := previewSeed(ctx, g)
	if err != nil || p.crossings < 6 || p.diagonal == 0 {
		return err
	}
	if seedsRunConcurrently {
		s.ready.Wait()
	}
	if p.trails(s.placements) {
		if seedsRunConcurrently {
			s.finished.Wait()
		}
		if ctx.Err() == nil && p.losesToRouted(s.routed) {
			return errUnpromisingSeed
		}
	}
	return ctx.Err()
}
