package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileWithDefaultTALA(t *testing.T, script string) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("", strings.NewReader(script), nil)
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

func mustFindTestObject(t *testing.T, g *d2graph.Graph, absID string) *d2graph.Object {
	t.Helper()
	for _, o := range g.Objects {
		if o.AbsID() == absID {
			return o
		}
	}
	t.Fatalf("object %q not found", absID)
	return nil
}

func TestDirectedContainerFlowAlignsHierarchicalAnnotations(t *testing.T) {
	g := compileWithDefaultTALA(t, `direction: right

client: Client
api: API
cache: Cache
db: Database {
  primary: {shape: cylinder}
  replica: {shape: cylinder}
  primary -> replica
}
client -> api
api -> cache
api -> db.primary
`)
	primary := mustFindTestObject(t, g, "db.primary")
	replica := mustFindTestObject(t, g, "db.replica")
	db := mustFindTestObject(t, g, "db")

	if replica.TopLeft.X <= primary.TopLeft.X+primary.Width {
		t.Fatalf("expected db.primary -> db.replica horizontal inside directed root; primary=%v replica=%v db=%fx%f",
			primary.TopLeft, replica.TopLeft, db.Width, db.Height)
	}
	if db.Height > 300 {
		t.Fatalf("expected compact horizontal db container, got %.0fx%.0f", db.Width, db.Height)
	}
}

func TestDirectedContainerFlowEliminatesCrossingInHorizontalNetwork(t *testing.T) {
	g := compileWithDefaultTALA(t, `direction: right
network: {
  cell tower: {
    satellites: {shape: stored_data}
    transmitter
    satellites -> transmitter: send
    satellites -> transmitter: send
    satellites -> transmitter: send
  }
  online portal: {
    ui: {shape: hexagon}
  }
  data processor: {
    storage: {shape: cylinder}
  }
  cell tower.transmitter -> data processor.storage: phone logs
}
user: {
  shape: person
  width: 130
}
user -> network.cell tower: make call
user -> network.online portal.ui: access {style.stroke-dash: 3}
api server -> network.online portal.ui: display
api server -> logs: persist
logs: {shape: page}
network.data processor -> api server
**.shape: rectangle
`)
	tower := mustFindTestObject(t, g, "network.cell tower")
	proc := mustFindTestObject(t, g, "network.data processor")

	if proc.TopLeft.X <= tower.TopLeft.X+tower.Width {
		t.Fatalf("expected network.'cell tower' -> network.'data processor' horizontal inside direction: right; tower=%v (w=%.0f) proc=%v",
			tower.TopLeft, tower.Width, proc.TopLeft)
	}
}

func TestPerpHierarchicalContainersSkipsCyclesAndRespectsAspectGuard(t *testing.T) {
	ctx := context.Background()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Cyclic interior must not be eligible even if laid out vertically under direction: right.
	cyclicScript := `direction: right
a -> box.p1
box: {
  p1 -> p2 -> p1
}
`
	gc, _, err := d2compiler.Compile("", strings.NewReader(cyclicScript), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := gc.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	inC, err := newSeedInput(ctx, gc)
	if err != nil {
		t.Fatal(err)
	}
	// Place p1 above p2 artificially to verify acyclicity filter rejects it.
	for _, n := range inC.graph.Nodes {
		n.TopLeft = geo.NewPoint(0, 0)
	}
	for o, id := range inC.bindings.objectIDs {
		for _, n := range inC.graph.Nodes {
			if n.ID == id {
				switch o.AbsID() {
				case "box":
					n.TopLeft = geo.NewPoint(200, 0)
					n.Width, n.Height = 200, 400
				case "box.p1":
					n.TopLeft = geo.NewPoint(250, 60)
				case "box.p2":
					n.TopLeft = geo.NewPoint(250, 260)
				}
			}
		}
	}
	_, authoredNears, fixedSize := directedScopeInputs(gc, inC)
	if got := perpHierarchicalContainers(inC.graph, authoredNears, fixedSize); len(got) != 0 {
		t.Fatalf("expected cyclic container to be ineligible, got %v", got)
	}

	// 2. Long horizontal chain feeding a tall vertical 4-node container: turning
	// the container horizontal would push aspect ratio well past 2.5, so the
	// guard must keep the balanced vertical container.
	longScript := `direction: right
s1: Service One
s2: Service Two
s3: Service Three
s4: Service Four
s1 -> s2 -> s3 -> s4 -> db.p1
db: {
  p1: Primary Storage Node
  p2: Secondary Replica Node
  p3: Tertiary Archive Node
  p4: Cold Backup Node
  p1 -> p2 -> p3 -> p4
}
`
	gl, _, err := d2compiler.Compile("", strings.NewReader(longScript), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := gl.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	inL, err := newSeedInput(ctx, gl)
	if err != nil {
		t.Fatal(err)
	}
	bestL, err := runLocalSeeds(ctx, inL, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Force db vertical in baseL if seed chose horizontal, then test considerAlignedHierarchicalContainers.
	declOrder, authoredNearsL, fixedSizeL := directedScopeInputs(gl, inL)
	if len(perpHierarchicalContainers(bestL.graph, authoredNearsL, fixedSizeL)) > 0 {
		outL, err := considerAlignedHierarchicalContainers(ctx, gl, inL, bestL, bestL, declOrder, authoredNearsL, fixedSizeL, true)
		if err != nil {
			t.Fatal(err)
		}
		if ar := graphAspect(outL.graph); ar > 2.5 && ar > graphAspect(bestL.graph)+0.05 {
			t.Fatalf("aspect ratio guard failed to reject extreme 1D sprawl: before=%.2f after=%.2f",
				graphAspect(bestL.graph), ar)
		}
	}
}

func TestPerpHierarchicalContainersDetectsReversedAndInvisibleBoundaryFlows(t *testing.T) {
	ctx := t.Context()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}

	buildGraph := func(script string) (*d2graph.Graph, seedInput) {
		g, _, err := d2compiler.Compile("", strings.NewReader(script), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
			t.Fatal(err)
		}
		in, err := newSeedInput(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		return g, in
	}

	nodeByAbsID := func(g *d2graph.Graph, in seedInput, absID string) *layoutgraph.Node {
		for o, id := range in.bindings.objectIDs {
			if o.AbsID() == absID {
				for _, n := range in.graph.Nodes {
					if n.ID == id {
						return n
					}
				}
			}
		}
		t.Fatalf("node %q not found", absID)
		return nil
	}

	t.Run("detects-180-degree-reversed-internal-dag", func(t *testing.T) {
		script := `direction: right
ext -> box.a
box: {
  a -> b
  b -> c
}
`
		g, in := buildGraph(script)
		nodeByAbsID(g, in, "ext").TopLeft = geo.NewPoint(0, 100)
		box := nodeByAbsID(g, in, "box")
		box.TopLeft = geo.NewPoint(200, 0)
		box.Width, box.Height = 500, 200
		// Place a -> b -> c flowing 180 degrees backwards (right-to-left) inside direction: right.
		nodeByAbsID(g, in, "box.a").TopLeft = geo.NewPoint(580, 70)
		nodeByAbsID(g, in, "box.b").TopLeft = geo.NewPoint(410, 70)
		nodeByAbsID(g, in, "box.c").TopLeft = geo.NewPoint(240, 70)

		_, authoredNears, fixedSize := directedScopeInputs(g, in)
		got := perpHierarchicalContainers(in.graph, authoredNears, fixedSize)
		if got[box.ID] != geo.Right {
			t.Fatalf("expected 180-degree reversed internal DAG to be flagged with geo.Right, got %v", got)
		}

		// Negative control: forward-aligned left-to-right flow must NOT be flagged.
		nodeByAbsID(g, in, "box.a").TopLeft = geo.NewPoint(240, 70)
		nodeByAbsID(g, in, "box.b").TopLeft = geo.NewPoint(410, 70)
		nodeByAbsID(g, in, "box.c").TopLeft = geo.NewPoint(580, 70)
		if gotFwd := perpHierarchicalContainers(in.graph, authoredNears, fixedSize); len(gotFwd) != 0 {
			t.Fatalf("expected forward-aligned internal DAG not to be flagged, got %v", gotFwd)
		}
	})

	t.Run("detects-invisible-cross-boundary-flow", func(t *testing.T) {
		script := `direction: right
ext -> box.a: { style.opacity: 0 }
box: {
  a -> b
  b -> c
}
`
		g, in := buildGraph(script)
		nodeByAbsID(g, in, "ext").TopLeft = geo.NewPoint(0, 100)
		box := nodeByAbsID(g, in, "box")
		box.TopLeft = geo.NewPoint(200, 0)
		box.Width, box.Height = 220, 420
		// Place a -> b -> c perpendicular (top-to-bottom) inside direction: right.
		nodeByAbsID(g, in, "box.a").TopLeft = geo.NewPoint(250, 60)
		nodeByAbsID(g, in, "box.b").TopLeft = geo.NewPoint(250, 180)
		nodeByAbsID(g, in, "box.c").TopLeft = geo.NewPoint(250, 300)

		_, authoredNears, fixedSize := directedScopeInputs(g, in)
		got := perpHierarchicalContainers(in.graph, authoredNears, fixedSize)
		if got[box.ID] != geo.Right {
			t.Fatalf("expected container fed by invisible cross-boundary edge to be flagged with geo.Right, got %v", got)
		}

		// Negative control: container with zero cross-boundary edges must NOT be flagged.
		disconnectedScript := `direction: right
ext
box: {
  a -> b
  b -> c
}
`
		gd, inD := buildGraph(disconnectedScript)
		nodeByAbsID(gd, inD, "ext").TopLeft = geo.NewPoint(0, 100)
		boxD := nodeByAbsID(gd, inD, "box")
		boxD.TopLeft = geo.NewPoint(200, 0)
		boxD.Width, boxD.Height = 220, 420
		nodeByAbsID(gd, inD, "box.a").TopLeft = geo.NewPoint(250, 60)
		nodeByAbsID(gd, inD, "box.b").TopLeft = geo.NewPoint(250, 180)
		nodeByAbsID(gd, inD, "box.c").TopLeft = geo.NewPoint(250, 300)
		_, authoredNearsD, fixedSizeD := directedScopeInputs(gd, inD)
		if gotD := perpHierarchicalContainers(inD.graph, authoredNearsD, fixedSizeD); len(gotD) != 0 {
			t.Fatalf("expected disconnected container without boundary flow not to be flagged, got %v", gotD)
		}
	})
}

// A container with shape: hierarchy and no direction ranks its connections
// down, so the trial that turns a container to run with the one around it
// leaves it alone, as it leaves one with a direction written. In the first
// diagram bed, inside a garden that runs left, is the only scope with the
// keyword. In the second the diagram has it too, and bay, inside a plot that
// runs up, holds the one connection of a scope with it. The trial turned bed
// and bay to run with the container round them.
func TestAlignedContainersLeaveKeywordScopes(t *testing.T) {
	skipSlowUnderRace(t, 14)
	t.Parallel()
	sources := []boundSource{
		{"no scope bound", []string{
			"garden.direction: left",
			"garden.ivy", "garden.ash", "garden.leek",
			"garden.bed.shape: hierarchy", "garden.bed.yew", "garden.bed.kale",
			"garden.bed.yew -> garden.bed.kale",
			"garden.leek -> garden.ivy",
			"garden.ash <-> garden.ivy",
			"garden.bed.kale -> garden.ivy",
			"garden.leek <-> garden.ivy",
			"garden.bed.kale -> garden.ivy",
		}, []string{"garden", "ivy", "ash", "leek", "bed", "yew", "kale"}},
		{"scopes bound", []string{
			"shape: hierarchy",
			"plot.direction: up",
			"plot.sage", "plot.rye", "plot.bean",
			"plot.ivy.shape: hierarchy", "plot.ivy.moss", "plot.ivy.corn",
			"plot.bay.shape: hierarchy", "plot.bay.elm", "plot.bay.fern",
			"plot.bay.elm -> plot.bay.fern",
			"kale",
			"plot.sage -> kale",
			"plot.ivy.moss -> plot.bay.elm",
			"kale -> plot.bay.fern",
			"plot.bay.fern -> plot.bean",
			"kale -- plot.rye",
			"plot.rye -- plot.bay.fern",
		}, []string{"plot", "sage", "rye", "bean", "ivy", "moss", "corn", "bay", "elm", "fern", "kale"}},
	}
	for _, s := range sources {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				requireKeywordScopesRanked(t, compileAndLayoutNestedTALA(t, source))
			})
		}
	}
}
