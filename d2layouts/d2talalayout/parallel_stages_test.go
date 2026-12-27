package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/lib/geo"
)

// The two lateral handoffs both run from the first stage to the second.
// Neither one requires placing a whole frame below its neighbor.
const parallelStageFlow = `
g1: ""
g3: ""
g2: ""
s -> g1.a -> g1.b -> t
s -> g2.c -> g2.d -> t
s -> g3.e -> g3.f -> t
g1.a -> g2.d
g3.f <- g2.c
`

func TestParallelStages(t *testing.T) {
	for _, mode := range []string{"", "layout: hierarchical", "layout: hierarchical\ng1.layout: hierarchical\ng2.layout: hierarchical\ng3.layout: hierarchical"} {
		diagram, _ := compileAuditDiagram(t, mode+parallelStageFlow)
		if len(diagram.Connections) != 11 {
			t.Fatalf("lost a connection with %q", mode)
		}
		centers := map[string]geo.Point{}
		for _, n := range diagram.Shapes {
			centers[n.ID] = geo.Point{X: float64(n.Pos.X) + float64(n.Width)/2, Y: float64(n.Pos.Y) + float64(n.Height)/2}
		}
		for _, row := range [][]string{{"g1.a", "g2.c", "g3.e"}, {"g1.b", "g2.d", "g3.f"}} {
			for _, name := range row[1:] {
				if math.Abs(centers[name].Y-centers[row[0]].Y) > 1 {
					t.Fatalf("staggered stage %v in %q: %v", row, mode, centers)
				}
			}
			x, y, z := centers[row[0]].X, centers[row[1]].X, centers[row[2]].X
			if !(min(x, z) < y && y < max(x, z)) {
				t.Fatalf("the middle chain needs a free track on either side: %v", centers)
			}
		}
		ports := map[geo.Point]bool{}
		turns := 0
		for _, e := range diagram.Connections {
			turns += len(e.Route) - 2
			for _, p := range []*geo.Point{e.Route[0], e.Route[len(e.Route)-1]} {
				if ports[*p] {
					t.Fatalf("shared terminal at %v with %q", p, mode)
				}
				ports[*p] = true
			}
		}
		if turns > 8 {
			t.Errorf("got %d turns, want at most one per outer fan branch and two per transfer", turns)
		}
	}
}

func TestParallelStageCandidate(t *testing.T) {
	const deeper = `
A: Alpha
B: Beta
C: Gamma
D: Delta
E: Epsilon
s -> A.x -> A.y -> A.z -> t
s -> B.x -> B.y -> B.z -> t
s -> C.x -> C.y -> C.z -> t
s -> D.x -> D.y -> D.z -> t
s -> E.x -> E.y -> E.z -> t
A.x -> B.y
B.y -> C.z
D.y <- C.x
D.y -> E.z
C.y.height: 90
`
	g := compileAuditGraph(t, deeper)
	trial, err := hierarchy.ParallelStageCandidate(t.Context(), g)
	if err != nil || trial == nil {
		t.Fatalf("missing parallel stages: %v", err)
	}
	for i, n := range trial.Nodes {
		if g.Nodes[i].TopLeft != nil || n.TopLeft == nil {
			t.Fatal("candidate must place a private copy")
		}
	}
	var ports []geo.Point
	for _, e := range trial.Edges {
		_, b, _ := e.DirectedEndpoints()
		if b.Container == nil {
			tip := e.Points[len(e.Points)-1]
			for _, p := range ports {
				if math.Hypot(tip.X-p.X, tip.Y-p.Y) < 16 {
					t.Fatalf("crowded arrivals at %v and %v", tip, p)
				}
			}
			ports = append(ports, *tip)
		}
	}
	if len(ports) != 5 {
		t.Fatalf("expected five arrivals, got %d", len(ports))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := hierarchy.ParallelStageCandidate(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v on canceled trial", err)
	}
}

func TestParallelStagesRejectIncompatibleConstraints(t *testing.T) {
	for name, source := range map[string]string{
		"back edge":       strings.Replace(parallelStageFlow, "g1.a -> g2.d", "g1.b -> g2.c", 1),
		"same stage":      strings.Replace(parallelStageFlow, "g1.a -> g2.d", "g1.a -> g2.c", 1),
		"cycle of frames": parallelStageFlow + "g1.a -> g3.f",
		"extra leaf":      parallelStageFlow + "g2.note",
		"fixed frame":     parallelStageFlow + "g2.height: 300",
		"labeled edge":    parallelStageFlow + "(g1.a -> g2.d)[0]: transfer",
		"duplicate":       parallelStageFlow + "g1.a -> g2.d",
		"short circuit":   parallelStageFlow + "g1.a -> t",
	} {
		t.Run(name, func(t *testing.T) {
			trial, err := hierarchy.ParallelStageCandidate(t.Context(), compileAuditGraph(t, source))
			if err != nil || trial != nil {
				t.Fatalf("unexpected trial %v, error %v", trial != nil, err)
			}
		})
	}
}

// With twenty arrivals on each side, the outer port is 152px from
// center. A 336px hub leaves 16px at the corner but falls short of 5%.
func TestParallelStagesTallHubMargins(t *testing.T) {
	var chains strings.Builder
	for i := range 40 {
		fmt.Fprintf(&chains, "s -> lane%d.a -> lane%d.b -> t\n", i, i)
	}
	chains.WriteString("lane0.a -> lane1.b\n")
	for _, height := range []int{336, 340} {
		src := chains.String() + fmt.Sprintf("s.height: %d\nt.height: %d\n", height, height)
		trial, err := hierarchy.ParallelStageCandidate(t.Context(), compileAuditGraph(t, src))
		if err != nil || (trial != nil) != (height == 340) {
			t.Fatalf("height %d: got candidate %v, error %v", height, trial != nil, err)
		}
	}
}
