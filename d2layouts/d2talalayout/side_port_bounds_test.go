package d2talalayout_test

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

func assertEndpointsInOpenSide(t *testing.T, d *d2target.Diagram, minFrac, maxFrac float64) {
	t.Helper()
	shapes := shapeMap(d)
	const tol = 1.0
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			continue
		}
		endpoints := []struct {
			role string
			id   string
			pt   [2]float64
		}{
			{"src", c.Src, [2]float64{c.Route[0].X, c.Route[0].Y}},
			{"dst", c.Dst, [2]float64{c.Route[len(c.Route)-1].X, c.Route[len(c.Route)-1].Y}},
		}
		for _, ep := range endpoints {
			s, ok := shapes[ep.id]
			if !ok || s.Width <= 1 || s.Height <= 1 {
				continue
			}
			left, top := float64(s.Pos.X), float64(s.Pos.Y)
			right, bottom := left+float64(s.Width), top+float64(s.Height)
			x, y := ep.pt[0], ep.pt[1]
			onTop := math.Abs(y-top) <= tol
			onBottom := math.Abs(y-bottom) <= tol
			onLeft := math.Abs(x-left) <= tol
			onRight := math.Abs(x-right) <= tol
			switch {
			case (onTop || onBottom) && !(onLeft || onRight):
				frac := (x - left) / float64(s.Width)
				if frac < minFrac-1e-4 || frac > maxFrac+1e-4 {
					t.Errorf("%s (%s %s): horizontal port x=%.1f on [%.0f, %.0f] is at %.1f%%, want [%.0f%%, %.0f%%]",
						c.ID, ep.role, ep.id, x, left, right, frac*100, minFrac*100, maxFrac*100)
				}
			case (onLeft || onRight) && !(onTop || onBottom):
				frac := (y - top) / float64(s.Height)
				if frac < minFrac-1e-4 || frac > maxFrac+1e-4 {
					t.Errorf("%s (%s %s): vertical port y=%.1f on [%.0f, %.0f] is at %.1f%%, want [%.0f%%, %.0f%%]",
						c.ID, ep.role, ep.id, y, top, bottom, frac*100, minFrac*100, maxFrac*100)
				}
			case (onTop || onBottom) && (onLeft || onRight):
				t.Errorf("%s (%s %s): port (%.1f, %.1f) landed directly on corner of [%.0f..%.0f, %.0f..%.0f]",
					c.ID, ep.role, ep.id, x, y, left, right, top, bottom)
			}
		}
	}
}

func assertDisconnectDirectionRightInterior(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	assertEndpointsInOpenSide(t, d, 0.25, 0.75)
	shapes := shapeMap(d)
	var topFrac, botFrac float64
	var sawTop, sawBot bool
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			continue
		}
		dst, ok := shapes[c.Dst]
		if !ok || dst.Height <= 0 {
			continue
		}
		end := c.Route[len(c.Route)-1]
		frac := (end.Y - float64(dst.Pos.Y)) / float64(dst.Height)
		switch c.Dst {
		case "c.d":
			topFrac, sawTop = frac, true
			if frac > 0.55 {
				t.Errorf("a.b -> c.d attached at %.1f%% (y=%.0f on [%d,%d]); expected center-preferred route outside container a, not lower corner",
					frac*100, end.Y, dst.Pos.Y, dst.Pos.Y+dst.Height)
			}
		case "e.f":
			botFrac, sawBot = frac, true
			if frac < 0.45 {
				t.Errorf("a.b -> e.f attached at %.1f%% (y=%.0f on [%d,%d]); expected center-preferred route outside container a, not upper corner",
					frac*100, end.Y, dst.Pos.Y, dst.Pos.Y+dst.Height)
			}
		}
	}
	if !sawTop || !sawBot {
		t.Fatalf("missing expected edges: sawTop=%v sawBot=%v", sawTop, sawBot)
	}
	if diff := math.Abs((topFrac + botFrac) - 1.0); diff > 0.05 {
		t.Errorf("disconnect_direction_right attachments are asymmetric: c.d=%.1f%%, e.f=%.1f%%", topFrac*100, botFrac*100)
	}
}

func TestSidePortBounds(t *testing.T) {
	t.Run("disconnect_direction_right_default", func(t *testing.T) {
		const source = `direction: right
a: {b}
c: {d}
e: {f}
a.b -> c.d
a.b -> e.f`
		d := compileDefaultMode(t, source)
		assertDisconnectDirectionRightInterior(t, d)
	})

	t.Run("disconnect_direction_right_compact", func(t *testing.T) {
		const source = `direction: right
a: {b: {width: 39; height: 44}}
c: {d: {width: 40; height: 44}}
e: {f: {width: 37; height: 44}}
a.b -> c.d
a.b -> e.f`
		d := compileDefaultMode(t, source)
		assertDisconnectDirectionRightInterior(t, d)
	})

	t.Run("parallel_bundle_10_edges", func(t *testing.T) {
		source := "direction: down\n" + strings.Repeat("a -> b\n", 10)
		d := compileDefaultMode(t, source)
		assertEndpointsInOpenSide(t, d, 0.05, 0.95)
	})

	t.Run("narrow_node_to_wide_container", func(t *testing.T) {
		const source = `direction: down
clouds: {
  aws: AWS {
    load_balancer -> api
    api -> db
  }
  gcloud: Google Cloud {
    auth -> db
  }
  gcloud -> aws
}
users -> clouds.aws.load_balancer
users -> clouds.gcloud.auth
ci.deploys -> clouds`
		d := compileDefaultMode(t, source)
		assertEndpointsInOpenSide(t, d, 0.05, 0.95)
	})
}
