package d2lib

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridShortLinks(t *testing.T) {
	for _, cols := range []int{1, 2} {
		for _, link := range []string{
			"a -> b", "b -> a", "a <-> b: {style.stroke-width: 4}",
			"a <-> b: {source-arrowhead.shape: diamond; target-arrowhead.shape: diamond}",
		} {
			t.Run(fmt.Sprintf("%d columns/%s", cols, link), func(t *testing.T) {
				d, g := compileSizedGrid(t, fmt.Sprintf("layout: grid {columns: %d; gap: 4}\na; b\n%s", cols, link))
				checkGridRoutes(t, g)
				c := d.Connections[0]
				if len(c.Route) != 2 {
					t.Fatalf("expected a straight arrow, got %v", c.Route)
				}
				a, b := c.Route[0], c.Route[1]
				s, dst := g.Edges[0].EndpointStrokeWidths()
				srcWidth, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
				dstWidth, _ := c.DstArrow.Dimensions(c.StrokeWidth)
				if free := math.Hypot(b.X-a.X, b.Y-a.Y) - (s+dst)/2 - srcWidth - dstWidth; free < c.StrokeWidth {
					t.Fatalf("only %g pixels of shaft between the markers", free)
				}
			})
		}
	}
	// A short link grows only the crossed gutter. Touching cells with no
	// link stay flush even when a caption needs room in the next gutter.
	d, _ := compileSizedGrid(t, "layout: grid {columns: 3; gap: 0}\na; b; c\nb -> c: fetch records")
	a, b, c := shapeByID(t, d, "a"), shapeByID(t, d, "b"), shapeByID(t, d, "c")
	if b.Pos.X != a.Pos.X+a.Width || c.Pos.X-b.Pos.X-b.Width < d.Connections[0].LabelWidth {
		t.Fatalf("unexpected gaps at %v, %v, %v", a.Pos, b.Pos, c.Pos)
	}
}

func TestGridFacingCaptions(t *testing.T) {
	const pair = "layout: grid {columns: 2}\napi -> db: fetch records\n"
	const span = `logs; db; api
layout: grid {
  gap: 4
  map: |
    api db
    logs logs
  |
}
api -> db: fetch customer records
`
	for _, tc := range []struct{ name, source string }{
		{"span", span},
		{"cylinder", pair + "db.shape: cylinder"},
		{"self loop", pair + "db -> db: retry"},
		{"reciprocal", pair + "db -> api: return records"},
		{"parallel", pair + "api -> db: save records"},
		{"combined", span + "db.shape: cylinder\ndb -> db: retry\ndb -> api: return records"},
		{"shared service", `layout: grid {
  gap: 4
  map: |
    api db
    api worker
  |
}
api -> db: fetch customer records
api -> worker: enqueue work`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			var captions []*geo.Box
			for _, c := range d.Connections {
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(p.X, p.Y)
				bounds := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, cell := range g.Objects {
					if cell.Box.Overlaps(*bounds) {
						t.Errorf("caption %q overlaps %s", c.Label, cell.ID)
					}
				}
				for _, caption := range captions {
					if caption.Overlaps(*bounds) {
						t.Errorf("caption %q overlaps another label", c.Label)
					}
				}
				captions = append(captions, bounds)
			}
			if logs := g.Root.Children["logs"]; logs != nil {
				api, db := g.Root.Children["api"], g.Root.Children["db"]
				if logs.TopLeft.X != api.TopLeft.X || logs.TopLeft.X+logs.Width != db.TopLeft.X+db.Width {
					t.Fatal("spanning bar no longer covers the widened tracks")
				}
			}
		})
	}
}

func TestGridRoundedTurnsKeepBothEndsForward(t *testing.T) {
	for _, edge := range []string{"a -> f", "f -> a", "a <-> f"} {
		source := fmt.Sprintf("layout: grid {columns: 3; gap: 8}\na; b; c; d; e; f\n%s: {style.stroke-width: 4; style.border-radius: 64}", edge)
		d, g := compileSizedGrid(t, source)
		c := d.Connections[0]
		last := len(c.Route) - 1
		if last < 2 {
			t.Fatal("expected a turn around the intervening cells")
		}
		from, to := c.ArrowheadAdjustmentsForWidths(g.Edges[0].EndpointStrokeWidths())
		direction := func(a, b *geo.Point, u, v geo.Point) float64 {
			return (b.X-a.X)*(v.X-u.X) + (b.Y-a.Y)*(v.Y-u.Y)
		}
		var prev, end geo.Point
		i := 0
		for cmd := range c.PathCommands(from, to) {
			prev, end = end, cmd.End
			if i == 1 && direction(c.Route[0], c.Route[1], prev, end) <= 0 {
				t.Fatalf("%s: reversed source tangent from %v to %v", edge, prev, end)
			}
			i++
		}
		if direction(c.Route[last-1], c.Route[last], prev, end) <= 0 {
			t.Fatalf("%s: reversed destination tangent from %v to %v", edge, prev, end)
		}
	}
}
