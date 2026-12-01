package d2animate

import (
	"image"
	"math"
	"testing"
)

func TestIsLayerPullback(t *testing.T) {
	out := LayerLeg{}
	in := LayerLeg{Zoom: LayerZoom{Inward: true}}
	if !IsLayerPullback([]LayerLeg{out, out}) {
		t.Fatal("a two-hop return should use the continuous camera")
	}
	for _, route := range [][]LayerLeg{nil, {out}, {out, in}, {in, in}} {
		if IsLayerPullback(route) {
			t.Fatalf("expected ordinary camera for route %+v", route)
		}
	}
}

func TestPullbackUsesOneEasedClock(t *testing.T) {
	for _, point := range []struct {
		progress, local float64
		leg             int
	}{
		{0, 0, 0},
		{0.5, 0.5, 1},
		{1, 1, 2},
	} {
		leg, local := PullbackPosition(3, point.progress)
		if leg != point.leg || local != point.local {
			t.Errorf("position at %g = (%d, %g), want (%d, %g)", point.progress, leg, local, point.leg, point.local)
		}
	}
	leg, local := PullbackPosition(2, 0.5)
	if leg != 1 || local != 0 {
		t.Fatalf("two-hop midpoint = (%d, %g), want the start of the second leg", leg, local)
	}
}

func TestPullbackRetainsCameraVelocityAtWaypoint(t *testing.T) {
	viewport := image.Rect(32, 18, 1132, 668)
	first := image.Rect(776, 238, 990, 320)
	second := image.Rect(655, 200, 980, 380)
	var none image.Rectangle
	wantEndpoint := PullbackPose{LayerPose: LayerPose{Scale: 1, Opacity: 1}}
	wantWaypoint := PullbackPose{LayerPose: LayerPose{Scale: 1, Opacity: 0.55}, Blur: 1.2}
	_, opening := PullbackPoses(viewport, none, first, second, 0)
	arrival, _ := PullbackPoses(viewport, none, first, second, 1)
	_, departure := PullbackPoses(viewport, first, second, none, 0)
	closing, _ := PullbackPoses(viewport, first, second, none, 1)
	if opening != wantEndpoint || closing != wantEndpoint {
		t.Fatalf("endpoints must be opaque and sharp: opening %+v, closing %+v", opening, closing)
	}
	if arrival != wantWaypoint || departure != wantWaypoint {
		t.Fatalf("waypoint must stay in registration and be dimmed and blurred: arrival %+v, departure %+v", arrival, departure)
	}

	const epsilon = 0.000001
	before, _ := PullbackPoses(viewport, none, first, second, 1-epsilon)
	_, after := PullbackPoses(viewport, first, second, none, epsilon)
	for _, axis := range []struct {
		name                    string
		before, midpoint, after float64
	}{
		{"scale", math.Log(before.Scale), 0, math.Log(after.Scale)},
		{"x", before.DX, 0, after.DX},
		{"y", before.DY, 0, after.DY},
	} {
		a := (axis.midpoint - axis.before) / epsilon
		b := (axis.after - axis.midpoint) / epsilon
		if math.Abs(a-b) > 0.03 {
			t.Errorf("%s camera velocity jumps at the waypoint: %g to %g", axis.name, a, b)
		}
		if axis.name == "scale" && (a >= 0 || b >= 0) {
			t.Errorf("camera does not pull back through the waypoint: %g to %g", a, b)
		}
	}
}
