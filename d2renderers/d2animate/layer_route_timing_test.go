package d2animate

import "testing"

func TestLayerRouteTimingHoldsAtWaypoints(t *testing.T) {
	timing := NewLayerRouteTiming(3, 900)
	if got := timing.DurationMS(); got != 1400 {
		t.Fatalf("route duration = %d ms, want 1400 ms", got)
	}
	for _, test := range []struct {
		elapsed  float64
		leg      int
		progress float64
	}{
		{150, 0, 0.5},
		{300, 0, 1},
		{425, 0, 1},
		{549, 0, 1},
		{550, 1, 0},
		{700, 1, 0.5},
		{975, 1, 1},
		{1100, 2, 0},
		{1250, 2, 0.5},
		{1400, 2, 1},
	} {
		leg, progress := timing.Sample(test.elapsed)
		if leg != test.leg || progress != test.progress {
			t.Errorf("at %g ms = (%d, %g), want (%d, %g)", test.elapsed, leg, progress, test.leg, test.progress)
		}
	}
}

func TestLayerRouteTimingPreservesSingleLegAndDisabledMotion(t *testing.T) {
	timing := NewLayerRouteTiming(1, 600)
	if got := timing.DurationMS(); got != 600 {
		t.Fatalf("single-leg duration = %d ms, want 600 ms", got)
	}
	if leg, progress := timing.Sample(450); leg != 0 || progress != 0.75 {
		t.Fatalf("single-leg sample = (%d, %g), want (0, 0.75)", leg, progress)
	}
	for _, timing := range []LayerRouteTiming{NewLayerRouteTiming(3, 0), NewLayerRouteTiming(0, 600)} {
		if got := timing.DurationMS(); got != 0 {
			t.Errorf("disabled or empty route duration = %d ms, want 0", got)
		}
	}
}

func TestLayerRouteTimingPreservesFractionalLegs(t *testing.T) {
	timing := NewLayerRouteTiming(3, 1)
	start, duration := timing.Leg(1)
	if start <= 250 || duration <= 0 || duration >= 1 {
		t.Fatalf("second leg = (%g, %g) ms, want a positive fractional move", start, duration)
	}
	if leg, progress := timing.Sample(start + duration/2); leg != 1 || progress <= 0 || progress >= 1 {
		t.Fatalf("second leg sample = (%d, %g), want an intermediate camera pose", leg, progress)
	}
}
