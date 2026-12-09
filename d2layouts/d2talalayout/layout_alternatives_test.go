package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

func TestPlacementSavingsPreserveReadingOrderAndClearance(t *testing.T) {
	ordinary := alternativeMeasure{Metrics: quality.Metrics{InteriorCrossings: 5}, bends: 26, wire: 1000, area: 10000}
	trial := ordinary
	trial.InteriorCrossings, trial.wire = 3, 875
	if !trial.improves(ordinary) {
		t.Fatal("expected a shorter drawing with fewer crossings to qualify")
	}
	for name, mutate := range map[string]func(*alternativeMeasure){
		"reversed dependency": func(m *alternativeMeasure) { m.backward++ },
		"obscured caption":    func(m *alternativeMeasure) { m.TextOcclusions++ },
		"corner arrival":      func(m *alternativeMeasure) { m.corners = map[layoutgraph.EntityID][2]float64{1: {6, 0}} },
		"coincident tips":     func(m *alternativeMeasure) { m.coincident++ },
	} {
		t.Run(name, func(t *testing.T) {
			c := trial
			mutate(&c)
			if c.improves(ordinary) {
				t.Fatal("layout was promoted despite the new defect")
			}
		})
	}
}

func TestAlternativeWidthAtReadingScale(t *testing.T) {
	ordinary := alternativeMeasure{width: 1000, height: 1200, area: 1200000, wire: 5000}
	candidate := alternativeMeasure{width: 1800, height: 330, area: 594000, wire: 3200}
	if candidate.improves(ordinary) {
		t.Fatal("area savings outweighed a near-doubling of the reading width")
	}
	candidate.width = 1200
	candidate.area = candidate.width * candidate.height
	if !candidate.improves(ordinary) {
		t.Fatal("modest width growth should admit a material improvement")
	}
}
