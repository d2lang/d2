package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type siblingFaceGrowth struct {
	source   *layoutgraph.Graph
	measured map[layoutgraph.EntityID]*layoutgraph.Node
	prior    map[*layoutgraph.Node]geo.Box
	min, max *geo.Point
}

func (s *siblingFaceGrowth) restore() {
	for n, box := range s.prior {
		n.Box = box
	}
}

// Grow a terminal's transverse face only when both added strips pay for a
// new straight branch. Stay inside the existing envelope and preserve the
// measured-size cap used by the flat visibility solver.
func (env fanObstacles) fitSiblingFace(hub *layoutgraph.Node, edges []*layoutgraph.Edge, t nestedTrack, s *siblingFaceGrowth) error {
	if s == nil || len(hub.Edges) != len(edges) || hub.IsContainer() || hub.FixedTopLeft != nil || len(hub.Nears) > 0 || hub.Shape.AspectRatio1() || hub.Icon != nil ||
		hub.Label != nil && (hub.Label.Position != label.InsideMiddleCenter || hub.Label.Width > hub.Width || hub.Label.Height > hub.Height) {
		return nil
	}
	lo, hi := t.face(hub, true, 0).Y, t.face(hub, true, 1).Y
	center := (lo + hi) / 2
	hubLo, hubHi := siblingPortInterior(lo, hi)
	targets := [2]bool{}
	need := hi - lo
	for _, e := range edges {
		if len(e.Points) <= 2 {
			continue
		}
		peer := hub.Adjacent(e)
		begin, end := t.face(peer, false, 0).Y, t.face(peer, false, 1).Y
		// Only a partially facing peer can justify a wider face. Distant
		// branches belong on the side of the box regardless of its size.
		if begin >= hi || end <= lo {
			continue
		}
		peerLo, peerHi := siblingPortInterior(begin, end)
		if max(peerLo, hubLo) <= min(peerHi, hubHi) {
			continue
		}
		mid := (begin + end) / 2
		side := 0
		if mid > center {
			side = 1
		}
		targets[side] = true
		need = max(need, 2*(math.Abs(mid-center)+fanMarkerPitch))
	}
	if !targets[0] || !targets[1] {
		return nil
	}
	if s.measured == nil {
		s.measured = make(map[layoutgraph.EntityID]*layoutgraph.Node, len(s.source.Nodes))
		for _, n := range s.source.Nodes {
			if n != nil {
				s.measured[n.ID] = n
			}
		}
		s.min, s.max = env.g.BoundingBox()
	}
	n := s.measured[hub.ID]
	if n == nil || t.dir.IsVertical() && n.DesiredWidth != nil || t.dir.IsHorizontal() && n.DesiredHeight != nil {
		return nil
	}
	natural := n.Height
	if t.dir.IsVertical() {
		natural = n.Width
	}
	limit := natural + max(min(n.Width, n.Height), layoutgraph.MinFaceGrowthBudget)
	if hi-lo >= limit {
		return nil
	}
	span := min(limit, math.Ceil(need))
	from := math.Round(center - span/2)
	to := from + span
	if from >= lo || to <= hi {
		return nil
	}
	xAxis := t.dir.IsVertical()
	if from < channelCoordinate(s.min, xAxis) || to > channelCoordinate(s.max, xAxis) {
		return nil
	}
	ignored := make(map[*layoutgraph.Edge]bool, len(edges))
	for _, e := range edges {
		ignored[e] = true
	}
	// Each added strip and its outer gutter must stay free of nearby ink,
	// including other routes, arrowheads, labels and enclosing frame walls.
	for _, v := range [][2]float64{{from - layoutgraph.NodeGap, lo}, {hi, to + layoutgraph.NodeGap}} {
		strip := *hub.TopLeft
		w, h := hub.Width, hub.Height
		if xAxis {
			strip.X = v[0]
			w = v[1] - v[0]
		} else {
			strip.Y = v[0]
			h = v[1] - v[0]
		}
		clear, err := env.clear(geo.NewBox(&strip, w, h), hub, nil, ignored)
		if !clear || err != nil {
			return err
		}
	}

	before := hub.Box
	routes := make(map[*layoutgraph.Edge][]*geo.Point, len(edges))
	oldWire := 0.
	for _, e := range edges {
		routes[e] = e.Points
		oldWire += shortcutLength(e.Points)
	}
	accepted := false
	defer func() {
		if !accepted {
			hub.Box = before
			for e, p := range routes {
				e.Points = p
			}
		}
	}()
	hub.TopLeft = hub.TopLeft.Copy()
	if xAxis {
		hub.TopLeft.X, hub.Width = from, span
	} else {
		hub.TopLeft.Y, hub.Height = from, span
	}
	if err := env.routeSiblingFan(hub, edges, t, true, 0); err != nil {
		return err
	}
	gained := [2]bool{}
	wire := 0.
	for _, e := range edges {
		p, q := fanEndpoint(e, hub)
		if fanFace(hub, p, q) == geo.NONE || len(routes[e]) == 2 && len(e.Points) != 2 {
			return nil
		}
		if len(routes[e]) > 2 && len(e.Points) == 2 {
			side := 0
			if t.face(hub.Adjacent(e), false, .5).Y > center {
				side = 1
			}
			gained[side] = true
		}
		wire += shortcutLength(e.Points)
	}
	if !gained[0] || !gained[1] || wire > oldWire {
		return nil
	}
	if s.prior == nil {
		s.prior = make(map[*layoutgraph.Node]geo.Box)
	}
	s.prior[hub] = before
	accepted = true
	return nil
}
