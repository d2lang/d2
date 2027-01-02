package d2talalayout_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/internal/testlog"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func testLogCtx(t *testing.T) context.Context {
	t.Helper()
	return log.With(t.Context(), testlog.New(t))
}

func shapeCenter(s d2target.Shape) (float64, float64) {
	return float64(s.Pos.X) + float64(s.Width)/2, float64(s.Pos.Y) + float64(s.Height)/2
}

func shapeMap(d *d2target.Diagram) map[string]d2target.Shape {
	m := make(map[string]d2target.Shape, len(d.Shapes))
	for _, s := range d.Shapes {
		m[s.ID] = s
	}
	return m
}

// TestDirectedScopesHonorAllFourOrientations verifies that flat directed DAGs
// cleanly follow down, up, right, and left directions without diagonal fallbacks.
func TestDirectedScopesHonorAllFourOrientations(t *testing.T) {
	const body = `
user -> lb: HTTPS request
lb -> app1: round robin
lb -> app2: round robin
app1 -> cache: GET session
app2 -> cache: GET session
app1 -> db: SELECT orders
app2 -> db: SELECT orders
app1 -> queue: publish event
app2 -> queue: publish event
queue -> worker: consume
worker -> db: UPDATE status
worker -> mail: send receipt
`
	for _, dir := range []string{"down", "up", "right", "left"} {
		t.Run(dir, func(t *testing.T) {
			d := compileRoutingDiagram(t, testLogCtx(t), "direction: "+dir+"\n"+body, 1, nil)
			shapes := shapeMap(d)
			for _, c := range d.Connections {
				a, b := shapes[c.Src], shapes[c.Dst]
				ax, ay := shapeCenter(a)
				bx, by := shapeCenter(b)
				switch dir {
				case "down":
					if by <= ay {
						t.Fatalf("%s: %s -> %s not downward (%.0f -> %.0f)", dir, c.Src, c.Dst, ay, by)
					}
				case "up":
					if by >= ay {
						t.Fatalf("%s: %s -> %s not upward (%.0f -> %.0f)", dir, c.Src, c.Dst, ay, by)
					}
				case "right":
					if bx <= ax {
						t.Fatalf("%s: %s -> %s not rightward (%.0f -> %.0f)", dir, c.Src, c.Dst, ax, bx)
					}
				case "left":
					if bx >= ax {
						t.Fatalf("%s: %s -> %s not leftward (%.0f -> %.0f)", dir, c.Src, c.Dst, ax, bx)
					}
				}
				for i := 1; i < len(c.Route); i++ {
					p, q := c.Route[i-1], c.Route[i]
					if p.X != q.X && p.Y != q.Y {
						t.Fatalf("%s: %s has diagonal segment %v -> %v", dir, c.ID, p, q)
					}
				}
			}
		})
	}
}

// TestDirectedScopeDoesNotBleedIntoInnerContainer verifies that an explicit
// direction on the root scope does not force an inner container without its own
// direction into that orientation, while an inner container with its own
// explicit direction is respected independently.
func TestDirectedScopeDoesNotBleedIntoInnerContainer(t *testing.T) {
	source := `
direction: down
start -> pipeline.a
pipeline: {
  direction: right
  a -> b -> c -> d
}
pipeline.d -> end
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	_, startY := shapeCenter(shapes["start"])
	_, pipeY := shapeCenter(shapes["pipeline"])
	_, endY := shapeCenter(shapes["end"])
	if !(startY < pipeY && pipeY < endY) {
		t.Fatalf("outer direction: down violated: start=%.0f pipeline=%.0f end=%.0f", startY, pipeY, endY)
	}
	prevX := -1e9
	for _, id := range []string{"pipeline.a", "pipeline.b", "pipeline.c", "pipeline.d"} {
		x, _ := shapeCenter(shapes[id])
		if x <= prevX {
			t.Fatalf("inner direction: right violated at %s (x=%.0f <= prev=%.0f)", id, x, prevX)
		}
		prevX = x
	}

	// Inner container WITHOUT explicit direction must not be forced into root's
	// direction when its natural independent layout differs.
	noBleed := `
direction: down
stage1: {
  a1 -> a2
}
stage2: {
  b1 -> b2
  b1 -> b3
}
stage1.a2 -> stage2.b1
`
	d2 := compileRoutingDiagram(t, testLogCtx(t), noBleed, 1, nil)
	s2 := shapeMap(d2)
	_, s1y := shapeCenter(s2["stage1"])
	_, s2y := shapeCenter(s2["stage2"])
	if s2y <= s1y {
		t.Fatalf("outer direction: down violated: stage1=%.0f stage2=%.0f", s1y, s2y)
	}
	// stage1 has no explicit direction, so a1 -> a2 retains its natural horizontal layout rather than bleeding down.
	a1x, a1y := shapeCenter(s2["stage1.a1"])
	a2x, a2y := shapeCenter(s2["stage1.a2"])
	if a2x <= a1x || a2y != a1y {
		t.Fatalf("direction: down bled into stage1: a1=(%.0f,%.0f) a2=(%.0f,%.0f)", a1x, a1y, a2x, a2y)
	}
}

// TestDirectedPortBankDataPipelineZeroCrossings verifies that edge-less
// port-bank containers align transversely to eliminate cross-container crossings
// while respecting the outer flow direction.
func TestDirectedPortBankDataPipelineZeroCrossings(t *testing.T) {
	source := `
direction: right
sources: { mysql; postgres; kafka; s3logs; api }
ingest: Ingestion { cdc; batch; stream }
lake: Data Lake { shape: cylinder }
warehouse: Warehouse { shape: cylinder }
bi: { tableau; looker }
ml: { training; serving }
sources.mysql -> ingest.cdc
sources.postgres -> ingest.cdc
sources.kafka -> ingest.stream
sources.s3logs -> ingest.batch
sources.api -> ingest.batch
ingest.cdc -> lake
ingest.batch -> lake
ingest.stream -> lake
ingest.stream -> warehouse
lake -> warehouse: ETL
warehouse -> bi.tableau
warehouse -> bi.looker
lake -> ml.training
ml.training -> ml.serving
warehouse -> ml.training
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	for _, pair := range [][2]string{
		{"sources", "ingest"},
		{"ingest", "lake"},
		{"lake", "warehouse"},
		{"warehouse", "bi"},
		{"warehouse", "ml"},
	} {
		ax, _ := shapeCenter(shapes[pair[0]])
		bx, _ := shapeCenter(shapes[pair[1]])
		if bx <= ax {
			t.Fatalf("%s -> %s not rightward (%.0f -> %.0f)", pair[0], pair[1], ax, bx)
		}
	}
	crossings := 0
	for _, hits := range d2target.ConnectionCrossings(d.Connections, shapes, false, nil) {
		crossings += len(hits)
	}
	if crossings != 0 {
		t.Fatalf("expected 0 crossings on port-bank data pipeline, got %d", crossings/2)
	}
}

// TestDirectedScopeGuardrailAvoidsSevereCrossingExplosion verifies that an
// explicit direction is not forced onto a dense bipartite graph when doing so
// would turn a 0-crossing planar drawing into a tangled crossing explosion.
func TestDirectedScopeGuardrailAvoidsSevereCrossingExplosion(t *testing.T) {
	source := `
direction: right
s0 -> gateway; s0 -> auth
s1 -> gateway; s1 -> auth
s2 -> gateway; s2 -> auth
s3 -> gateway; s3 -> auth
s4 -> gateway; s4 -> auth
s5 -> gateway; s5 -> auth
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	crossings := 0
	for _, hits := range d2target.ConnectionCrossings(d.Connections, shapes, false, nil) {
		crossings += len(hits)
	}
	if crossings != 0 {
		t.Fatalf("ugliness guardrail should preserve 0-crossing bipartite layout, got %d crossings", crossings/2)
	}
}

// TestDirectedScopeCyclesMinimizeBackEdges verifies that pure cyclic graphs use
// authoring-order entry for simple cycles and minimum-FAS ordering for denser
// strongly connected components.
func TestDirectedScopeCyclesMinimizeBackEdges(t *testing.T) {
	cycle := `
direction: right
Plan -> Code -> Build -> Test -> Deploy -> Monitor -> Plan
`
	d := compileRoutingDiagram(t, testLogCtx(t), cycle, 1, nil)
	shapes := shapeMap(d)
	order := []string{"Plan", "Code", "Build", "Test", "Deploy", "Monitor"}
	for i := 0; i+1 < len(order); i++ {
		ax, _ := shapeCenter(shapes[order[i]])
		bx, _ := shapeCenter(shapes[order[i+1]])
		if bx <= ax {
			t.Fatalf("cycle step %s -> %s not rightward (%.0f -> %.0f)", order[i], order[i+1], ax, bx)
		}
	}

	scc := `
direction: down
a -> b -> c -> a
c -> d -> e -> c
e -> f -> a
b -> e
d -> b
`
	d2 := compileRoutingDiagram(t, testLogCtx(t), scc, 1, nil)
	s2 := shapeMap(d2)
	forward := 0
	for _, c := range d2.Connections {
		_, ay := shapeCenter(s2[c.Src])
		_, by := shapeCenter(s2[c.Dst])
		if by > ay {
			forward++
		}
	}
	if forward < 8 {
		t.Fatalf("dense SCC downward edges = %d/10, want at least 8", forward)
	}
}

// TestDirectedScopesDeterministicAndCancelSafe verifies repeated runs produce
// identical geometry and pre-canceled contexts fail cleanly without partial mutation.
func TestDirectedScopesDeterministicAndCancelSafe(t *testing.T) {
	source := `
direction: down
a -> b -> c -> d -> e
a -> c
b -> d
c -> e
`
	d1 := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	d2 := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	s1, s2 := shapeMap(d1), shapeMap(d2)
	for id, a := range s1 {
		b := s2[id]
		if a.Pos.X != b.Pos.X || a.Pos.Y != b.Pos.Y || a.Width != b.Width || a.Height != b.Height {
			t.Fatalf("nondeterministic placement for %s: %+v vs %+v", id, a, b)
		}
	}

	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d2talalayout.Layout(ctx, g, nil); err == nil {
		t.Fatal("expected canceled context error")
	}
}

// TestDirectedHighFanStretchesForwardFace verifies that high-fanout/fanin
// rectangular hubs in directed scopes shed uniform square bloat, stretch along
// the transverse axis (width in down/up, height in right/left) to accommodate
// all ports cleanly on the facing side, and route with zero crossings.
func TestDirectedHighFanStretchesForwardFace(t *testing.T) {
	for _, dir := range []string{"down", "up", "right", "left"} {
		t.Run(dir, func(t *testing.T) {
			var b strings.Builder
			fmt.Fprintf(&b, "direction: %s\n", dir)
			for i := 0; i < 12; i++ {
				fmt.Fprintf(&b, "src -> w%d -> sink\n", i)
			}
			d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
			shapes := shapeMap(d)
			src, sink := shapes["src"], shapes["sink"]
			horizontal := dir == "right" || dir == "left"
			for _, s := range []d2target.Shape{src, sink} {
				if s.FontSize != 16 {
					t.Errorf("%s font size = %d, want natural 16", s.ID, s.FontSize)
				}
				if horizontal {
					if s.Height < 300 || s.Width > 110 {
						t.Errorf("%s size = %dx%d in %s flow, want tall narrow bar", s.ID, s.Width, s.Height, dir)
					}
				} else {
					if s.Width < 300 || s.Height > 75 {
						t.Errorf("%s size = %dx%d in %s flow, want wide sleek bar", s.ID, s.Width, s.Height, dir)
					}
				}
			}
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Errorf("12-way fan crossings = %d, want 0", x)
			}
			srcPorts := make(map[int]bool)
			sinkPorts := make(map[int]bool)
			for _, c := range d.Connections {
				if len(c.Route) < 2 {
					t.Fatalf("short route on %s", c.ID)
				}
				if c.Src == "src" {
					p := c.Route[0]
					switch dir {
					case "down":
						if math.Abs(p.Y-float64(src.Pos.Y+src.Height)) > 2 {
							t.Errorf("%s did not exit src bottom face: p=%v box=(%d,%d %dx%d)", c.ID, p, src.Pos.X, src.Pos.Y, src.Width, src.Height)
						}
						srcPorts[int(math.Round(p.X))] = true
					case "up":
						if math.Abs(p.Y-float64(src.Pos.Y)) > 2 {
							t.Errorf("%s did not exit src top face: p=%v", c.ID, p)
						}
						srcPorts[int(math.Round(p.X))] = true
					case "right":
						if math.Abs(p.X-float64(src.Pos.X+src.Width)) > 2 {
							t.Errorf("%s did not exit src right face: p=%v", c.ID, p)
						}
						srcPorts[int(math.Round(p.Y))] = true
					case "left":
						if math.Abs(p.X-float64(src.Pos.X)) > 2 {
							t.Errorf("%s did not exit src left face: p=%v", c.ID, p)
						}
						srcPorts[int(math.Round(p.Y))] = true
					}
				}
				if c.Dst == "sink" {
					p := c.Route[len(c.Route)-1]
					switch dir {
					case "down":
						if math.Abs(p.Y-float64(sink.Pos.Y)) > 2 {
							t.Errorf("%s did not enter sink top face: p=%v", c.ID, p)
						}
						sinkPorts[int(math.Round(p.X))] = true
					case "up":
						if math.Abs(p.Y-float64(sink.Pos.Y+sink.Height)) > 2 {
							t.Errorf("%s did not enter sink bottom face: p=%v", c.ID, p)
						}
						sinkPorts[int(math.Round(p.X))] = true
					case "right":
						if math.Abs(p.X-float64(sink.Pos.X)) > 2 {
							t.Errorf("%s did not enter sink left face: p=%v", c.ID, p)
						}
						sinkPorts[int(math.Round(p.Y))] = true
					case "left":
						if math.Abs(p.X-float64(sink.Pos.X+sink.Width)) > 2 {
							t.Errorf("%s did not enter sink right face: p=%v", c.ID, p)
						}
						sinkPorts[int(math.Round(p.Y))] = true
					}
				}
			}
			if len(srcPorts) != 12 {
				t.Errorf("distinct src forward ports = %d, want 12", len(srcPorts))
			}
			if len(sinkPorts) != 12 {
				t.Errorf("distinct sink forward ports = %d, want 12", len(sinkPorts))
			}
		})
	}
}

// TestDirectedStretchingRespectsAuthoredAndAspectConstraints ensures authored
// dimensions and fixed-aspect / non-rectangular shapes are never stretched.
func TestDirectedStretchingRespectsAuthoredAndAspectConstraints(t *testing.T) {
	source := `
direction: down
fixed: {width: 90}
circ: {shape: circle}
cyl: {shape: cylinder}
fixed -> a; fixed -> b; fixed -> c; fixed -> d; fixed -> e
a -> circ; b -> circ; c -> circ; d -> circ; e -> circ
circ -> cyl
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	if shapes["fixed"].Width != 90 {
		t.Errorf("authored width violated: got %d, want 90", shapes["fixed"].Width)
	}
	if shapes["circ"].Width != shapes["circ"].Height {
		t.Errorf("circle aspect ratio broken: %dx%d", shapes["circ"].Width, shapes["circ"].Height)
	}
	if shapes["cyl"].Width > 180 {
		t.Errorf("cylinder unexpectedly stretched: %dx%d", shapes["cyl"].Width, shapes["cyl"].Height)
	}
}

// TestDirectedIsolatedBlocksPackIn2DGrid verifies that disconnected standalone
// nodes in an explicitly directed scope pack into a compact 2D shelf grid
// rather than forming an excessively tall 1D strip.
func TestDirectedIsolatedBlocksPackIn2DGrid(t *testing.T) {
	var b strings.Builder
	b.WriteString("direction: right\na -> b -> c\na -> d -> c\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&b, "iso%d: Node %d\n", i, i)
	}
	d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
	shapes := shapeMap(d)
	distinctX := make(map[int]bool)
	distinctY := make(map[int]bool)
	for i := 0; i < 12; i++ {
		s := shapes[fmt.Sprintf("iso%d", i)]
		distinctX[s.Pos.X] = true
		distinctY[s.Pos.Y] = true
	}
	if len(distinctX) < 3 || len(distinctY) > 6 {
		t.Fatalf("expected 12 isolated nodes packed in 2D shelf grid, got %d distinct X and %d distinct Y", len(distinctX), len(distinctY))
	}
}

// TestDirectedMultiComponentAlignmentIsolated verifies that placing a second
// disconnected component in a directed scope never overwrites compound endpoint
// alignment performed on an earlier component.
func TestDirectedMultiComponentAlignmentIsolated(t *testing.T) {
	source := `
direction: right
user -> net.tower
net: {
  tower: {
    s1 -> t1
    s2 -> t1
  }
  portal: { UI }
  processor: { storage: { shape: cylinder } }
  tower.t1 -> processor
}
net.processor -> server
net.processor -> server
net.processor -> server
server -> net.portal.UI
server -> logs
server -> logs
server -> logs
c1 -> c2
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	_, procY := shapeCenter(shapes["net.processor"])
	_, srvY := shapeCenter(shapes["server"])
	_, logsY := shapeCenter(shapes["logs"])
	if math.Abs(srvY-procY) > 150 {
		t.Fatalf("server (centerY=%.0f) was not aligned toward net.processor (centerY=%.0f)", srvY, procY)
	}
	if math.Abs(logsY-srvY) > 30 {
		t.Fatalf("logs (centerY=%.0f) was not aligned with server (centerY=%.0f)", logsY, srvY)
	}
}

// TestDirectedContainerSiblingOrderRespectsEndpointOffset verifies that a small
// leaf sibling of a tall container is placed adjacent to the container's active
// entry child so the shared parent avoids routing across the container's height.
func TestDirectedContainerSiblingOrderRespectsEndpointOffset(t *testing.T) {
	source := `
direction: right
client: { height: 66 }
api: { height: 66 }
cache: { height: 66 }
client -> api
api -> cache
api -> db.primary
db: Database {
  direction: down
  primary: { shape: cylinder }
  replica: { shape: cylinder }
  primary -> replica
}
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	cache, db := shapes["cache"], shapes["db"]
	primary, replica := shapes["db.primary"], shapes["db.replica"]
	if primary.Pos.Y >= replica.Pos.Y {
		t.Fatalf("expected db.primary (Y=%d) above db.replica (Y=%d)", primary.Pos.Y, replica.Pos.Y)
	}
	if cache.Pos.Y >= db.Pos.Y {
		t.Fatalf("expected cache (Y=%d) above tall db container (Y=%d) near db.primary (Y=%d)", cache.Pos.Y, db.Pos.Y, primary.Pos.Y)
	}
	_, apiY := shapeCenter(shapes["api"])
	_, cacheY := shapeCenter(cache)
	_, primaryY := shapeCenter(primary)
	if math.Abs(apiY-(cacheY+primaryY)/2) > 80 {
		t.Fatalf("expected api (centerY=%.0f) aligned near midpoint of cache (%.0f) and db.primary (%.0f)", apiY, cacheY, primaryY)
	}
}

// TestDirectedContainerFitsSelfLoopExtents verifies that refitting a container
// in a directed layout preserves enough room for a child's self-loop route.
func TestDirectedContainerFitsSelfLoopExtents(t *testing.T) {
	source := `
direction: right
outer: {
  a -> b
  b -> b: retry loop
}
x -> outer.a
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	outer := shapes["outer"]
	for _, c := range d.Connections {
		if c.Src != "outer.b" || c.Dst != "outer.b" {
			continue
		}
		for _, pt := range c.Route {
			if pt.X < float64(outer.Pos.X)-1 || pt.X > float64(outer.Pos.X+outer.Width)+1 ||
				pt.Y < float64(outer.Pos.Y)-1 || pt.Y > float64(outer.Pos.Y+outer.Height)+1 {
				t.Fatalf("self-loop point (%.0f,%.0f) escaped container bounds (%d,%d %dx%d)",
					pt.X, pt.Y, outer.Pos.X, outer.Pos.Y, outer.Width, outer.Height)
			}
		}
	}
}

// TestDirectedLongSkipCompoundCompactBounds verifies that a long skip edge
// passing a wide lower container does not inflate intermediate sibling spacing
// via Brandes-Kopf dummy block widths and routes with zero crossings.
func TestDirectedLongSkipCompoundCompactBounds(t *testing.T) {
	source := `
direction: down
title: |md
  # Architecture Title
| { near: top-center }
attributes: Attributes {
  a; b; c; d; e
}
resolvers: Resolvers {
  gen -> pathom
  adapter -> pathom
}
forms: Forms {
  ui: Form UI -> uism: Form UISM -> sm: Form State Machine
}
reports: Reports { rui: Report UI <-> rsm: Report State Machine }
delta: Minimum Form Delta { fmt: "{ident {attr {:before v :after v}}}" }
middleware: Save Middleware {
  rewrite -> validate -> gc -> conflict: pipeline
}
db: Database
attributes -> forms: "fo/ keys"
attributes -> reports: "ro/ keys"
attributes -> resolvers: "schema metadata"
forms -> delta: "dirty-fields"
delta -> middleware: "delta"
middleware -> db: "save"
resolvers -> db: "read"
resolvers -> forms: "EQL load"
resolvers -> reports: "EQL load"
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	forms, reports, mw := shapes["forms"], shapes["reports"], shapes["middleware"]
	sibGap := reports.Pos.X - (forms.Pos.X + forms.Width)
	if sibGap < 0 {
		sibGap = forms.Pos.X - (reports.Pos.X + reports.Width)
	}
	if sibGap > 200 {
		t.Fatalf("forms and reports separated by %dpx (> 200px); dummy block width inflated sibling gap", sibGap)
	}
	minX, maxX := math.MaxInt, math.MinInt
	for _, s := range d.Shapes {
		if s.ID == "title" {
			continue
		}
		if s.Pos.X < minX {
			minX = s.Pos.X
		}
		if s.Pos.X+s.Width > maxX {
			maxX = s.Pos.X + s.Width
		}
	}
	if totalW := maxX - minX; totalW > forms.Width+reports.Width+250 && totalW > mw.Width+reports.Width+250 {
		t.Fatalf("compact width = %dpx, want <= max(forms,mw) (%d,%d) + reports (%d) + 250", totalW, forms.Width, mw.Width, reports.Width)
	}
	if x := fanRouteCrossings(d.Connections); x != 0 {
		t.Fatalf("expected 0 crossings on compact compound flow, got %d", x)
	}
}

// TestDirectedNestedDirectedInsideUndirectedPreservesInnerDirection verifies
// that an outer directed scope never reflects an undirected container holding a
// nested directed sub-container (which would invert the nested direction).
func TestDirectedNestedDirectedInsideUndirectedPreservesInnerDirection(t *testing.T) {
	source := `
direction: right
src -> middle.inner.a
middle: {
  pad
  inner: {
    direction: down
    a -> b -> c
  }
  pad -> inner.a
}
middle.inner.c -> sink
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	_, aY := shapeCenter(shapes["middle.inner.a"])
	_, bY := shapeCenter(shapes["middle.inner.b"])
	_, cY := shapeCenter(shapes["middle.inner.c"])
	if !(aY < bY && bY < cY) {
		t.Fatalf("nested direction: down was violated (possibly reflected): a=%.0f b=%.0f c=%.0f", aY, bY, cY)
	}
	srcX, _ := shapeCenter(shapes["src"])
	midX, _ := shapeCenter(shapes["middle"])
	sinkX, _ := shapeCenter(shapes["sink"])
	if !(srcX < midX && midX < sinkX) {
		t.Fatalf("outer direction: right was violated: src=%.0f middle=%.0f sink=%.0f", srcX, midX, sinkX)
	}
}

// TestDirectedGridAndSequencePlaceholdersKeepFixedSize verifies that extracted
// grid and sequence diagram containers inside a directed scope are never
// stretched as leaves and retain valid non-overlapping geometry.
func TestDirectedGridAndSequencePlaceholdersKeepFixedSize(t *testing.T) {
	source := `
direction: down
entry -> g
entry -> seq
g: {
  layout: grid {columns: 2; flow: column}
  a; b; c; d
}
seq: {
  layout: sequence {numbered: false}
  u -> s: req
  s -> u: res
}
g -> out1
g -> out2
g -> out3
g -> out4
seq -> out1
seq -> out2
seq -> out3
seq -> out4
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	for _, id := range []string{"g", "seq", "entry", "out1", "out4"} {
		s, ok := shapes[id]
		if !ok || s.Width <= 0 || s.Height <= 0 {
			t.Fatalf("missing or degenerate shape %q: %+v", id, s)
		}
	}
	gBox := shapes["g"]
	for _, cid := range []string{"g.a", "g.b", "g.c", "g.d"} {
		c := shapes[cid]
		if c.Pos.X < gBox.Pos.X || c.Pos.Y < gBox.Pos.Y ||
			c.Pos.X+c.Width > gBox.Pos.X+gBox.Width || c.Pos.Y+c.Height > gBox.Pos.Y+gBox.Height {
			t.Fatalf("grid child %s (%d,%d %dx%d) escaped grid bounds (%d,%d %dx%d)",
				cid, c.Pos.X, c.Pos.Y, c.Width, c.Height, gBox.Pos.X, gBox.Pos.Y, gBox.Width, gBox.Height)
		}
	}
}

// TestDirectedParallelMultiEdgesNoSpuriousCrowding verifies that many parallel
// edges between two nodes do not trigger hub stretching, keep prescaled room on
// the loaded face (width for direction: down), and trim the unloaded axis
// (height) even when an unrelated cycle causes considerDirectedScopes to run.
func TestDirectedParallelMultiEdgesNoSpuriousCrowding(t *testing.T) {
	var b strings.Builder
	b.WriteString("direction: down\n")
	for i := 0; i < 6; i++ {
		b.WriteString("a -> b\n")
	}
	// Unrelated cycle forces considerDirectedScopes to run prepareDirectedLeafSizes.
	b.WriteString("b -> c -> d -> e -> c\n")
	d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
	shapes := shapeMap(d)
	a, bShape := shapes["a"], shapes["b"]
	if a.Pos.Y >= bShape.Pos.Y {
		t.Fatalf("expected a (Y=%d) above b (Y=%d)", a.Pos.Y, bShape.Pos.Y)
	}
	if a.Width < 240 || a.Width > 300 || a.Height >= 100 {
		t.Fatalf("expected 6 vertical parallel edges on single peer to keep loaded width in [240,300] and trim unloaded height < 100, got a=%dx%d", a.Width, a.Height)
	}
	if len(d.Connections) != 10 {
		t.Fatalf("got %d connections, want 10", len(d.Connections))
	}
}

// TestDirectedEndpointsStayAttachedToShapes verifies that every routed edge
// endpoint in a dense directed graph with stretched hubs remains attached to
// its source and target shape borders (no BalanceEdgeSegments detachment).
func TestDirectedEndpointsStayAttachedToShapes(t *testing.T) {
	source := `
direction: right
n0 -> n1; n0 -> n2; n0 -> n3; n0 -> n4; n0 -> n5
n1 -> n6; n2 -> n6; n3 -> n7; n4 -> n7; n5 -> n8
n0 -> n8; n1 -> n7; n2 -> n8; n6 -> n9; n7 -> n9; n8 -> n9
n3 -> n9; n4 -> n8; n5 -> n9
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	distToBorder := func(px, py float64, s d2target.Shape) float64 {
		x0, y0 := float64(s.Pos.X), float64(s.Pos.Y)
		x1, y1 := x0+float64(s.Width), y0+float64(s.Height)
		cx := math.Max(x0, math.Min(px, x1))
		cy := math.Max(y0, math.Min(py, y1))
		if px >= x0 && px <= x1 && py >= y0 && py <= y1 {
			return math.Min(math.Min(px-x0, x1-px), math.Min(py-y0, y1-py))
		}
		return math.Hypot(px-cx, py-cy)
	}
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			t.Fatalf("connection %s has < 2 route points", c.ID)
		}
		if d0 := distToBorder(c.Route[0].X, c.Route[0].Y, shapes[c.Src]); d0 > 2.0 {
			t.Fatalf("connection %s start (%.1f,%.1f) detached %.1fpx from %s", c.ID, c.Route[0].X, c.Route[0].Y, d0, c.Src)
		}
		last := c.Route[len(c.Route)-1]
		if d1 := distToBorder(last.X, last.Y, shapes[c.Dst]); d1 > 2.0 {
			t.Fatalf("connection %s end (%.1f,%.1f) detached %.1fpx from %s", c.ID, last.X, last.Y, d1, c.Dst)
		}
	}
}

// TestDirectedLargePureCyclePreservesCompactRing verifies that a large pure
// cycle (such as a 9-stage DevOps container ring) is not flattened into an
// ultra-wide panoramic ribbon with a 2000px return arrow.
func TestDirectedLargePureCyclePreservesCompactRing(t *testing.T) {
	source := `
direction: right
Plan -> Code -> Build -> Test -> Check -> Release -> Deploy -> Operate -> Monitor -> Plan
Plan: { ClickUp: { width: 70; height: 70 } }
Code: { Git: { width: 70; height: 70 } }
Build: { Docker: { width: 70; height: 70 } }
Test: { Playwright: { width: 70; height: 70 } }
Check: { Scanner: { width: 70; height: 70 } }
Release: { Actions: { width: 70; height: 70 } }
Deploy: { Copilot: { width: 70; height: 70 } }
Operate: { ECS: { width: 70; height: 70 } }
Monitor: { Grafana: { width: 70; height: 70 } }
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, s := range d.Shapes {
		minX = math.Min(minX, float64(s.Pos.X))
		minY = math.Min(minY, float64(s.Pos.Y))
		maxX = math.Max(maxX, float64(s.Pos.X+s.Width))
		maxY = math.Max(maxY, float64(s.Pos.Y+s.Height))
	}
	w, h := maxX-minX, maxY-minY
	ar := math.Max(w/math.Max(1, h), h/math.Max(1, w))
	if ar > 5.0 {
		t.Fatalf("9-container pure cycle flattened into ribbon %.0fx%.0f (AR=%.2f, want <= 5.0)", w, h, ar)
	}
}

// TestDirectedDisconnectedStarsCompactAspectRatio verifies that disconnected
// high-fanout components in a directed scope pack into a balanced 2D grid
// rather than an ultra-wide 1D strip.
func TestDirectedDisconnectedStarsCompactAspectRatio(t *testing.T) {
	var b strings.Builder
	b.WriteString("direction: down\n")
	for s := 0; s < 3; s++ {
		for k := 0; k < 10; k++ {
			fmt.Fprintf(&b, "h%d -> l%d_%d\n", s, s, k)
		}
	}
	d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, s := range d.Shapes {
		minX = math.Min(minX, float64(s.Pos.X))
		minY = math.Min(minY, float64(s.Pos.Y))
		maxX = math.Max(maxX, float64(s.Pos.X+s.Width))
		maxY = math.Max(maxY, float64(s.Pos.Y+s.Height))
	}
	w, h := maxX-minX, maxY-minY
	ar := math.Max(w/math.Max(1, h), h/math.Max(1, w))
	if ar > 3.5 {
		t.Fatalf("3 disconnected 10-leaf stars packed to %.0fx%.0f (AR=%.2f, want <= 3.5)", w, h, ar)
	}
}

// TestDirectedIsolatedSelfLoopsAndPortBankSelfLoops verifies end-to-end that
// cloneGraphForPlacement preserves LoopOffsets / SeparateLoopCorners so
// isolated self-loop nodes clear neighbors and self-looping port-bank leaves
// are not squashed into tight banks.
func TestDirectedIsolatedSelfLoopsAndPortBankSelfLoops(t *testing.T) {
	segHitsBox := func(a, b *geo.Point, s d2target.Shape) bool {
		x0, y0 := float64(s.Pos.X)+1, float64(s.Pos.Y)+1
		x1, y1 := float64(s.Pos.X+s.Width)-1, float64(s.Pos.Y+s.Height)-1
		if x1 <= x0 || y1 <= y0 {
			return false
		}
		if math.Abs(a.X-b.X) < 0.5 {
			x := a.X
			lo, hi := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
			return x > x0 && x < x1 && hi > y0 && lo < y1
		}
		if math.Abs(a.Y-b.Y) < 0.5 {
			y := a.Y
			lo, hi := math.Min(a.X, b.X), math.Max(a.X, b.X)
			return y > y0 && y < y1 && hi > x0 && lo < x1
		}
		return false
	}

	t.Run("isolated_self_loop_down", func(t *testing.T) {
		source := `
direction: down
a -> b -> c
iso -> iso: self loop
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		if !(shapes["a"].Pos.Y < shapes["b"].Pos.Y && shapes["b"].Pos.Y < shapes["c"].Pos.Y) {
			t.Fatalf("expected downward flow a < b < c, got Y=(%d, %d, %d)", shapes["a"].Pos.Y, shapes["b"].Pos.Y, shapes["c"].Pos.Y)
		}
		for _, c := range d.Connections {
			if c.Src != "iso" || c.Dst != "iso" {
				continue
			}
			for i := 0; i+1 < len(c.Route); i++ {
				for _, otherID := range []string{"a", "b", "c"} {
					if segHitsBox(c.Route[i], c.Route[i+1], shapes[otherID]) {
						t.Fatalf("isolated self-loop segment %v->%v pierced shape %s (%v %dx%d)",
							c.Route[i], c.Route[i+1], otherID, shapes[otherID].Pos, shapes[otherID].Width, shapes[otherID].Height)
					}
				}
			}
		}
	})

	t.Run("multi_isolated_self_loops_right", func(t *testing.T) {
		source := `
direction: right
a -> b -> c
i1 -> i1: l1
i1 -> i1: l2
i2 -> i2: l3
i2 -> i2: l4
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		if !(shapes["a"].Pos.X < shapes["b"].Pos.X && shapes["b"].Pos.X < shapes["c"].Pos.X) {
			t.Fatalf("expected rightward flow a < b < c, got X=(%d, %d, %d)", shapes["a"].Pos.X, shapes["b"].Pos.X, shapes["c"].Pos.X)
		}
		for _, c := range d.Connections {
			if c.Src != c.Dst {
				continue
			}
			for i := 0; i+1 < len(c.Route); i++ {
				for _, s := range d.Shapes {
					if s.ID == c.Src {
						continue
					}
					if segHitsBox(c.Route[i], c.Route[i+1], s) {
						t.Fatalf("self-loop on %s pierced %s (%v %dx%d)", c.Src, s.ID, s.Pos, s.Width, s.Height)
					}
				}
			}
		}
	})

	t.Run("port_bank_with_self_loop_leaf", func(t *testing.T) {
		source := `
direction: right
a -> b
bank: {
  p1
  p2
  p1 -> p1: self
}
b -> bank.p1
bank.p1 -> c
bank.p2 -> c
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		if !(shapes["a"].Pos.X < shapes["b"].Pos.X && shapes["b"].Pos.X < shapes["bank"].Pos.X && shapes["bank"].Pos.X < shapes["c"].Pos.X) {
			t.Fatalf("expected rightward flow a < b < bank < c, got X=(%d, %d, %d, %d)",
				shapes["a"].Pos.X, shapes["b"].Pos.X, shapes["bank"].Pos.X, shapes["c"].Pos.X)
		}
		bank := shapes["bank"]
		p2 := shapes["bank.p2"]
		for _, c := range d.Connections {
			if c.Src != "bank.p1" || c.Dst != "bank.p1" {
				continue
			}
			for i := 0; i+1 < len(c.Route); i++ {
				if segHitsBox(c.Route[i], c.Route[i+1], p2) {
					t.Fatalf("bank.p1 self-loop pierced sibling bank.p2 (%v %dx%d)", p2.Pos, p2.Width, p2.Height)
				}
			}
			for _, pt := range c.Route {
				if pt.X < float64(bank.Pos.X)-1 || pt.X > float64(bank.Pos.X+bank.Width)+1 ||
					pt.Y < float64(bank.Pos.Y)-1 || pt.Y > float64(bank.Pos.Y+bank.Height)+1 {
					t.Fatalf("bank.p1 self-loop point (%.0f,%.0f) escaped bank (%d,%d %dx%d)",
						pt.X, pt.Y, bank.Pos.X, bank.Pos.Y, bank.Width, bank.Height)
				}
			}
		}
	})
}

// TestDirectedSymmetricFan25DiamondUsesDynamicFacePorts verifies end-to-end that
// a 1 -> 25 -> 1 diamond stretches both hubs and distributes edges across > 3
// dynamic face ports (clamped at 24) with zero crossings.
func TestDirectedSymmetricFan25DiamondUsesDynamicFacePorts(t *testing.T) {
	var b strings.Builder
	b.WriteString("direction: down\n")
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&b, "src -> m%02d -> sink\n", i)
	}
	d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
	shapes := shapeMap(d)
	src, sink := shapes["src"], shapes["sink"]
	if src.Width < 600 || sink.Width < 600 {
		t.Fatalf("expected stretched 25-way diamond hubs >= 600px wide, got src=%dx%d sink=%dx%d",
			src.Width, src.Height, sink.Width, sink.Height)
	}
	if x := fanRouteCrossings(d.Connections); x != 0 {
		t.Fatalf("expected 0 crossings on 25-way diamond, got %d", x)
	}
	srcExitX := make(map[int]bool)
	sinkEntryX := make(map[int]bool)
	for _, c := range d.Connections {
		if c.Src == "src" && len(c.Route) >= 2 {
			if math.Abs(c.Route[0].Y-float64(src.Pos.Y+src.Height)) <= 2 {
				srcExitX[int(math.Round(c.Route[0].X))] = true
			}
		}
		if c.Dst == "sink" && len(c.Route) >= 2 {
			last := c.Route[len(c.Route)-1]
			if math.Abs(last.Y-float64(sink.Pos.Y)) <= 2 {
				sinkEntryX[int(math.Round(last.X))] = true
			}
		}
	}
	if len(srcExitX) <= 3 || len(sinkEntryX) <= 3 {
		t.Fatalf("expected > 3 dynamic face ports on stretched 25-way hubs, got src=%d sink=%d distinct ports",
			len(srcExitX), len(sinkEntryX))
	}
}

// TestDirectedContainerWrappingStretchedHubHasNoPhantomVoid verifies end-to-end
// that a directed container holding prescaled high-fan hubs fits tightly around
// the stretched hubs without leaking shed prescaler depth as empty dead space.
func TestDirectedContainerWrappingStretchedHubHasNoPhantomVoid(t *testing.T) {
	for _, dir := range []string{"down", "right"} {
		t.Run(dir, func(t *testing.T) {
			var b strings.Builder
			fmt.Fprintf(&b, "svc: Service {\n  direction: %s\n", dir)
			for i := 0; i < 12; i++ {
				fmt.Fprintf(&b, "  src -> w%02d -> sink\n", i)
			}
			b.WriteString("}\n")
			d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
			shapes := shapeMap(d)
			svc, src, sink := shapes["svc"], shapes["svc.src"], shapes["svc.sink"]
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Fatalf("dir=%s: expected 0 crossings inside container diamond, got %d", dir, x)
			}
			if dir == "down" {
				if src.Width < 300 || sink.Width < 300 {
					t.Fatalf("dir=down: expected stretched hubs >= 300px wide, got src=%dx%d sink=%dx%d",
						src.Width, src.Height, sink.Width, sink.Height)
				}
				bottomVoid := (svc.Pos.Y + svc.Height) - (sink.Pos.Y + sink.Height)
				if bottomVoid > 100 {
					t.Fatalf("dir=down: container bottom void=%dpx (> 100px); stale prescaled height leaked into FitToBoundingBox (svc=%dx%d sink=%dx%d)",
						bottomVoid, svc.Width, svc.Height, sink.Width, sink.Height)
				}
			} else {
				if src.Height < 300 || sink.Height < 300 {
					t.Fatalf("dir=right: expected stretched hubs >= 300px tall, got src=%dx%d sink=%dx%d",
						src.Width, src.Height, sink.Width, sink.Height)
				}
				rightVoid := (svc.Pos.X + svc.Width) - (sink.Pos.X + sink.Width)
				if rightVoid > 100 {
					t.Fatalf("dir=right: container right void=%dpx (> 100px); stale prescaled width leaked into FitToBoundingBox (svc=%dx%d sink=%dx%d)",
						rightVoid, svc.Width, svc.Height, sink.Width, sink.Height)
				}
			}
		})
	}
}

// TestDirectedCrossContainerFanoutLeafPreservesPrescaling verifies end-to-end
// that a root leaf fanning out into sibling containers' descendants keeps its
// loaded-axis prescaling instead of being stripped down to its natural size.
func TestDirectedCrossContainerFanoutLeafPreservesPrescaling(t *testing.T) {
	var b strings.Builder
	b.WriteString("direction: down\n")
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&b, "svc%d: { api; db; api -> db }\n", i)
		fmt.Fprintf(&b, "gateway -> svc%d.api\n", i)
	}
	// Extra cycle forces considerDirectedScopes to run prepareDirectedLeafSizes.
	b.WriteString("svc0.db -> c1 -> c2 -> c3 -> c1\n")
	d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
	shapes := shapeMap(d)
	gw := shapes["gateway"]
	if max(gw.Width, gw.Height) < 120 || min(gw.Width, gw.Height) < 40 {
		t.Fatalf("expected cross-container fanout gateway to preserve loaded-axis prescaling (not stripped to natural size), got %dx%d",
			gw.Width, gw.Height)
	}
}

// TestDirectedHighFanoutLeafToSiblingContainersCentered verifies end-to-end
// that a high-fanout leaf connecting directly to sibling containers stretches
// cleanly, stays centered over its container row/column (no stale prescaled
// offset shift in PAVA/compound ordering), and routes with zero crossings.
func TestDirectedHighFanoutLeafToSiblingContainersCentered(t *testing.T) {
	for _, dir := range []string{"down", "right"} {
		t.Run(dir, func(t *testing.T) {
			var b strings.Builder
			fmt.Fprintf(&b, "direction: %s\n", dir)
			for i := 0; i < 8; i++ {
				fmt.Fprintf(&b, "svc%d: { api; db; api -> db }\n", i)
				fmt.Fprintf(&b, "gateway -> svc%d\n", i)
			}
			d := compileRoutingDiagram(t, testLogCtx(t), b.String(), 1, nil)
			shapes := shapeMap(d)
			gw := shapes["gateway"]
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Fatalf("dir=%s: expected 0 crossings on gateway -> 8 sibling containers, got %d", dir, x)
			}
			if dir == "down" {
				if gw.Width < 200 {
					t.Fatalf("dir=down: expected gateway stretched >= 200px wide, got %dx%d", gw.Width, gw.Height)
				}
				minX, maxX := math.Inf(1), math.Inf(-1)
				for i := 0; i < 8; i++ {
					s := shapes[fmt.Sprintf("svc%d", i)]
					minX = math.Min(minX, float64(s.Pos.X))
					maxX = math.Max(maxX, float64(s.Pos.X+s.Width))
				}
				gwMidX := float64(gw.Pos.X) + float64(gw.Width)/2
				svcMidX := (minX + maxX) / 2
				if math.Abs(gwMidX-svcMidX) > 40 {
					t.Fatalf("dir=down: gateway center X=%.1f shifted off container midpoint %.1f", gwMidX, svcMidX)
				}
			} else {
				if gw.Height < 200 {
					t.Fatalf("dir=right: expected gateway stretched >= 200px tall, got %dx%d", gw.Width, gw.Height)
				}
				minY, maxY := math.Inf(1), math.Inf(-1)
				for i := 0; i < 8; i++ {
					s := shapes[fmt.Sprintf("svc%d", i)]
					minY = math.Min(minY, float64(s.Pos.Y))
					maxY = math.Max(maxY, float64(s.Pos.Y+s.Height))
				}
				gwMidY := float64(gw.Pos.Y) + float64(gw.Height)/2
				svcMidY := (minY + maxY) / 2
				if math.Abs(gwMidY-svcMidY) > 40 {
					t.Fatalf("dir=right: gateway center Y=%.1f shifted off container midpoint %.1f", gwMidY, svcMidY)
				}
			}
		})
	}
}

// TestDirectedMixedDepthFanZeroCrossingsAllOrientations verifies that mixed-depth
// same-rank peers (a taller sibling container or leaf on one side of a stretched
// hub, including with an adjacent rank-0 peer edge) still produce crossing-free,
// 100%-forward directed layouts across all four orientations under default seeds.
func TestDirectedMixedDepthFanZeroCrossingsAllOrientations(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	compileDefault := func(t *testing.T, source string) *d2target.Diagram {
		t.Helper()
		d, _, err := d2lib.Compile(testLogCtx(t), source, &d2lib.CompileOptions{
			Ruler:          ruler,
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
			RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
		})
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		return d
	}
	checkAllForward := func(t *testing.T, d *d2target.Diagram, dir string) {
		t.Helper()
		shapes := shapeMap(d)
		for _, c := range d.Connections {
			if c.Src == c.Dst || strings.Contains(c.Src, ".") || strings.Contains(c.Dst, ".") {
				continue
			}
			sx, sy := shapeCenter(shapes[c.Src])
			dx, dy := shapeCenter(shapes[c.Dst])
			switch dir {
			case "down":
				if dy <= sy {
					t.Fatalf("dir=down: %s->%s not forward (sy=%.0f dy=%.0f)", c.Src, c.Dst, sy, dy)
				}
			case "up":
				if dy >= sy {
					t.Fatalf("dir=up: %s->%s not forward (sy=%.0f dy=%.0f)", c.Src, c.Dst, sy, dy)
				}
			case "right":
				if dx <= sx {
					t.Fatalf("dir=right: %s->%s not forward (sx=%.0f dx=%.0f)", c.Src, c.Dst, sx, dx)
				}
			case "left":
				if dx >= sx {
					t.Fatalf("dir=left: %s->%s not forward (sx=%.0f dx=%.0f)", c.Src, c.Dst, sx, dx)
				}
			}
		}
	}

	t.Run("peer_svc0_up_default_seeds", func(t *testing.T) {
		for _, peerFirst := range []bool{true, false} {
			var b strings.Builder
			b.WriteString("direction: up\n")
			for i := 0; i < 8; i++ {
				fmt.Fprintf(&b, "svc%d: { api; db; api -> db }\n", i)
			}
			if peerFirst {
				b.WriteString("peer -> svc0\n")
			}
			for i := 0; i < 8; i++ {
				fmt.Fprintf(&b, "gateway -> svc%d\n", i)
			}
			if !peerFirst {
				b.WriteString("peer -> svc0\n")
			}
			d := compileDefault(t, b.String())
			checkAllForward(t, d, "up")
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Fatalf("peerFirst=%v: expected 0 crossings, got %d", peerFirst, x)
			}
		}
	})

	t.Run("mixed_depth_containers_all_dirs", func(t *testing.T) {
		for _, dir := range []string{"down", "up", "right", "left"} {
			var b strings.Builder
			fmt.Fprintf(&b, "direction: %s\n", dir)
			if dir == "down" || dir == "up" {
				b.WriteString("svc0: { direction: down; api; db; api -> db }\n")
				for i := 1; i < 8; i++ {
					fmt.Fprintf(&b, "svc%d: { direction: right; api; db; api -> db }\n", i)
				}
			} else {
				b.WriteString("svc0: { direction: right; api; db; api -> db }\n")
				for i := 1; i < 8; i++ {
					fmt.Fprintf(&b, "svc%d: { direction: down; api; db; api -> db }\n", i)
				}
			}
			for i := 0; i < 8; i++ {
				fmt.Fprintf(&b, "gateway -> svc%d\n", i)
			}
			b.WriteString("peer -> svc0\n")
			d := compileDefault(t, b.String())
			checkAllForward(t, d, dir)
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Fatalf("dir=%s: expected 0 crossings on mixed-depth containers, got %d", dir, x)
			}
		}
	})

	t.Run("mixed_depth_leaves_all_dirs", func(t *testing.T) {
		for _, dir := range []string{"down", "up", "right", "left"} {
			var b strings.Builder
			fmt.Fprintf(&b, "direction: %s\n", dir)
			if dir == "down" || dir == "up" {
				for i := 1; i < 8; i++ {
					fmt.Fprintf(&b, "n%d: { width: 320; height: 188 }\n", i)
				}
				b.WriteString("n0: { width: 187; height: 318 }\n")
			} else {
				for i := 1; i < 8; i++ {
					fmt.Fprintf(&b, "n%d: { width: 188; height: 320 }\n", i)
				}
				b.WriteString("n0: { width: 318; height: 187 }\n")
			}
			for i := 1; i < 8; i++ {
				fmt.Fprintf(&b, "gateway -> n%d\n", i)
			}
			b.WriteString("gateway -> n0\npeer -> n0\n")
			d := compileDefault(t, b.String())
			checkAllForward(t, d, dir)
			if x := fanRouteCrossings(d.Connections); x != 0 {
				t.Fatalf("dir=%s: expected 0 crossings on mixed-depth leaves, got %d", dir, x)
			}
		}
	})
}

// TestDirectedScopePreservesClusterCrosshatch verifies that an already-forward
// cluster crosshatch layout is preserved by considerDirectedScopes instead of
// being treated as diagonal fallbacks and replaced with a wider orthogonal layout.
func TestDirectedScopePreservesClusterCrosshatch(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	source := "direction: down\na -> b -> c\na -> d -> c\nb -> e -> f\nd -> e\n"
	d, _, err := d2lib.Compile(testLogCtx(t), source, &d2lib.CompileOptions{
		Ruler:          ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	shapes := shapeMap(d)
	straightK22 := 0
	diagonalK22 := 0
	for _, c := range d.Connections {
		_, sy := shapeCenter(shapes[c.Src])
		_, dy := shapeCenter(shapes[c.Dst])
		if dy <= sy {
			t.Fatalf("%s -> %s not forward downward (sy=%.0f dy=%.0f)", c.Src, c.Dst, sy, dy)
		}
		if (c.Src == "b" || c.Src == "d") && (c.Dst == "c" || c.Dst == "e") {
			if len(c.Route) == 2 {
				straightK22++
				if math.Abs(c.Route[1].X-c.Route[0].X) > 1 && math.Abs(c.Route[1].Y-c.Route[0].Y) > 1 {
					diagonalK22++
				}
			}
		}
	}
	if straightK22 != 4 || diagonalK22 < 2 {
		t.Fatalf("expected all 4 K2,2 cluster edges to be straight crosshatch routes (with >=2 crossing diagonals), got straight=%d diagonal=%d", straightK22, diagonalK22)
	}
	ax, _ := shapeCenter(shapes["a"])
	bx, _ := shapeCenter(shapes["b"])
	dx, _ := shapeCenter(shapes["d"])
	cx, _ := shapeCenter(shapes["c"])
	ex, _ := shapeCenter(shapes["e"])
	clusterCenter := (bx + dx) / 2
	childCenter := (cx + ex) / 2
	if math.Abs(ax-clusterCenter) > 1 || math.Abs(clusterCenter-childCenter) > 1 {
		t.Fatalf("expected {a}, {b,d}, and {c,e} to share a centerline (a=%.1f bd=%.1f ce=%.1f)", ax, clusterCenter, childCenter)
	}
	aligned := (math.Abs(bx-cx) <= 1 && math.Abs(dx-ex) <= 1) ||
		(math.Abs(bx-ex) <= 1 && math.Abs(dx-cx) <= 1)
	if !aligned {
		t.Fatalf("expected {b,d} and {c,e} columns to align (b=%.1f c=%.1f d=%.1f e=%.1f)", bx, cx, dx, ex)
	}
}

// TestDirectedBipartiteK55LabeledStaysForward verifies that sideways/backward
// cluster crosshatches do not prevent considerDirectedScopes from re-layering
// a directed bipartite graph into a 100%-forward downward layout.
func TestDirectedBipartiteK55LabeledStaysForward(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("direction: down\n")
	for i := 0; i < 5; i++ {
		for j := 0; j < 5; j++ {
			fmt.Fprintf(&b, "a%d -> b%d: r%d_%d\n", i, j, i, j)
		}
	}
	d, _, err := d2lib.Compile(testLogCtx(t), b.String(), &d2lib.CompileOptions{
		Ruler:          ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	shapes := shapeMap(d)
	for _, c := range d.Connections {
		src, dst := shapes[c.Src], shapes[c.Dst]
		if dst.Pos.Y < src.Pos.Y+src.Height {
			t.Fatalf("%s -> %s not separated downward (src bottom=%d, dst top=%d)", c.Src, c.Dst, src.Pos.Y+src.Height, dst.Pos.Y)
		}
	}
}

func TestDirectedClusterFanSymmetryAndCleanCrosshatch(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		script    string
		rowA      []string
		rowB      []string
		expectedK int
	}{
		{
			name:      "k32_cluster_centered",
			script:    "direction: down\na -> b -> c\na -> d -> c\na -> g -> c\nb -> e -> f\nd -> e\ng -> e\n",
			rowA:      []string{"b", "d", "g"},
			rowB:      []string{"c", "e"},
			expectedK: 6,
		},
		{
			name:      "k23_cluster_centered",
			script:    "direction: down\na -> b\na -> d\nb -> c\nb -> e\nb -> g\nd -> c\nd -> e\nd -> g\ne -> f\n",
			rowA:      []string{"b", "d"},
			rowB:      []string{"c", "e", "g"},
			expectedK: 6,
		},
		{
			name:      "inverted_k22_aligned",
			script:    "direction: down\nf -> e -> b\nc -> b\ne -> d\nc -> d\nb -> a\nd -> a\n",
			rowA:      []string{"c", "e"},
			rowB:      []string{"b", "d"},
			expectedK: 4,
		},
		{
			name: "k44_zero_bends",
			script: "direction: down\n" +
				"a0 -> b0; a0 -> b1; a0 -> b2; a0 -> b3\n" +
				"a1 -> b0; a1 -> b1; a1 -> b2; a1 -> b3\n" +
				"a2 -> b0; a2 -> b1; a2 -> b2; a2 -> b3\n" +
				"a3 -> b0; a3 -> b1; a3 -> b2; a3 -> b3\n",
			rowA:      []string{"a0", "a1", "a2", "a3"},
			rowB:      []string{"b0", "b1", "b2", "b3"},
			expectedK: 16,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, _, err := d2lib.Compile(testLogCtx(t), tc.script, &d2lib.CompileOptions{
				Ruler:          ruler,
				LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
				RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
			})
			if err != nil {
				t.Fatalf("compile failed: %v", err)
			}
			shapes := shapeMap(d)
			rowCenter := func(ids []string) float64 {
				minX, maxX := math.Inf(1), math.Inf(-1)
				for _, id := range ids {
					s := shapes[id]
					minX = math.Min(minX, float64(s.Pos.X))
					maxX = math.Max(maxX, float64(s.Pos.X+s.Width))
				}
				return (minX + maxX) / 2
			}
			cA, cB := rowCenter(tc.rowA), rowCenter(tc.rowB)
			if math.Abs(cA-cB) > 1.5 {
				t.Fatalf("expected rows %v and %v to share centerline, got %.1f vs %.1f", tc.rowA, tc.rowB, cA, cB)
			}
			setA := make(map[string]bool, len(tc.rowA))
			for _, id := range tc.rowA {
				setA[id] = true
			}
			setB := make(map[string]bool, len(tc.rowB))
			for _, id := range tc.rowB {
				setB[id] = true
			}
			straight := 0
			for _, c := range d.Connections {
				if setA[c.Src] && setB[c.Dst] {
					if len(c.Route) != 2 {
						t.Fatalf("expected straight crosshatch route for %s -> %s, got %d points", c.Src, c.Dst, len(c.Route))
					}
					straight++
				}
			}
			if straight != tc.expectedK {
				t.Fatalf("expected %d straight crosshatch edges, got %d", tc.expectedK, straight)
			}
		})
	}
}

func TestDirectedWeightedFASOrientsMultiEdgeContainerFlow(t *testing.T) {
	// Declare containers in scrambled order (mid, sink, src) with a 3-cycle where
	// src->mid and mid->sink carry 3 distinct leaf edges each while sink->src
	// carries a single feedback edge. Weighted FAS must keep src -> mid -> sink
	// flowing downward rather than reversing a 3-edge bundle.
	// Also include repeated parallel return arrows between the exact same two
	// leaf nodes (sink.k1 -> src.s1); these must collapse to weight 1 and never
	// overturn the 3-leaf distinct forward bundles.
	source := `
direction: down
mid: { m1; m2; m3 }
sink: { k1; k2; k3 }
src: { s1; s2; s3 }

src.s1 -> mid.m1
src.s2 -> mid.m2
src.s3 -> mid.m3
mid.m1 -> sink.k1
mid.m2 -> sink.k2
mid.m3 -> sink.k3
sink.k1 -> src.s1: feedback 1
sink.k1 -> src.s1: feedback 2
sink.k1 -> src.s1: feedback 3
sink.k1 -> src.s1: feedback 4
`
	for _, prefix := range []string{"", "layout: hierarchical\n"} {
		d := compileRoutingDiagram(t, testLogCtx(t), prefix+source, 1, nil)
		shapes := shapeMap(d)
		_, srcY := shapeCenter(shapes["src"])
		_, midY := shapeCenter(shapes["mid"])
		_, sinkY := shapeCenter(shapes["sink"])
		if !(srcY < midY && midY < sinkY) {
			t.Fatalf("%sexpected src (%.0f) < mid (%.0f) < sink (%.0f) for weighted 3-edge forward flow", prefix, srcY, midY, sinkY)
		}
		if prefix != "" && fanRouteCrossings(d.Connections) > 0 {
			t.Fatal("parallel feedback edges should be able to pass outside the forward bundles")
		}
	}
}
