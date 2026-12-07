package routing

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// AlignHierarchyArrivals brings forward arrows into a merge through its
// upstream face, reserving space around existing arrowheads.
func AlignHierarchyArrivals(ctx context.Context, g *layoutgraph.Graph) error {
	if ctx != nil && shortcutInputTooLarge(g) {
		return ctx.Err()
	}
	err := runAtomicRouteStage(ctx, "AlignHierarchyArrivals", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		env, err := hierarchyRouteObstacles(g, guard)
		if err != nil || env == nil {
			return err
		}
		for _, sink := range g.Nodes {
			if automaticFanFace(sink) && len(sink.Edges) >= 2 {
				if err := env.alignArrivals(sink); err != nil {
					return err
				}
			}
		}
		return checkTrackExtent(g)
	})
	if errors.Is(err, errTrackBounds) || errors.Is(err, errRouteStageWorkLimit) {
		return ctx.Err()
	}
	return err
}

type rankArrival struct {
	track           nestedTrack
	source, port    float64
	facing, movable bool
}

func (env fanObstacles) alignArrivals(sink *layoutgraph.Node) error {
	dir := sink.ContainerDirection()
	if dir == geo.NONE {
		dir = geo.Bottom
	}
	var arrivals []rankArrival
	for _, e := range sink.Edges {
		if err := env.guard.step(); err != nil {
			return err
		}
		from, to, ok := e.DirectedEndpoints()
		if !ok || to != sink || !automaticFanFace(from) || from.Container != sink.Container ||
			from.Hierarchy != sink.Hierarchy || from.HierarchyLevel() >= sink.HierarchyLevel() || e.IsInvisible || e.HasTableColumn() {
			continue
		}
		t := nestedTrack{edge: e, from: from, to: to, dir: dir}
		t.fromPort = t.face(from, true, .5)
		t.toPort = t.face(to, false, .5)
		if t.toPort.X-t.fromPort.X < 2*fanMarkerPitch {
			continue
		}
		tail, next := fanEndpoint(e, from)
		tip, prior := fanEndpoint(e, sink)
		t.fromPort.Y = channelCoordinate(tail, dir.IsVertical())
		facing := fanFace(sink, tip, prior) == dir.GetOpposite()
		arrivals = append(arrivals, rankArrival{
			track: t, source: t.fromPort.Y, port: channelCoordinate(tip, dir.IsVertical()),
			facing: facing, movable: !facing && fanFace(from, tail, next) == dir,
		})
	}
	if len(arrivals) < 2 || !slices.ContainsFunc(arrivals, func(a rankArrival) bool { return a.movable }) {
		return nil
	}
	if err := stableSortRouteValues(arrivals, func(a, b rankArrival) bool { return a.source < b.source }, env.guard); err != nil {
		return err
	}
	lo, hi := fanFaceSpan(sink, dir.GetOpposite())
	for i, a := range arrivals {
		if !a.movable {
			continue
		}
		if err := env.guard.add(uint64(8 * len(arrivals))); err != nil {
			return err
		}
		left, right := arrivalSlotRange(arrivals, i, lo, hi)
		if left <= right {
			if _, err := env.placeArrival(arrivals, i, lo, hi, left, right); err != nil {
				return err
			}
			continue
		}
		// A straight lane near a corner can crowd out an outer approach.
		// Slide that whole lane only if both changes can be installed together.
		for _, j := range []int{i - 1, i + 1} {
			if j < 0 || j >= len(arrivals) || !arrivals[j].facing {
				continue
			}
			fixed := &arrivals[j]
			e := fixed.track.edge
			if len(e.Points) != 2 {
				continue
			}
			l, r := arrivalSlotRange(arrivals, j, lo, hi)
			if j < i {
				r = min(r, right-fanMarkerPitch)
			} else {
				l = max(l, left+fanMarkerPitch)
			}
			if l > r {
				continue
			}
			slot := min(r, max(l, fixed.port))
			if math.Abs(slot-fixed.port) > fanMarkerPitch ||
				j > 0 && slot <= arrivals[j-1].source || j+1 < len(arrivals) && slot >= arrivals[j+1].source ||
				!corridorSlidingPort(e.From, e.Points[0], dir.IsVertical(), slot) || !corridorSlidingPort(e.To, e.Points[1], dir.IsVertical(), slot) {
				continue
			}
			points, caption, previous := e.Points, e.Label, *fixed
			straight := []*geo.Point{
				atCorridorCoordinate(points[0], dir.IsVertical(), slot),
				atCorridorCoordinate(points[1], dir.IsVertical(), slot),
			}
			clear, err := env.installClearTrack(e, straight)
			if err != nil {
				return err
			}
			if !clear {
				continue
			}
			fixed.port, fixed.source = slot, slot
			roomLeft, roomRight := arrivalSlotRange(arrivals, i, lo, hi)
			if roomLeft <= roomRight {
				clear, err = env.placeArrival(arrivals, i, lo, hi, roomLeft, roomRight)
				if err != nil {
					return err
				}
				if clear {
					break
				}
			}
			e.Points, e.Label, *fixed = points, caption, previous
		}
	}
	return nil
}

// Usable slots stay in source order with one marker pitch between incoming rays.
func arrivalSlotRange(arrivals []rankArrival, i int, lo, hi float64) (float64, float64) {
	margin := faceCornerMargin(hi-lo, fanMarkerPitch/2)
	left, right := lo+margin, hi-margin
	for j, b := range arrivals {
		if !b.facing {
			continue
		}
		if j < i {
			left = max(left, b.port+fanMarkerPitch)
		} else if j > i {
			right = min(right, b.port-fanMarkerPitch)
		}
	}
	return left, right
}

func (env fanObstacles) placeArrival(arrivals []rankArrival, i int, lo, hi, left, right float64) (bool, error) {
	a := &arrivals[i]
	t := a.track
	slot := min(right, max(left, math.Round(lo+(hi-lo)*float64(i+1)/float64(len(arrivals)+1))))
	// If the source ray reaches this slot's interval, preserve a direct line.
	for _, target := range []float64{a.source, slot} {
		if target < left || target > right {
			continue
		}
		t.toPort.Y = target
		for _, fraction := range []float64{.5, 1.0 / 3, 2.0 / 3} {
			t.channel = math.Round(t.fromPort.X + fraction*(t.toPort.X-t.fromPort.X))
			if t.channel-t.fromPort.X < fanMarkerPitch || t.toPort.X-t.channel < fanMarkerPitch {
				continue
			}
			points := t.route()
			if len(points) > len(t.edge.Points)+1 || shortcutLength(points) > shortcutLength(t.edge.Points)+fanMarkerPitch {
				continue
			}
			clear, err := env.installClearTrack(t.edge, points)
			if err != nil {
				return false, err
			}
			if clear {
				a.facing, a.port = true, target
				return true, nil
			}
		}
	}
	return false, nil
}
