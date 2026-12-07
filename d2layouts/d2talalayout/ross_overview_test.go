package d2talalayout

import (
	"math"
	"sort"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

func TestRossOverviewWorkflowBanksAndSeparatedRotorPorts(t *testing.T) {
	const source = `direction: down

title: {
  label: ROSS - Workflow
  near: top-center
  shape: text
  style: {
    font-size: 28
    bold: true
  }
}

elementos: Element Definition {
  style: {
    border-radius: 10
  }
  material: Material {
    tooltip: "Mechanical properties"
    link: https://example.com/material.svg
  }
  shaft: ShaftElement {
    tooltip: "Shaft elements"
    link: https://example.com/shaft.svg
  }
  disk: DiskElement {
    tooltip: "Rigid disks"
    link: https://example.com/disk.svg
  }
  bearing: BearingElement {
    tooltip: "Bearings"
    link: https://example.com/bearing.svg
  }
  seal: SealElement {
    tooltip: "Seals"
    link: https://example.com/seal.svg
  }
  pointmass: PointMass {
    tooltip: "Concentrated masses"
    link: https://example.com/pointmass.svg
  }
  coupling: CouplingElement {
    tooltip: "Coupling between shafts"
    link: https://example.com/coupling.svg
  }
  gear: GearElement {
    tooltip: "Gears with mesh forces"
    link: https://example.com/gear.svg
  }
  material -> shaft
  material -> disk
}

rotor: Rotor {
  tooltip: "Assembly"
  link: https://example.com/rotor.svg
  style: {
    font-size: 18
    bold: true
    border-radius: 10
  }
}

multirotor: MultiRotor {
  tooltip: "Multiple rotors"
  link: https://example.com/multirotor.svg
  style: {
    border-radius: 10
  }
}

elementos.shaft -> rotor
elementos.disk -> rotor
elementos.bearing -> rotor
elementos.seal -> rotor
elementos.pointmass -> rotor
elementos.coupling -> rotor
elementos.coupling -> multirotor
elementos.gear -> multirotor
rotor -> multirotor: coupling {
  style.stroke-dash: 5
}

analises: Analyses {
  link: https://example.com/analises.svg
  style.border-radius: 10
  estatica: run_static() { tooltip: "Static" }
  modal: run_modal() { tooltip: "Modal" }
  campbell: run_campbell() { tooltip: "Campbell" }
  critica: run_critical_speed() { tooltip: "Critical speeds" }
  ucs: run_ucs() { tooltip: "UCS" }
  level1: run_level1() { tooltip: "Level 1" }
  freq: run_freq_response() { tooltip: "FRF" }
  unbalance: run_unbalance_response() { tooltip: "Unbalance" }
  tempo: run_time_response() { tooltip: "Time response" }
  hbm: run_harmonic_balance() { tooltip: "HBM" }
  falhas: Fault Analysis { tooltip: "Faults" }
}

rotor -> analises
multirotor -> analises

resultados: Results and Visualization {
  link: https://example.com/resultados.svg
  style.border-radius: 10
  graficos: Interactive Plots (Plotly) { tooltip: "Plots" }
  dados: Numerical Data { tooltip: "Data" }
}

analises -> resultados
`

	g, _, err := compileWithTALA(t, t.Context(), source, 0)
	if err != nil {
		t.Fatalf("compileWithTALA failed: %v", err)
	}

	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatalf("quality.Inspect failed: %v", err)
	}
	if metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.TextOcclusions != 0 || metrics.HiddenTerminals != 0 || metrics.Crossings != 0 {
		for _, e := range g.Edges {
			t.Logf("edge %-32s route=%v", e.AbsID(), e.Route)
		}
		t.Fatalf("unexpected defects: overlaps=%d obstructions=%d occlusions=%d hidden=%d crossings=%.1f",
			metrics.NodeOverlaps, metrics.RouteObstructions, metrics.TextOcclusions, metrics.HiddenTerminals, metrics.Crossings)
	}

	byAbsID := make(map[string]int, len(g.Objects))
	for i, o := range g.Objects {
		byAbsID[o.AbsID()] = i
	}

	// 1. Element Definition: material sits strictly above a single aligned exit row.
	mat := g.Objects[byAbsID["elementos.material"]]
	exitIDs := []string{
		"elementos.shaft", "elementos.disk", "elementos.bearing",
		"elementos.seal", "elementos.pointmass", "elementos.coupling", "elementos.gear",
	}
	baseY := g.Objects[byAbsID[exitIDs[0]]].TopLeft.Y
	for _, id := range exitIDs {
		obj := g.Objects[byAbsID[id]]
		if !(mat.TopLeft.Y+mat.Height < obj.TopLeft.Y) {
			t.Fatalf("expected material (%v) strictly above %s (%v)", mat.TopLeft, id, obj.TopLeft)
		}
		if math.Abs(obj.TopLeft.Y-baseY) > 1 {
			t.Fatalf("expected %s aligned on single exit row (Y=%.1f), got Y=%.1f", id, baseY, obj.TopLeft.Y)
		}
	}

	// 2. Rotor: all 6 incoming edges from elementos.* land on 6 separated top-face ports.
	rotor := g.Objects[byAbsID["rotor"]]
	var rotorTopXs []float64
	for _, e := range g.Edges {
		if e.Dst == rotor && strings.HasPrefix(e.Src.AbsID(), "elementos.") {
			if len(e.Route) < 2 {
				t.Fatalf("edge %s has no route", e.AbsID())
			}
			end := e.Route[len(e.Route)-1]
			if math.Abs(end.Y-rotor.TopLeft.Y) > 2 {
				t.Fatalf("edge %s arrived at %v instead of rotor top face Y=%.1f", e.AbsID(), end, rotor.TopLeft.Y)
			}
			rotorTopXs = append(rotorTopXs, end.X)
		}
	}
	if len(rotorTopXs) != 6 {
		t.Fatalf("expected 6 edges into rotor top face, got %d", len(rotorTopXs))
	}
	sort.Float64s(rotorTopXs)
	for i := 1; i < len(rotorTopXs); i++ {
		if rotorTopXs[i]-rotorTopXs[i-1] < 20 {
			t.Fatalf("crowded or stacked rotor top arrowheads: %v", rotorTopXs)
		}
	}

	// 3. Analyses: 11 leaves in clean left-to-right horizontal reading order (<= 3 rows).
	analisesIDs := []string{
		"analises.estatica", "analises.modal", "analises.campbell", "analises.critica",
		"analises.ucs", "analises.level1", "analises.freq", "analises.unbalance",
		"analises.tempo", "analises.hbm", "analises.falhas",
	}
	rows := make(map[float64]struct{})
	for i, id := range analisesIDs {
		cur := g.Objects[byAbsID[id]]
		rows[math.Round(cur.TopLeft.Y)] = struct{}{}
		if i > 0 {
			prev := g.Objects[byAbsID[analisesIDs[i-1]]]
			if cur.TopLeft.Y < prev.TopLeft.Y-1 || (math.Abs(cur.TopLeft.Y-prev.TopLeft.Y) <= 1 && cur.TopLeft.X <= prev.TopLeft.X) {
				t.Fatalf("analises reading order broken between %s (%v) and %s (%v)", analisesIDs[i-1], prev.TopLeft, id, cur.TopLeft)
			}
		}
	}
	if len(rows) > 3 {
		t.Fatalf("expected analises to pack into <= 3 horizontal rows, got %d rows", len(rows))
	}

	// 4. Results and Visualization: 2 leaves side-by-side in 1 horizontal row.
	graficos := g.Objects[byAbsID["resultados.graficos"]]
	dados := g.Objects[byAbsID["resultados.dados"]]
	if math.Abs(graficos.TopLeft.Y-dados.TopLeft.Y) > 1 || !(graficos.TopLeft.X < dados.TopLeft.X) {
		t.Fatalf("expected resultados children side-by-side in declaration order, got graficos=%v dados=%v", graficos.TopLeft, dados.TopLeft)
	}
}
