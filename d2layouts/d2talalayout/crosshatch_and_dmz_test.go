package d2talalayout_test

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestCrosshatchPeerClustersStayOnOneSide(t *testing.T) {
	const source = `x -> a.b
x -> a.c
x -> a.d

y -> a.b
y -> a.c
y -> a.d

z -> a.b
z -> a.c
z -> a.d

a: {
  b
  c
  d
}
`
	d := compileDefaultMode(t, source)
	shapes := shapeMap(d)

	box, ok := shapes["a"]
	if !ok {
		t.Fatalf("missing container shape a")
	}
	peers := make([]d2target.Shape, 0, 3)
	for _, id := range []string{"x", "y", "z"} {
		s, ok := shapes[id]
		if !ok {
			t.Fatalf("missing peer shape %s", id)
		}
		peers = append(peers, s)
	}

	allAbove := true
	allBelow := true
	allLeft := true
	allRight := true
	for _, s := range peers {
		if s.Pos.Y+s.Height > box.Pos.Y {
			allAbove = false
		}
		if s.Pos.Y < box.Pos.Y+box.Height {
			allBelow = false
		}
		if s.Pos.X+s.Width > box.Pos.X {
			allLeft = false
		}
		if s.Pos.X < box.Pos.X+box.Width {
			allRight = false
		}
	}
	if !allAbove && !allBelow && !allLeft && !allRight {
		t.Fatalf("expected x, y, z all on the same side of container a (%+v); got x=%+v y=%+v z=%+v",
			box.Pos, peers[0].Pos, peers[1].Pos, peers[2].Pos)
	}

	// Verify peers form a single aligned row (when above/below) or column (when left/right).
	if allAbove || allBelow {
		refY := float64(peers[0].Pos.Y) + float64(peers[0].Height)/2
		for _, s := range peers[1:] {
			cy := float64(s.Pos.Y) + float64(s.Height)/2
			if math.Abs(cy-refY) > 2 {
				t.Fatalf("peers not aligned in one row: %s centerY=%.1f vs ref=%.1f", s.ID, cy, refY)
			}
		}
	} else {
		refX := float64(peers[0].Pos.X) + float64(peers[0].Width)/2
		for _, s := range peers[1:] {
			cx := float64(s.Pos.X) + float64(s.Width)/2
			if math.Abs(cx-refX) > 2 {
				t.Fatalf("peers not aligned in one column: %s centerX=%.1f vs ref=%.1f", s.ID, cx, refX)
			}
		}
	}

	if len(d.Connections) != 9 {
		t.Fatalf("expected 9 crosshatch connections, got %d", len(d.Connections))
	}
	for _, c := range d.Connections {
		if len(c.Route) != 2 {
			t.Fatalf("connection %s expected 2-point straight crosshatch route, got %d points: %v", c.ID, len(c.Route), c.Route)
		}
	}
}

func TestCrosshatchDirectedParentWithUndirectedContainer(t *testing.T) {
	// Mixed directed root + undirected container exercises selective cluster
	// clearing during directed candidate refinement and verifies surviving
	// clusters retain no dangling peer-vessel references during Clone.
	const source = `direction: down
x -> a.b
x -> a.c
x -> a.d

y -> a.b
y -> a.c
y -> a.d

z -> a.b
z -> a.c
z -> a.d

a: {
  b
  c
  d
}
`
	d := compileDefaultMode(t, source)
	shapes := shapeMap(d)
	box, ok := shapes["a"]
	if !ok {
		t.Fatalf("missing container shape a")
	}
	for _, id := range []string{"x", "y", "z"} {
		s, ok := shapes[id]
		if !ok {
			t.Fatalf("missing peer shape %s", id)
		}
		if s.Pos.Y+s.Height > box.Pos.Y {
			t.Fatalf("expected %s strictly above container a under direction: down; %s=%+v a=%+v", id, id, s.Pos, box.Pos)
		}
	}
	if len(d.Connections) != 9 {
		t.Fatalf("expected 9 connections, got %d", len(d.Connections))
	}
}

func TestDMZMixedContainerStaysOrthogonal(t *testing.T) {
	const source = `Pluxee: {
  label: "Pluxee Spl"
  style.3d: true
}
Entrust: { style.3d: true }
Genesys: { style.3d: true }

ReverseProxy: {
  label: "80.81 - DMZ"
  style.3d: true
  RP: { label: "Reverse Proxy" }
  Forwarder: { label: "Forwarder" }
}
GTWServer: {
  label: "70.82 - GTW Server"
  label.near: top-left
  style.3d: true
  nginx: { label: "nginx (Reverse Proxy)" }
  GTW1: { label: "GTW1" }
  GTW2: { label: "..." }
  GTW6: { label: "GTW6" }

  nginx -> GTW1: Round-robin { style.stroke-dash: 3 }
  nginx -> GTW2: Round-robin { style.stroke-dash: 3 }
  nginx -> GTW6: Round-robin { style.stroke-dash: 3 }
}
GtwDb: {
  label: "60.234 - Gtw Db"
  label.near: top-left
  shape: cylinder
}
PsDb: {
  label: "60.130 - Ps Db"
  label.near: top-left
  shape: cylinder
}
Squid1: {
  label: "80.65 - Squid2"
  label.near: top-left
  style.3d: true
}
Squid2: {
  label: "80.65 - Squid1"
  label.near: top-left
  style.3d: true
}

ReverseProxy -> GTWServer.nginx
Pluxee -> ReverseProxy
Entrust -> ReverseProxy
Genesys -> ReverseProxy
GTWServer.GTW1 -> GtwDb
GTWServer.GTW2 -> GtwDb
GTWServer.GTW6 -> GtwDb
GTWServer.GTW1 -> PsDb
GTWServer.GTW2 -> PsDb
GTWServer.GTW6 -> PsDb
GTWServer.GTW6 -> Squid1: Round-robin - HA { style.stroke-dash: 3 }
GTWServer.GTW6 -> Squid2: Round-robin - HA { style.stroke-dash: 3 }
Squid1 -> Pluxee: Injection
Squid2 -> Pluxee: Injection
`
	d := compileDefaultMode(t, source)
	checked := 0
	for _, c := range d.Connections {
		if !strings.HasPrefix(c.Src, "GTWServer.GTW") {
			continue
		}
		if c.Dst != "GtwDb" && c.Dst != "PsDb" {
			continue
		}
		checked++
		if len(c.Route) < 2 {
			t.Fatalf("connection %s has empty route", c.ID)
		}
		for i := 1; i < len(c.Route); i++ {
			a, b := c.Route[i-1], c.Route[i]
			if math.Abs(a.X-b.X) > 0.5 && math.Abs(a.Y-b.Y) > 0.5 {
				t.Fatalf("connection %s (%s -> %s) has diagonal segment %d (%v -> %v) crossing mixed container boundary",
					c.ID, c.Src, c.Dst, i-1, a, b)
			}
		}
	}
	if checked != 6 {
		t.Fatalf("expected to check 6 GTW -> DB connections, checked %d", checked)
	}
}
