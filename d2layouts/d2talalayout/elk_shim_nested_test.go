package d2talalayout

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSupportsNestedStylesAllowsLeafModifiersButRejectsContainerModifiers(t *testing.T) {
	check := func(name, src string, wantNested, wantRefine bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := supportsNestedStyles(g); got != wantNested {
				t.Fatalf("supportsNestedStyles = %v, want %v", got, wantNested)
			}
			if got := supportsRefinementStyles(g); got != wantRefine {
				t.Fatalf("supportsRefinementStyles = %v, want %v", got, wantRefine)
			}
		})
	}

	check("leaf style.multiple", "a: { style.multiple: true }\nb\na -> b", true, false)
	check("leaf style.3d", "a: { style.3d: true }\nb\na -> b", true, false)
	check("container style.multiple rejected", "box: { style.multiple: true; a -> b }", false, false)
	check("container style.3d rejected", "box: { style.3d: true; a -> b }", false, false)
	check("style.border-radius", "a: { style.border-radius: 10 }\nb\na -> b", false, false)
	check("tooltip", "a: { tooltip: hi }\nb\na -> b", false, false)
	check("style.shadow", "a: { style.shadow: true }\nb\na -> b", false, false)
	check("plain", "a -> b", true, true)
}

func TestElkShimNestedHierarchyEliminatesVoidCrossingsAndTitleOcclusion(t *testing.T) {
	const source = `network: {
  cell tower: {
    satellites: {
      shape: stored_data
      style.multiple: true
      width: 140
    }
    transmitter: { width: 140 }
    satellites -> transmitter: send {}
    satellites -> transmitter: send {}
    satellites -> transmitter: send {}
  }

  online portal: ONLINE PORTALLLL {
    ui: { shape: hexagon }
  }

  data processor: {
    storage: {
      shape: cylinder
      style.multiple: true
    }
  }

  cell tower.transmitter -> data processor.storage: phone logs
}

user: {
  shape: person
  width: 130
}

user -> network.cell tower: make call
user -> network.online portal.ui: access {
  style.stroke-dash: 3
}

api server -> network.online portal.ui: display
api server -> logs: persist
logs: { shape: page; style.multiple: true }

network.data processor -> api server
`
	g, _, err := d2compiler.Compile("elk_shim.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := DefaultLayout(t.Context(), g); err != nil {
		t.Fatal(err)
	}

	var networkW, networkH float64
	var towerRight float64
	var portalBox geo.Box
	var portalLabelBox geo.Box
	var storageTopY, logsTopY float64
	var sawStorage, sawLogs bool
	for _, o := range g.Objects {
		switch o.AbsID() {
		case "network":
			networkW, networkH = o.Width, o.Height
		case "network.cell tower":
			towerRight = o.TopLeft.X + o.Width
		case "network.online portal":
			portalBox = geo.Box{TopLeft: o.TopLeft, Width: o.Width, Height: o.Height}
			if o.LabelPosition == nil {
				t.Fatalf("missing label position for network.online portal")
			}
			pos := label.FromString(*o.LabelPosition)
			tl := pos.GetPointOnBox(&portalBox, float64(label.PADDING), float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height))
			portalLabelBox = geo.Box{TopLeft: tl, Width: float64(o.LabelDimensions.Width), Height: float64(o.LabelDimensions.Height)}
		case "network.data processor.storage":
			storageTopY, sawStorage = o.TopLeft.Y, true
		case "logs":
			logsTopY, sawLogs = o.TopLeft.Y, true
		}
	}

	// Nested placement shrinks network width from 1039px (ordinary void) to ~628px.
	if networkW == 0 || networkW > 750 || networkH > 950 {
		t.Fatalf("expected compact network container without 292px void, got %.0fx%.0f", networkW, networkH)
	}

	// Zero interior edge crossings across ALL routed connections (including parallel fans).
	strictInteriorCross := func(a, b, c, d *geo.Point) bool {
		if a.Equals(c) || a.Equals(d) || b.Equals(c) || b.Equals(d) {
			return false
		}
		return (geo.Segment{Start: a, End: b}).Intersects(geo.Segment{Start: c, End: d})
	}
	for i := 0; i < len(g.Edges); i++ {
		for j := i + 1; j < len(g.Edges); j++ {
			e1, e2 := g.Edges[i], g.Edges[j]
			for a := 1; a < len(e1.Route); a++ {
				for b := 1; b < len(e2.Route); b++ {
					if strictInteriorCross(e1.Route[a-1], e1.Route[a], e2.Route[b-1], e2.Route[b]) {
						t.Fatalf("unexpected crossing between %s and %s: (%v->%v) vs (%v->%v)",
							e1.AbsID(), e2.AbsID(), e1.Route[a-1], e1.Route[a], e2.Route[b-1], e2.Route[b])
					}
				}
			}
		}
	}

	// Verify style.multiple non-rectangular endpoints terminate on their extruded
	// top border (TopLeft.Y - 10) rather than being pulled inward by double tracing.
	if !sawStorage || !sawLogs {
		t.Fatalf("missing expected style.multiple shapes: storage=%v logs=%v", sawStorage, sawLogs)
	}
	for _, e := range g.Edges {
		end := e.Route[len(e.Route)-1]
		switch e.Dst.AbsID() {
		case "network.data processor.storage":
			if end.Y > storageTopY-8 {
				t.Fatalf("phone logs -> storage ended at y=%.1f (base TopLeft.Y=%.1f); expected extruded multiple border <= %.1f", end.Y, storageTopY, storageTopY-8)
			}
		case "logs":
			if end.Y > logsTopY-8 {
				t.Fatalf("persist -> logs ended at y=%.1f (base TopLeft.Y=%.1f); expected extruded multiple border <= %.1f", end.Y, logsTopY, logsTopY-8)
			}
		}
	}

	// The movable "make call" caption switches sides during the title
	// repair. Its former position must not pin the access leg to the portal.
	var sawAccess bool
	for _, e := range g.Edges {
		if e.Src.AbsID() != "user" || e.Dst.AbsID() != "network.online portal.ui" {
			continue
		}
		sawAccess = true
		if len(e.Route) != 3 || e.Route[0].X != e.Route[1].X || e.Route[1].Y != e.Route[2].Y {
			t.Fatalf("expected a one-bend access route, got %v", e.Route)
		}
		x := e.Route[0].X
		if x <= towerRight || x >= portalBox.TopLeft.X || math.Abs(x-(towerRight+portalBox.TopLeft.X)/2) > 1 {
			t.Fatalf("access leg at x=%.1f should be centered between tower and portal [%.1f, %.1f]", x, towerRight, portalBox.TopLeft.X)
		}
	}
	if !sawAccess {
		t.Fatal("missing access edge")
	}

	// No edge may enter ONLINE PORTALLLL's horizontally padded title box or graze
	// inside its right corner wall.
	if portalLabelBox.TopLeft == nil {
		t.Fatalf("failed to compute ONLINE PORTALLLL label box")
	}
	left := math.Max(portalBox.TopLeft.X, portalLabelBox.TopLeft.X-float64(label.PADDING))
	right := math.Min(portalBox.TopLeft.X+portalBox.Width, portalLabelBox.TopLeft.X+portalLabelBox.Width+float64(label.PADDING))
	top, bottom := portalLabelBox.TopLeft.Y, portalLabelBox.TopLeft.Y+portalLabelBox.Height
	for _, e := range g.Edges {
		for i := 1; i < len(e.Route); i++ {
			a, b := e.Route[i-1], e.Route[i]
			if math.Max(a.X, b.X) > left && math.Min(a.X, b.X) < right &&
				math.Max(a.Y, b.Y) > top && math.Min(a.Y, b.Y) < bottom {
				t.Fatalf("edge %s enters padded ONLINE PORTALLLL title [%.1f..%.1f, %.1f..%.1f] at %v->%v",
					e.AbsID(), left, right, top, bottom, a, b)
			}
		}
	}
}
