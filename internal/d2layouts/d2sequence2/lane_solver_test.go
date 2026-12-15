package sequencediagram

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestBalanceBetweenFixedActors(t *testing.T) {
	// Two individually balanced runs meet at actor 3. The 2 -> 4
	// message spans the divide and still needs its full width.
	bounds := make([][]laneConstraint, 7)
	for _, c := range []laneConstraint{{0, 3, 420}, {3, 6, 420}, {2, 4, 340}} {
		bounds[c.to] = append(bounds[c.to], c)
	}
	side := make([]float64, len(bounds))
	got := laneCenters(side, side, bounds, 16, 100, true)
	if got[0] != 0 || got[3] != 420 || got[6] != 840 || got[4]-got[2] < 340 || got[1] <= 100 {
		t.Fatalf("balancing violated constraints or left all whitespace on one side: %v", got)
	}
}

// Exercise mixtures of adjacent and spanning constraints, including odd
// widths, activations, fractional strokes and messages in a different order.
func TestBalancedLanesPreserveEveryMinimum(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 50))
	const epsilon = 1e-6
	for trial := 0; trial < 3000; trial++ {
		n := 3 + r.IntN(14)
		left, right := make([]float64, n), make([]float64, n)
		in := make([][]laneConstraint, n)
		for i := range n {
			left[i], right[i] = float64(r.IntN(240))/2, float64(r.IntN(240))/2
		}
		for range 3 * n {
			j := 1 + r.IntN(n-1)
			in[j] = append(in[j], laneConstraint{r.IntN(j), j, float64(r.IntN(5000)) / 4})
		}
		step := float64(r.IntN(123))
		base := laneCenters(left, right, in, 16, step, false)
		got := laneCenters(left, right, in, 16, step, true)
		if got[0] != base[0] || got[n-1] != base[n-1] {
			t.Fatalf("trial %d changed width: %v -> %v", trial, base, got)
		}
		for j := 1; j < n; j++ {
			if got[j]-got[j-1]+epsilon < math.Max(step, right[j-1]+left[j]+16) {
				t.Fatalf("trial %d overlaps lanes %d and %d: %v", trial, j-1, j, got)
			}
			for _, c := range in[j] {
				if got[j]-got[c.from]+epsilon < c.distance {
					t.Fatalf("trial %d violated %+v: %v", trial, c, got)
				}
			}
			slices.Reverse(in[j])
		}
		if !slices.Equal(got, laneCenters(left, right, in, 16, step, true)) {
			t.Fatalf("trial %d depends on constraint order", trial)
		}
	}
}
