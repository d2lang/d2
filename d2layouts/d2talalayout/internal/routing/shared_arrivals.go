package routing

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// SeparateSharedArrivals exposes arrowheads hidden by a common final run.
// A two-bend route can shorten its middle run to reach a free slot on the
// same face. Neither endpoint box nor any other wire has to move. The caller
// checks the source styles for decorations absent from the layout graph.
func SeparateSharedArrivals(ctx context.Context, g *layoutgraph.Graph) error {
	if ctx == nil || g == nil {
		return layoutgraph.Validate(ctx, "SeparateSharedArrivals", g)
	}
	if g.IsRootHierarchy || g.IsTweenSample || len(g.Edges) < 2 || shortcutInputTooLarge(g) {
		return ctx.Err()
	}
	err := runAtomicRouteStage(ctx, "SeparateSharedArrivals", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		env, err := hierarchyRouteObstacles(g, guard)
		if err != nil || env == nil {
			return err
		}
		for _, e := range g.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			key, ok := ordinaryArrival(e)
			if !ok || e.IsNestedProxy || e.HasNestedAnchor() || e.MovingIcon.Footprint != 0 ||
				e.From.RigidSize || e.To.RigidSize || e.From.ForceHierarchy || e.To.ForceHierarchy {
				continue
			}
			if err := env.separateArrival(e, key); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errRouteStageWorkLimit) {
		return ctx.Err()
	}
	return err
}

func (env fanObstacles) separateArrival(e *layoutgraph.Edge, key arrivalTrack) error {
	p := e.Points
	axis := key.face.IsVertical()
	at := channelCoordinate(p[3], axis)
	delta := channelCoordinate(p[1], axis) - at
	room := math.Abs(delta) - layoutgraph.MinPortClearance
	if room < fanMarkerPitch || math.Abs(channelCoordinate(p[3], !axis)-channelCoordinate(p[2], !axis)) < layoutgraph.MinPortClearance {
		return nil
	}
	// Preserve port order. A neighbor between the old and new tips blocks
	// the move even when the proposed slot itself is clear.
	shared := false
	for _, other := range e.To.Edges {
		if err := env.guard.step(); err != nil {
			return err
		}
		if other == e || other.IsInvisible {
			continue
		}
		if other.IsLoop() {
			return nil
		}
		tip, next := fanEndpoint(other, e.To)
		if fanFace(e.To, tip, next) != key.face {
			continue
		}
		offset := channelCoordinate(tip, axis) - at
		if offset == 0 && other.HasArrowTo(e.To) {
			if joinsStraightArrival(e, other) {
				return nil
			}
			shared = true
		}
		if offset*delta > 0 {
			room = min(room, math.Abs(offset)-fanMarkerPitch)
		}
	}
	if !shared {
		return nil
	}
	lo, hi := fanFaceSpan(e.To, key.face)
	margin := max(layoutgraph.FanCornerInset, layoutgraph.SidePortMarginFraction*(hi-lo))
	for _, shift := range []float64{2 * fanMarkerPitch, fanMarkerPitch} {
		slot := at + math.Copysign(shift, delta)
		if shift > room || slot < lo+margin || slot > hi-margin {
			continue
		}
		candidate := *e
		candidate.Points = slices.Clone(p)
		candidate.Points[2] = atCorridorCoordinate(p[2], axis, slot)
		candidate.Points[3] = atCorridorCoordinate(p[3], axis, slot)
		// In particular, preserve each ancestor's boundary transitions and
		// clear its title. No new wire crossing is allowed for this move.
		clear, err := env.safeTrack(e, &candidate, nil)
		if err != nil {
			return err
		}
		if clear {
			e.Points = candidate.Points
			break
		}
	}
	return nil
}

// A branch that turns onto an unlabelled straight wire reads as a single
// incoming arrow. Keep that junction if the wires look alike and the bend
// falls strictly inside the straight run to their common tip.
func joinsStraightArrival(branch, straight *layoutgraph.Edge) bool {
	if straight.To != branch.To || straight.From == branch.From || len(straight.Points) != 2 ||
		straight.IsCurve || straight.HasTableColumn() || straight.HasNestedAnchor() || straight.IsNestedProxy ||
		branch.KeepExplicit || straight.KeepExplicit || straight.Label != nil ||
		straight.SourceArrowheadLabel != nil || straight.TargetArrowheadLabel != nil {
		return false
	}
	bend, start, end := branch.Points[2], straight.Points[0], straight.Points[1]
	return *bend != *start && *bend != *end && shortcutPointOnSegment(bend, start, end) && edgesCanShareStem(branch, straight)
}
