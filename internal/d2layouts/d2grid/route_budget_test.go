package d2grid

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// Add independent rows with one horizontal call each.
func addIndependentRows(p *Placement, count int) {
	for range count {
		y := p.gd.height
		a := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(0, y), 70, 120)}
		b := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(240, y), 70, 120)}
		p.gd.objects = append(p.gd.objects, a, b)
		p.direct = append(p.direct, &d2graph.Edge{Src: a, Dst: b, DstArrow: true})
		p.gd.height += 150
	}
}

func routeRows(p *Placement) {
	for _, e := range p.direct {
		if len(e.Route) == 0 {
			y := e.Src.Center().Y
			e.Route = geo.Route{{X: 70, Y: y}, {X: 240, Y: y}}
		}
	}
}

// The first link needs a lane above or below a third cell. Independent
// rows must not disable the repair. Put the obstacle last to catch scans
// that only check a prefix of the cells.
func TestGridIndependentRows(t *testing.T) {
	for _, rows := range []int{1, 32, 33, 64, 65} {
		p := &Placement{gd: &gridDiagram{width: 310}}
		addIndependentRows(p, rows)
		obstacle := geo.NewBox(geo.NewPoint(130, 40), 40, 40)
		p.gd.objects = append(p.gd.objects, &d2graph.Object{Box: obstacle})
		p.moveTips = p.gd.canMoveTips(t.Context(), &d2graph.Graph{Edges: p.direct}, p.direct)
		routeRows(p)
		p.finishRoutes(nil)
		if path := p.direct[0].Route; throughCell(path, obstacle) {
			t.Errorf("%d rows: path %s still passes through the blocking cell", rows, geo.Points(path).ToString())
		}
	}
}

// A caption covering a return wire still needs to move when other rows
// have unrelated connections.
func TestGridCaptionInIndependentRow(t *testing.T) {
	plan := oppositeCalls(70)
	p := &Placement{gd: &gridDiagram{width: 310, height: 150, objects: plan.objects}, direct: plan.edges}
	addIndependentRows(p, 63)
	routeRows(p)
	p.checkCaptions(nil)
	labels := routeLabels(p.direct, 2)
	if len(labels) != 2 {
		t.Fatal("lost a caption")
	}
	for _, m := range labels {
		if m.coversWire(m.original, p.direct) {
			t.Errorf("%q still covers a neighboring wire", m.edge.Label.Value)
		}
	}
}

func TestGridInspectionBudget(t *testing.T) {
	gd := &gridDiagram{objects: make([]*d2graph.Object, 512)}
	if !gd.canInspectRoutes(8) {
		t.Fatal("sparse grid lost its route checks")
	}
	for _, links := range []int{0, 512, math.MaxInt} {
		if gd.canInspectRoutes(links) {
			t.Errorf("accepted %d links against %d cells", links, len(gd.objects))
		}
	}
}
