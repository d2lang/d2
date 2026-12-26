package d2talalayout_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestIncrementalRouteEdgesAvoidsExistingEdgeLabel(t *testing.T) {
	t.Parallel()

	// Near-pinned bottom-center container forces its connections through
	// incremental RouteEdges after Layout() has already placed labels on the
	// main graph's connections (reproduces studio/txtar/bad-edge-label).
	const source = `avis: AVIS { width: 220; height: 80 }
gringotts: Gringotts { width: 220; height: 80; near: bottom-center }
lhs: Left { width: 140; height: 80 }
rhs: Right { width: 140; height: 80 }

lhs -> rhs: Refund Options (2)
avis -> gringotts
lhs -> avis
rhs -> avis`

	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	var labelConnIdx int = -1
	var incConnIdx int = -1
	for i, c := range d.Connections {
		if c.Label == "Refund Options (2)" {
			labelConnIdx = i
		}
		if c.Src == "avis" && c.Dst == "gringotts" {
			incConnIdx = i
		}
	}
	require.GreaterOrEqual(t, labelConnIdx, 0, "expected Refund Options (2) connection")
	require.GreaterOrEqual(t, incConnIdx, 0, "expected avis -> gringotts connection")

	lc := d.Connections[labelConnIdx]
	pos := label.FromString(lc.LabelPosition)
	tl, _ := pos.GetPointOnRoute(geo.Route(lc.Route), float64(max(lc.StrokeWidth, 2)), lc.LabelPercentage, float64(lc.LabelWidth), float64(lc.LabelHeight))
	require.NotNil(t, tl)
	box := geo.NewBox(tl, float64(lc.LabelWidth), float64(lc.LabelHeight))

	ic := d.Connections[incConnIdx]
	for i := 0; i+1 < len(ic.Route); i++ {
		seg := geo.NewSegment(ic.Route[i], ic.Route[i+1])
		assert.Falsef(t, box.Intersects(*seg, 0),
			"incremental RouteEdges segment %v -> %v must not slice through Refund Options (2) box %+v",
			ic.Route[i], ic.Route[i+1], box)
	}
}

// A wire that turns into a table row needs room for its arrowhead, and one that
// leaves a row must not run along the table.
func TestTableRowEndsKeepRoom(t *testing.T) {
	tables := func(link, name string) string {
		return "backend: {api}\nbackend -> user\n" + link + "\nuser: " + name + " {shape: sql-table; id}\norder: {shape: sql-table; id}"
	}
	for name, source := range map[string]string{
		"target row":       tables("user.id -> order.id", "user"),
		"target row, up":   "direction: up\n" + tables("user.id -> order.id", "user"),
		"source row":       tables("user.id -> order.id", "Accounts"),
		"both rows":        tables("user.id <-> order.id", "Accounts"),
		"clean-up, source": tables("user.id <- order.id", "Accounts"),
		"clean-up, target": "a: User service {shape: sql-table}\nb: {shape: sql-table}\nc: Mail\nb.c0 -> a.c0\ne -> a.c0\nc -> e",
	} {
		t.Run(name, func(t *testing.T) {
			for seed := int64(1); seed <= 3; seed++ {
				d := compileRoutingDiagram(t, t.Context(), "layout: hierarchical\n"+source, seed, nil)
				for _, c := range d.Connections {
					n := len(c.Route)
					if n < 3 {
						continue
					}
					for _, end := range [2][2]*geo.Point{{c.Route[0], c.Route[1]}, {c.Route[n-1], c.Route[n-2]}} {
						if room := math.Abs(end[0].X-end[1].X) + math.Abs(end[0].Y-end[1].Y); room < 15 {
							t.Errorf("seed %d: %s turns %.0f px from its end", seed, c.ID, room)
						}
					}
				}
			}
		})
	}
}

// A label at the end of a connection must not cover a wire or an arrowhead when
// the other side of its line is free.
func TestEndLabelsTakeFreeSide(t *testing.T) {
	for name, source := range map[string]string{
		"loop":       "direction: up; b -> a: {source-arrowhead: 1}; b -> b",
		"own bend":   "layout: hierarchical; b -> a: {target-arrowhead: 1}; b -- a: {target-arrowhead: many}; a -- c; c -> a",
		"other wire": "layout: hierarchical; Store -> Users: {target-arrowhead: 1}; Users -> Users: {target-arrowhead: 1}",
	} {
		t.Run(name, func(t *testing.T) {
			d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
			for _, c := range d.Connections {
				bottom, _ := c.EndpointLabelLane()
				for i, text := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
					if text == nil {
						continue
					}
					box := geo.NewBox(c.ArrowheadLabelDock(i == 1, bottom, text), float64(text.LabelWidth), float64(text.LabelHeight))
					for _, other := range d.Connections {
						for j := 1; j < len(other.Route); j++ {
							if box.Intersects(*geo.NewSegment(other.Route[j-1], other.Route[j]), 0) {
								t.Errorf("label %q of %s covers %s", text.Label, c.ID, other.ID)
							}
						}
					}
				}
			}
		})
	}
}
