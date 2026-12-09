package d2talalayout

import (
	"testing"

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
		"corner arrival":      func(m *alternativeMeasure) { m.corners++ },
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
