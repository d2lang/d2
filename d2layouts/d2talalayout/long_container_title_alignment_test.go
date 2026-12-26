package d2talalayout

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAndLayoutContainerTitleTest(t *testing.T, dsl string) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("container_title_align.d2", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := DefaultLayout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	return g
}

func isSideOutsidePosition(posStr *string) bool {
	if posStr == nil {
		return false
	}
	switch label.FromString(*posStr) {
	case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom,
		label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
		return true
	default:
		return false
	}
}

func TestLongContainerTitleStackAlignment(t *testing.T) {
	t.Parallel()

	const dsl = `
c1: "Production Multi-Region Kubernetes Ingestion & Validation Cluster (us-east-1)" {
  a: Ingress; b: Validator; a -> b
}
c2: "High-Throughput Distributed Stream Processing & Feature Extraction Engine" {
  c: Flink Job; d: State Store; c -> d
}
c3: "Enterprise Analytical Warehouse & Real-Time OLAP Query Serving Tier" {
  e: ClickHouse; f: BI Proxy; e -> f
}
c1.b -> c2.c: Kafka Events
c2.d -> c3.e: Parquet Batches
`
	g := compileAndLayoutContainerTitleTest(t, dsl)

	objs := make(map[string]*d2graph.Object, len(g.Objects))
	for _, o := range g.Objects {
		objs[o.AbsID()] = o
	}

	c1, c2, c3 := objs["c1"], objs["c2"], objs["c3"]
	for _, c := range []*d2graph.Object{c1, c2, c3} {
		if c == nil || c.TopLeft == nil {
			t.Fatalf("missing container in layout")
		}
		if isSideOutsidePosition(c.LabelPosition) {
			t.Fatalf("container %s title escaped to side-outside position %q", c.AbsID(), *c.LabelPosition)
		}
	}

	// Stacked label-widened containers should share a centered vertical spine.
	center1 := c1.TopLeft.X + c1.Width/2
	center2 := c2.TopLeft.X + c2.Width/2
	center3 := c3.TopLeft.X + c3.Width/2
	if math.Abs(center1-center2) > 2 || math.Abs(center2-center3) > 2 {
		t.Fatalf("stacked containers are misaligned: centers=(%.1f, %.1f, %.1f), topLeftX=(%.1f, %.1f, %.1f)",
			center1, center2, center3, c1.TopLeft.X, c2.TopLeft.X, c3.TopLeft.X)
	}

	// Children inside each label-widened container should be horizontally centered.
	for _, pair := range [][3]string{
		{"c1", "c1.a", "c1.b"},
		{"c2", "c2.c", "c2.d"},
		{"c3", "c3.e", "c3.f"},
	} {
		parent := objs[pair[0]]
		n1, n2 := objs[pair[1]], objs[pair[2]]
		minX := math.Min(n1.TopLeft.X, n2.TopLeft.X)
		maxX := math.Max(n1.TopLeft.X+n1.Width, n2.TopLeft.X+n2.Width)
		leftMargin := minX - parent.TopLeft.X
		rightMargin := (parent.TopLeft.X + parent.Width) - maxX
		if math.Abs(leftMargin-rightMargin) > 2 {
			t.Fatalf("container %s children not horizontally centered: leftMargin=%.1f rightMargin=%.1f",
				pair[0], leftMargin, rightMargin)
		}
	}

	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatalf("quality.Inspect failed: %v", err)
	}
	if metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.Crossings != 0 {
		t.Fatalf("unexpected defects: overlaps=%d obstructions=%d crossings=%.1f",
			metrics.NodeOverlaps, metrics.RouteObstructions, metrics.Crossings)
	}
}

func TestNarrowContainerWithWideTitleDoesNotSideEscape(t *testing.T) {
	t.Parallel()

	const dsl = `
direction: down
brief: "Idea / brief" { shape: page }
engine: "CONTENT ENGINE" {
  direction: down
  s1: "1 · Ideation"
  s2: "2 · Brief"
  s3: "3 · Scripting"
  s4: "4 · Visuals"
  s1 -> s2 -> s3 -> s4
}
approve: "Approve?"
publish: "Publish"
brief -> engine.s1
engine.s4 -> approve
approve -> engine.s3: revise
approve -> publish: yes
`
	g := compileAndLayoutContainerTitleTest(t, dsl)
	for _, o := range g.Objects {
		if o.AbsID() == "engine" {
			if isSideOutsidePosition(o.LabelPosition) {
				t.Fatalf("engine container title escaped to side-outside position %q", *o.LabelPosition)
			}
			return
		}
	}
	t.Fatalf("engine container not found")
}

func TestExplicitSideOutsideContainerTitleHonored(t *testing.T) {
	t.Parallel()

	const dsl = `
c1: "Explicit Outside Left Title For Wide Container" {
  label.near: outside-left-center
  a: Ingress; b: Validator; a -> b
}
`
	g := compileAndLayoutContainerTitleTest(t, dsl)
	for _, o := range g.Objects {
		if o.AbsID() == "c1" {
			if o.LabelPosition == nil || label.FromString(*o.LabelPosition) != label.OutsideLeftMiddle {
				got := "<nil>"
				if o.LabelPosition != nil {
					got = *o.LabelPosition
				}
				t.Fatalf("expected explicit OutsideLeftMiddle label position to be preserved, got %q", got)
			}
			return
		}
	}
	t.Fatalf("c1 container not found")
}

// The straight connection hits the center of the heading. A wide child
// leaves an open part of its top edge reachable directly from the side of
// the client. Retain that one-elbow solution with either declaration order.
func TestContainerTitleSideApproach(t *testing.T) {
	const frames = `api: Billing {
  label.near: top-center
  payment: Payment processing
}
`
	for _, tc := range []struct{ direction, connection string }{
		{"down", "Client -> api.payment"},
		{"down", "api.payment <- Client"},
		{"up", "Client <- api.payment"},
		{"down", "Client -- api.payment"},
		{"down", "Client <-> api.payment"},
		{"down", "Client -> api.payment\n*.style.border-radius: 12\napi.payment.shape: page"},
	} {
		edge := tc.connection
		g := compileAndLayoutContainerTitleTest(t, "direction: "+tc.direction+"\n"+frames+edge)
		e := g.Edges[0]
		route := e.Route
		client, payment := e.Src, e.Dst
		if client.Parent != g.Root {
			client, payment = payment, client
			route = slices.Clone(route)
			slices.Reverse(route)
		}
		frame := payment.Parent
		if frame.LabelPosition == nil || label.FromString(*frame.LabelPosition) != label.InsideTopCenter {
			t.Fatalf("%s: moved pinned heading", edge)
		}
		if len(route) != 3 || route[0].Y != route[1].Y || route[1].X != route[2].X {
			t.Fatalf("%s: expected one bend from the client side, got %v", edge, route)
		}
		if x := route[0].X; x != client.TopLeft.X && x != client.TopLeft.X+client.Width {
			t.Fatalf("%s: client endpoint is off the side", edge)
		}
		x := frame.GetLabelTopLeft().X
		if route[1].X >= x && route[1].X <= x+float64(frame.LabelDimensions.Width) {
			t.Fatalf("%s: route crosses heading", edge)
		}
	}
}
