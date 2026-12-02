package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestBuildTunnelsRespectsDiamondCorners(t *testing.T) {
	ctx := context.Background()

	t.Run("off-center sloped wall overlap produces no tunnel", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		d := g.AddNode(layoutgraph.NewNode(1, 200, 90))
		d.SetShape(shape.DIAMOND_TYPE)
		d.TopLeft = geo.NewPoint(0, 0) // bottom corner at x=100

		// Overlaps diamond bbox [120..200] (80px >= 40px) on its sloped wall,
		// but misses the diamond's bottom corner x=100.
		r := g.AddNode(layoutgraph.NewNode(2, 120, 60))
		r.TopLeft = geo.NewPoint(120, 150)

		e := layoutgraph.NewEdge(d, r)
		d.Edges = append(d.Edges, e)
		r.Edges = append(r.Edges, e)
		g.AddEdge(e)

		guard, err := newOVGBuildGuard(ctx, defaultOVGBuildLimits())
		if err != nil {
			t.Fatalf("newOVGBuildGuard: %v", err)
		}
		tunnels, err := buildTunnelsBetween(g, d, r, guard)
		if err != nil {
			t.Fatalf("buildTunnelsBetween: %v", err)
		}
		if len(tunnels) != 0 {
			t.Fatalf("got %d sloped-wall tunnels, want 0", len(tunnels))
		}
	})

	t.Run("corner-aligned tunnel preserves diamond corner on OVG grid", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		d := g.AddNode(layoutgraph.NewNode(1, 128, 128))
		d.SetShape(shape.DIAMOND_TYPE)
		d.TopLeft = geo.NewPoint(100, 0) // bottom corner at (164, 128)

		cloud := g.AddNode(layoutgraph.NewNode(2, 320, 200))
		cloud.SetShape(shape.CLOUD_TYPE)
		cloud.TopLeft = geo.NewPoint(4, 220) // spans x=[4..324], covers x=164 without a regular cloud port at 164

		e := layoutgraph.NewEdge(d, cloud)
		d.Edges = append(d.Edges, e)
		cloud.Edges = append(cloud.Edges, e)
		g.AddEdge(e)

		ovg, err := buildOVGFromGraphWithLimits(ctx, g, nil, defaultOVGBuildLimits())
		if err != nil {
			t.Fatalf("buildOVGFromGraphWithLimits: %v", err)
		}
		cornerPt := geo.Point{X: 164, Y: 128}
		cornerNode := ovg.OccupiedPoints[cornerPt]
		if cornerNode == nil {
			t.Fatalf("missing diamond bottom corner OVG node at %v", cornerPt)
		}
		if cornerNode.IsTunnel {
			t.Fatalf("diamond regular corner %v was hijacked with IsTunnel=true", cornerPt)
		}
		cloudTunnelPt := geo.Point{X: 164, Y: 220}
		cloudTunnel := ovg.OccupiedPoints[cloudTunnelPt]
		if cloudTunnel == nil || !cloudTunnel.IsTunnel {
			t.Fatalf("expected tunnel entry on cloud face at %v, got %+v", cloudTunnelPt, cloudTunnel)
		}
	})

	t.Run("two diamonds emit no redundant tunnel", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		d1 := g.AddNode(layoutgraph.NewNode(1, 160, 90))
		d1.SetShape(shape.DIAMOND_TYPE)
		d1.TopLeft = geo.NewPoint(0, 0)
		d2 := g.AddNode(layoutgraph.NewNode(2, 160, 90))
		d2.SetShape(shape.DIAMOND_TYPE)
		d2.TopLeft = geo.NewPoint(0, 150)

		e := layoutgraph.NewEdge(d1, d2)
		d1.Edges = append(d1.Edges, e)
		d2.Edges = append(d2.Edges, e)
		g.AddEdge(e)

		guard, err := newOVGBuildGuard(ctx, defaultOVGBuildLimits())
		if err != nil {
			t.Fatalf("newOVGBuildGuard: %v", err)
		}
		tunnels, err := buildTunnelsBetween(g, d1, d2, guard)
		if err != nil {
			t.Fatalf("buildTunnelsBetween: %v", err)
		}
		if len(tunnels) != 0 {
			t.Fatalf("got %d diamond-to-diamond tunnels, want 0", len(tunnels))
		}
	})
}

func TestDiamondFanSourceCornerAndTargetReservation(t *testing.T) {
	// Symmetric 2-way vertical straddling fork with 2 upstream merges.
	g := layoutgraph.NewGraph()
	inL := g.AddNode(layoutgraph.NewNode(1, 100, 50))
	inL.TopLeft = geo.NewPoint(0, 0)
	inR := g.AddNode(layoutgraph.NewNode(2, 100, 50))
	inR.TopLeft = geo.NewPoint(200, 0)

	d := g.AddNode(layoutgraph.NewNode(3, 180, 90))
	d.SetShape(shape.DIAMOND_TYPE)
	d.TopLeft = geo.NewPoint(60, 120) // center X=150

	outL := g.AddNode(layoutgraph.NewNode(4, 100, 50))
	outL.TopLeft = geo.NewPoint(0, 280) // center X=50 < 150
	outR := g.AddNode(layoutgraph.NewNode(5, 100, 50))
	outR.TopLeft = geo.NewPoint(200, 280) // center X=250 > 150

	for _, pair := range [][2]*layoutgraph.Node{{inL, d}, {inR, d}, {d, outL}, {d, outR}} {
		e := layoutgraph.NewEdge(pair[0], pair[1])
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		pair[0].Edges = append(pair[0].Edges, e)
		pair[1].Edges = append(pair[1].Edges, e)
		g.AddEdge(e)
	}

	if got, ok := diamondFanSourceCorner(d, outL); !ok || got != geo.Left {
		t.Fatalf("left branch corner = (%v, %v), want (Left, true)", got, ok)
	}
	if got, ok := diamondFanSourceCorner(d, outR); !ok || got != geo.Right {
		t.Fatalf("right branch corner = (%v, %v), want (Right, true)", got, ok)
	}

	reserved, sharedEntry := diamondTargetEntryPreferences(inL, d)
	if !reserved[1] || !reserved[3] || reserved[0] || reserved[2] {
		t.Fatalf("reserved corners = %v, want only Left(1) and Right(3)", reserved)
	}
	if sharedEntry != geo.Top {
		t.Fatalf("sharedEntry = %v, want Top", sharedEntry)
	}

	// Spine + side branch (outL centered directly under d): should NOT force Left/Right.
	outL.TopLeft = geo.NewPoint(100, 280) // center X=150 == d.Center.X
	if _, ok := diamondFanSourceCorner(d, outL); ok {
		t.Fatalf("expected spine-aligned child not to trigger straddling Left/Right override")
	}
}
