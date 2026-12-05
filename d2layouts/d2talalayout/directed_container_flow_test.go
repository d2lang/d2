package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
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
