package layoutgraph

import (
	"math"
	"testing"
)

func TestCostWeightBits(t *testing.T) {
	// These values participate in layout scoring, so changing their declaration
	// must not change their float64 representation.
	tests := []struct {
		name string
		got  float64
		want float64
	}{
		{name: "turn", got: turnPenaltyMultiplier, want: math.Pow(50.0/100.0, 3)},
		{name: "center port", got: centerPortMultiplier, want: math.Pow(35.0/100.0, 3)},
		{name: "crossing", got: CrossingCostWeight, want: math.Pow(48.0/100.0, 3)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if math.Float64bits(test.got) != math.Float64bits(test.want) {
				t.Fatalf("weight bits = %016x, want %016x", math.Float64bits(test.got), math.Float64bits(test.want))
			}
		})
	}
}

func TestOpenSideRange(t *testing.T) {
	tests := []struct {
		name           string
		lo, hi         float64
		wantLo, wantHi float64
	}{
		{name: "standard_span", lo: 60, hi: 104, wantLo: 62.2, wantHi: 101.8},
		{name: "negative_coords", lo: -100, hi: 100, wantLo: -90, wantHi: 90},
		{name: "zero_span", lo: 50, hi: 50, wantLo: 50, wantHi: 50},
		{name: "inverted_span", lo: 80, hi: 40, wantLo: 80, wantHi: 40},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotLo, gotHi := OpenSideRange(tc.lo, tc.hi)
			if math.Abs(gotLo-tc.wantLo) > 1e-9 || math.Abs(gotHi-tc.wantHi) > 1e-9 {
				t.Fatalf("OpenSideRange(%v, %v) = (%v, %v), want (%v, %v)", tc.lo, tc.hi, gotLo, gotHi, tc.wantLo, tc.wantHi)
			}
		})
	}
}
