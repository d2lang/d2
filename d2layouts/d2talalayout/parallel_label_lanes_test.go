package d2talalayout_test

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func connectionLabelBox(c d2target.Connection) (geo.Box, bool) {
	if c.Label == "" || c.LabelPosition == "" || len(c.Route) < 2 {
		return geo.Box{}, false
	}
	pos := label.FromString(c.LabelPosition)
	if pos == label.Unset {
		return geo.Box{}, false
	}
	tl, _ := pos.GetPointOnRoute(geo.Route(c.Route), float64(max(c.StrokeWidth, 2)), c.LabelPercentage, float64(c.LabelWidth), float64(c.LabelHeight))
	if tl == nil {
		return geo.Box{}, false
	}
	return geo.Box{TopLeft: tl, Width: float64(c.LabelWidth), Height: float64(c.LabelHeight)}, true
}

func assertZeroBundleLabelOverlaps(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	boxes := make([]geo.Box, len(d.Connections))
	hasBox := make([]bool, len(d.Connections))
	for i, c := range d.Connections {
		boxes[i], hasBox[i] = connectionLabelBox(c)
	}
	for i, ci := range d.Connections {
		if !hasBox[i] {
			continue
		}
		bi := boxes[i]
		for j := i + 1; j < len(d.Connections); j++ {
			if hasBox[j] && bi.Overlaps(boxes[j]) {
				t.Fatalf("edge labels %q and %q overlap: %+v vs %+v", ci.Label, d.Connections[j].Label, bi, boxes[j])
			}
		}
		for j, cj := range d.Connections {
			if i == j {
				continue
			}
			for s := 1; s < len(cj.Route); s++ {
				p0, p1 := cj.Route[s-1], cj.Route[s]
				minX, maxX := min(p0.X, p1.X), max(p0.X, p1.X)
				minY, maxY := min(p0.Y, p1.Y), max(p0.Y, p1.Y)
				if maxX > bi.TopLeft.X && minX < bi.TopLeft.X+bi.Width &&
					maxY > bi.TopLeft.Y && minY < bi.TopLeft.Y+bi.Height {
					t.Fatalf("edge label %q overlaps unrelated edge %q segment (%v -> %v)", ci.Label, cj.Label, p0, p1)
				}
			}
		}
	}
}

func TestParallelLabeledVerticalLanes(t *testing.T) {
	t.Run("oauth_5_and_3_bundles", func(t *testing.T) {
		source := `
direction: down
client: Client App
server: Auth Server
db: Token Store {shape: cylinder}

client -> server: 1. POST /authorize
server -> client: 2. 302 auth_code
client -> server: 3. POST /token
server -> client: 4. 200 access_token
client -> server: 5. POST /refresh
server -> db: save token
server -> db: revoke old token
db -> server: token record
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		assertZeroBundleLabelOverlaps(t, d)
		if x := fanRouteCrossings(d.Connections); x != 0 {
			t.Fatalf("expected 0 route crossings, got %d", x)
		}
		shapes := shapeMap(d)
		for _, id := range []string{"client", "server"} {
			if s := shapes[id]; s.Width > 260 || s.Height > 80 {
				t.Fatalf("%s: expected compact box (~240x66), got %dx%d", id, s.Width, s.Height)
			}
		}
		// Bottom 3-edge bundle (server <-> db) should stay completely straight (0 bends),
		// and top 5-edge bundle should keep 3 interior wires straight with 2 outer brackets.
		topStraight, topBracket, botStraight := 0, 0, 0
		for _, c := range d.Connections {
			if (c.Src == "client" && c.Dst == "server") || (c.Src == "server" && c.Dst == "client") {
				if len(c.Route) == 2 {
					topStraight++
				} else {
					topBracket++
				}
			} else {
				if len(c.Route) == 2 {
					botStraight++
				}
			}
		}
		if botStraight != 3 {
			t.Fatalf("expected all 3 server<->db edges straight, got %d straight", botStraight)
		}
		if topStraight != 3 || topBracket != 2 {
			t.Fatalf("expected 3 straight interior + 2 bracketed outer edges on client<->server, got %d straight, %d bracketed", topStraight, topBracket)
		}
	})

	t.Run("fixed_width_nested_brackets", func(t *testing.T) {
		source := `
direction: down
a: Client App {width: 160}
b: Auth Server {width: 160}
a -> b: 1. POST /authorize
b -> a: 2. 302 auth_code
a -> b: 3. POST /token
b -> a: 4. 200 access_token
a -> b: 5. POST /refresh
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		assertZeroBundleLabelOverlaps(t, d)
		if x := fanRouteCrossings(d.Connections); x != 0 {
			t.Fatalf("expected 0 route crossings, got %d", x)
		}
		shapes := shapeMap(d)
		for _, id := range []string{"a", "b"} {
			if s := shapes[id]; s.Width != 160 {
				t.Fatalf("%s: fixed width 160 was altered to %d", id, s.Width)
			}
		}
	})

	t.Run("curved_shapes_cylinders_and_circles", func(t *testing.T) {
		for _, shapeType := range []string{"cylinder", "circle"} {
			t.Run(shapeType, func(t *testing.T) {
				source := "direction: down\n" +
					"a: Primary {shape: " + shapeType + "}\n" +
					"b: Replica {shape: " + shapeType + "}\n" +
					"a -> b: 1. WAL stream\n" +
					"b -> a: 2. LSN feedback\n" +
					"a -> b: 3. snapshot chunk\n" +
					"b -> a: 4. verify checksum\n" +
					"a -> b: 5. commit barrier\n"
				d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
				assertZeroBundleLabelOverlaps(t, d)
				if x := fanRouteCrossings(d.Connections); x != 0 {
					t.Fatalf("%s: expected 0 route crossings, got %d", shapeType, x)
				}
			})
		}
	})

	t.Run("container_refits_around_fanned_labels", func(t *testing.T) {
		source := `
direction: down
browser: Browser
auth: Auth Boundary {
  direction: down
  client: Client App
  server: Auth Server
  client -> server: 1. POST /authorize
  server -> client: 2. 302 auth_code
  client -> server: 3. POST /token
  server -> client: 4. 200 access_token
  client -> server: 5. POST /refresh
}
db: Token Store {shape: cylinder}
browser -> auth.client: login click
auth.server -> db: persist
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		assertZeroBundleLabelOverlaps(t, d)
		auth := shapeMap(d)["auth"]
		for _, c := range d.Connections {
			if !strings.HasPrefix(c.Src, "auth.") || !strings.HasPrefix(c.Dst, "auth.") {
				continue
			}
			box, ok := connectionLabelBox(c)
			if !ok {
				continue
			}
			if box.TopLeft.X < float64(auth.Pos.X) || box.TopLeft.X+box.Width > float64(auth.Pos.X+auth.Width) ||
				box.TopLeft.Y < float64(auth.Pos.Y) || box.TopLeft.Y+box.Height > float64(auth.Pos.Y+auth.Height) {
				t.Fatalf("internal label %q (%+v) spilled outside refitted container auth (%d,%d %dx%d)",
					c.Label, box, auth.Pos.X, auth.Pos.Y, auth.Width, auth.Height)
			}
		}
	})

	t.Run("direction_up_unidir", func(t *testing.T) {
		source := `
direction: up
a: Worker
b: Coordinator
a -> b: 1. register worker
a -> b: 2. request shard
a -> b: 3. report progress
a -> b: 4. send heartbeat
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		assertZeroBundleLabelOverlaps(t, d)
		if x := fanRouteCrossings(d.Connections); x != 0 {
			t.Fatalf("expected 0 route crossings, got %d", x)
		}
	})

	t.Run("unlabeled_and_two_edge_controls_stay_straight", func(t *testing.T) {
		unlabeled := "direction: down\na: Client\nb: Server\n" + strings.Repeat("a -> b\n", 5)
		d := compileRoutingDiagram(t, testLogCtx(t), unlabeled, 1, nil)
		for _, c := range d.Connections {
			if len(c.Route) != 2 || math.Abs(c.Route[0].X-c.Route[1].X) > 0.5 {
				t.Fatalf("unlabeled parallel bundle should remain straight vertical, got route=%v", c.Route)
			}
		}

		twoLabeled := "direction: down\na: Client\nb: Server\na -> b: request\nb -> a: response\n"
		d2 := compileRoutingDiagram(t, testLogCtx(t), twoLabeled, 1, nil)
		assertZeroBundleLabelOverlaps(t, d2)
		for _, c := range d2.Connections {
			if len(c.Route) != 2 {
				t.Fatalf("2-edge labeled bundle should remain straight, got route=%v", c.Route)
			}
		}
	})

	t.Run("self_contained_sibling_containers_widen_and_shift", func(t *testing.T) {
		source := `
one: {
  direction: down
  a -> b: labeled edge should go on outside
  a -> b
  a -> b
}
two: {
  direction: down
  a -> b: labeled edge should go on outside
  a -> b: another
  a -> b
  a -> b
}
three: {
  direction: down
  a -> b: labeled edge should go on outside
  a -> b: another
  a -> b: yet another
  a -> b
  a -> b
}
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		assertZeroBundleLabelOverlaps(t, d)
		shapes := shapeMap(d)
		for _, pair := range [][2]string{{"one", "two"}, {"two", "three"}, {"one", "three"}} {
			s1, s2 := shapes[pair[0]], shapes[pair[1]]
			b1 := geo.Box{TopLeft: geo.NewPoint(float64(s1.Pos.X), float64(s1.Pos.Y)), Width: float64(s1.Width), Height: float64(s1.Height)}
			b2 := geo.Box{TopLeft: geo.NewPoint(float64(s2.Pos.X), float64(s2.Pos.Y)), Width: float64(s2.Width), Height: float64(s2.Height)}
			if b1.Overlaps(b2) {
				t.Fatalf("sibling containers %s (%+v) and %s (%+v) overlap after horizontal widening", pair[0], b1, pair[1], b2)
			}
		}
	})

	t.Run("aspect_ratio_1_container_preserves_square_dimensions", func(t *testing.T) {
		source := `
box: {
  shape: square
  direction: down
  a -> b: first long edge label
  a -> b: second long edge label
  a -> b: third long edge label
  a -> b: fourth long edge label
}
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		box := shapeMap(d)["box"]
		if box.Width != box.Height {
			t.Fatalf("square container distorted by parallel lane refit: %dx%d", box.Width, box.Height)
		}
	})
}
