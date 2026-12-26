package d2talalayout_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func shapesByID(d *d2target.Diagram) map[string]d2target.Shape {
	m := make(map[string]d2target.Shape, len(d.Shapes))
	for _, s := range d.Shapes {
		m[s.ID] = s
	}
	return m
}

func TestSiblingPackingPreservesOrderWithoutHoles(t *testing.T) {
	const source = `Kubernetes: {
  k8s-master1
  k8s-master2
  k8s-master3
  k8s-worker1
  k8s-worker2
  k8s-worker3
}`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	ids := []string{
		"Kubernetes.k8s-master1",
		"Kubernetes.k8s-master2",
		"Kubernetes.k8s-master3",
		"Kubernetes.k8s-worker1",
		"Kubernetes.k8s-worker2",
		"Kubernetes.k8s-worker3",
	}
	rows := make(map[int]struct{})
	cols := make(map[int]struct{})
	for i, id := range ids {
		s, ok := byID[id]
		if !ok {
			t.Fatalf("missing shape %s", id)
		}
		rows[s.Pos.Y] = struct{}{}
		cols[s.Pos.X] = struct{}{}
		if i > 0 {
			prev := byID[ids[i-1]]
			if s.Pos.Y < prev.Pos.Y || (s.Pos.Y == prev.Pos.Y && s.Pos.X <= prev.Pos.X) {
				t.Fatalf("declaration order broken between %s (%v) and %s (%v)", ids[i-1], prev.Pos, id, s.Pos)
			}
		}
	}
	if len(rows)*len(cols) != len(ids) {
		t.Fatalf("expected hole-free 2x3 or 3x2 grid; got %d rows x %d cols", len(rows), len(cols))
	}
}

func TestContainerLabelRoomPacksSmallChildrenHorizontally(t *testing.T) {
	const source = `x -> y -> z
legend: {
  near: bottom-center
  foo: {shape: text}
  bar: {shape: text}
}`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	foo, bar := byID["legend.foo"], byID["legend.bar"]
	if foo.Pos.Y != bar.Pos.Y {
		t.Fatalf("expected foo (%v) and bar (%v) side-by-side inside legend", foo.Pos, bar.Pos)
	}
	if !(foo.Pos.X < bar.Pos.X) {
		t.Fatalf("expected foo (%v) left of bar (%v)", foo.Pos, bar.Pos)
	}
}

func TestDisconnectedChainsHarmonizeOrientation(t *testing.T) {
	const source = `
rectangle: {shape: "rectangle"}
square: {shape: "square"}
page: {shape: "page"}
parallelogram: {shape: "parallelogram"}
document: {shape: "document"}
cylinder: {shape: "cylinder"}
queue: {shape: "queue"}
package: {shape: "package"}
step: {shape: "step"}
callout: {shape: "callout"}
stored-data: {shape: "stored-data"}
person: {shape: "person"}
diamond: {shape: "diamond"}
oval: {shape: "oval"}
circle: {shape: "circle"}
hexagon: {shape: "hexagon"}
cloud: {shape: "cloud"}

rectangle -> square -> page
parallelogram -> document -> cylinder
queue -> package -> step
callout -> stored-data -> person
diamond -> oval -> circle
hexagon -> cloud
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	for _, conn := range d.Connections {
		src, dst := byID[conn.Src], byID[conn.Dst]
		if !(src.Pos.Y < dst.Pos.Y) {
			t.Errorf("expected harmonized vertical top-to-bottom chain %s (%v) -> %s (%v)",
				conn.Src, src.Pos, conn.Dst, dst.Pos)
		}
	}
}

func TestBidirectionalPairsOrientConsistently(t *testing.T) {
	const source = `
a1 <-> b1
a2 <-> b2
a3 <-> b3
c1 <-> d1
c2 <-> d2
c3 <-> d3
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	pairs := [][2]string{{"a1", "b1"}, {"a2", "b2"}, {"a3", "b3"}, {"c1", "d1"}, {"c2", "d2"}, {"c3", "d3"}}
	firstSrc, firstDst := byID[pairs[0][0]], byID[pairs[0][1]]
	horizontal := firstSrc.Pos.X < firstDst.Pos.X && firstSrc.Pos.Y == firstDst.Pos.Y
	vertical := firstSrc.Pos.Y < firstDst.Pos.Y && firstSrc.Pos.X == firstDst.Pos.X
	if !horizontal && !vertical {
		t.Fatalf("first pair %s (%v) <-> %s (%v) is neither left-to-right nor top-to-bottom", pairs[0][0], firstSrc.Pos, pairs[0][1], firstDst.Pos)
	}
	for _, p := range pairs {
		src, dst := byID[p[0]], byID[p[1]]
		if horizontal && !(src.Pos.X < dst.Pos.X && src.Pos.Y == dst.Pos.Y) {
			t.Errorf("expected consistent left-to-right pair %s (%v) <-> %s (%v)", p[0], src.Pos, p[1], dst.Pos)
		}
		if vertical && !(src.Pos.Y < dst.Pos.Y && src.Pos.X == dst.Pos.X) {
			t.Errorf("expected consistent top-to-bottom pair %s (%v) <-> %s (%v)", p[0], src.Pos, p[1], dst.Pos)
		}
	}
}

// Unconnected parts are packed near each other, never into each other: a box of
// one pair used to slide into the gap of another, and one loop over the next.
func TestSeparatePartsStayApart(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		bends        int
	}{
		{"pairs down", "direction: down; Web -> API; Auth -> Users; Orders -> Billing; Search -> Index; Queue -> Worker; Mail -> SMS", 0},
		{"pairs right", "direction: right; a1 -> b1; a2 -> b2; a3 -> b3; a4 -> b4", 0},
		{"loops", "a0 -> b0 -> c0 -> a0; a1 -> b1 -> c1 -> a1", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for seed := int64(1); seed <= 3; seed++ {
				d := compileRoutingDiagram(t, t.Context(), tc.source, seed, nil)
				bends := 0
				for _, c := range d.Connections {
					bends += len(c.Route) - 2
				}
				if crossings := fanRouteCrossings(d.Connections); crossings > 0 || bends > tc.bends {
					t.Errorf("seed %d: %d crossings, %d bends", seed, crossings, bends)
				}
			}
		})
	}
}

// A container that is sized with its siblings keeps that size when its own
// children are packed, so the packed children have to fit it.
func TestPackedChildrenFitClusteredContainer(t *testing.T) {
	const source = `c0: API Payments { n0: Billing; n1: Auth Payments; n2: Analytics Cache }
c1: Users Inventory { n0: Analytics Payments; n1: Billing Payments; n2: Auth; n3: Auth; n4: Trial }
c2: Inventory Worker Search { n0: Gateway Auth; n1: Cache; n2: Sessions Orders; n3: Sessions Users; n4: Trial; n5: Shared }
c0 -> c1
c0 -> c2
c0 -> l0`
	for seed := int64(1); seed <= 3; seed++ {
		byID := shapesByID(compileRoutingDiagram(t, t.Context(), source, seed, nil))
		for id, s := range byID {
			parent, _, nested := strings.Cut(id, ".")
			if p := byID[parent]; nested && (s.Pos.X <= p.Pos.X || s.Pos.Y <= p.Pos.Y || s.Pos.X+s.Width >= p.Pos.X+p.Width || s.Pos.Y+s.Height >= p.Pos.Y+p.Height) {
				t.Errorf("seed %d: %s sticks out of %s", seed, id, parent)
			}
		}
	}
}

func TestCrossContainerAbductedFlowOrientsTopToBottom(t *testing.T) {
	const source = `
2 ExportOrder: {
  Atlas: {
    investment: {shape: cylinder}
    phxaOrder: {shape: cylinder}
    position: {shape: cylinder}
    investmentConfirmed: {shape: stored-data}
  }
  PHXA: {
    exportPosition
  }
  phxa.exportPosition -> atlas.position: Update position
  phxa.exportPosition -> atlas.investment: Set status to confirmed
  phxa.exportPosition -> atlas.investmentConfirmed: Generate PDF
  phxa.exportPosition -> atlas.phxaOrder: Update order
}
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	phxa := byID["2 ExportOrder.PHXA"]
	atlas := byID["2 ExportOrder.Atlas"]
	if !(phxa.Pos.Y < atlas.Pos.Y) {
		t.Fatalf("expected PHXA (%v) above Atlas (%v) for top-to-bottom cross-container flow", phxa.Pos, atlas.Pos)
	}
}

func TestFixedOriginContainerDoesNotEscapeIntoSiblings(t *testing.T) {
	const source = `
long: {width: 500}
long -> another
another: {
  a: {top: 50; left: 50}
  b
  c.width: 300
}
long -> d
long -> e
d.shape: cylinder
d.width: 254
e.shape: cylinder
e.width: 254
d -> another.c
e -> another.c
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := shapesByID(d)
	another := byID["another"]
	c := byID["another.c"]
	if c.Pos.X < another.Pos.X || c.Pos.Y < another.Pos.Y ||
		c.Pos.X+c.Width > another.Pos.X+another.Width ||
		c.Pos.Y+c.Height > another.Pos.Y+another.Height {
		t.Fatalf("another.c (%v %dx%d) escaped container another (%v %dx%d)",
			c.Pos, c.Width, c.Height, another.Pos, another.Width, another.Height)
	}
	cBox := geo.NewBox(geo.NewPoint(float64(c.Pos.X), float64(c.Pos.Y)), float64(c.Width), float64(c.Height))
	for _, sibID := range []string{"d", "e"} {
		s := byID[sibID]
		sBox := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
		if cBox.Overlaps(*sBox) {
			t.Fatalf("another.c (%v) overlaps external sibling %s (%v)", cBox, sibID, sBox)
		}
	}
}

func TestBorderLabelSiblingsDoNotCollide(t *testing.T) {
	const source = `
container: {
  BorderLeftTop: {label.near: border-left-top; inner}
  BorderLeftMiddle: {label.near: border-left-center; inner}
  BorderLeftBottom: {label.near: border-left-bottom; inner}
  BorderRightTop: {label.near: border-right-top; inner}
  BorderRightMiddle: {label.near: border-right-center; inner}
  BorderRightBottom: {label.near: border-right-bottom; inner}
}
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	var labelBoxes []geo.Box
	var ids []string
	for _, s := range d.Shapes {
		if s.LabelPosition == "" || !label.FromString(s.LabelPosition).IsBorder() {
			continue
		}
		body := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
		w, h := float64(s.LabelWidth), float64(s.LabelHeight)
		p := label.FromString(s.LabelPosition).GetPointOnBox(body, label.PADDING, w, h)
		box := *geo.NewBox(p, w, h)
		for i, prev := range labelBoxes {
			if box.Overlaps(prev) {
				t.Fatalf("border label %s (%v) overlaps %s (%v)", s.ID, box, ids[i], prev)
			}
		}
		labelBoxes = append(labelBoxes, box)
		ids = append(ids, s.ID)
	}
	if len(labelBoxes) != 6 {
		t.Fatalf("expected 6 border-labeled containers, got %d", len(labelBoxes))
	}
}

func TestGridLabelPositionsOrderAlignmentAndNoOverlap(t *testing.T) {
	const source = `
vars: {
  grid: {
    layout: grid {rows: 2; columns: 5}
    a; b; c; d; e; f; g; h; i; j
    layout.gap: 0
  }
}
direction: down
**.blank*: {
  label: ""
  style: {stroke: transparent; fill: transparent}
}
blank_ot -> blank_t -> blank_c -> blank_b -> blank_ob
blank_ot: {
  blank1
  OutsideTopLeft: {label.near: outside-top-left; ...${grid}}
  OutsideTopCenter: {label.near: outside-top-center; ...${grid}}
  OutsideTopRight: {label.near: outside-top-right; ...${grid}}
  blank2
}
blank_t: {
  OutsideLeftTop: {label.near: outside-left-top; ...${grid}}
  TopLeft: {label.near: top-left; ...${grid}}
  TopCenter: {label.near: top-center; ...${grid}}
  TopRight: {label.near: top-right; ...${grid}}
  OutsideRightTop: {label.near: outside-right-top; ...${grid}}
}
blank_c: {
  OutsideLeftCenter: {label.near: outside-left-center; ...${grid}}
  CenterLeft: {label.near: center-left; ...${grid}}
  CenterCenter: {label.near: center-center; ...${grid}}
  CenterRight: {label.near: center-right; ...${grid}}
  OutsideRightCenter: {label.near: outside-right-center; ...${grid}}
}
blank_b: {
  OutsideLeftBottom: {label.near: outside-left-bottom; ...${grid}}
  BottomLeft: {label.near: bottom-left; ...${grid}}
  BottomCenter: {label.near: bottom-center; ...${grid}}
  BottomRight: {label.near: bottom-right; ...${grid}}
  OutsideRightBottom: {label.near: outside-right-bottom; ...${grid}}
}
blank_ob: {
  blank3
  OutsideBottomLeft: {label.near: outside-bottom-left; ...${grid}}
  OutsideBottomCenter: {label.near: outside-bottom-center; ...${grid}}
  OutsideBottomRight: {label.near: outside-bottom-right; ...${grid}}
  blank4
}
`
	rows := []struct {
		container string
		children  []string
	}{
		{"blank_ot", []string{"blank_ot.blank1", "blank_ot.OutsideTopLeft", "blank_ot.OutsideTopCenter", "blank_ot.OutsideTopRight", "blank_ot.blank2"}},
		{"blank_t", []string{"blank_t.OutsideLeftTop", "blank_t.TopLeft", "blank_t.TopCenter", "blank_t.TopRight", "blank_t.OutsideRightTop"}},
		{"blank_c", []string{"blank_c.OutsideLeftCenter", "blank_c.CenterLeft", "blank_c.CenterCenter", "blank_c.CenterRight", "blank_c.OutsideRightCenter"}},
		{"blank_b", []string{"blank_b.OutsideLeftBottom", "blank_b.BottomLeft", "blank_b.BottomCenter", "blank_b.BottomRight", "blank_b.OutsideRightBottom"}},
		{"blank_ob", []string{"blank_ob.blank3", "blank_ob.OutsideBottomLeft", "blank_ob.OutsideBottomCenter", "blank_ob.OutsideBottomRight", "blank_ob.blank4"}},
	}

	for _, seed := range []int64{1, 2, 123} {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			d := compileRoutingDiagram(t, t.Context(), source, seed, nil)
			byID := shapesByID(d)

			// 1. Every row preserves strict left-to-right declaration order on a single row.
			var rowCenters []float64
			for _, row := range rows {
				c, ok := byID[row.container]
				if !ok {
					t.Fatalf("missing container %s", row.container)
				}
				rowCenters = append(rowCenters, float64(c.Pos.X)+float64(c.Width)/2)

				ref := byID[row.children[1]]
				firstY := ref.Pos.Y
				for i, id := range row.children {
					s, ok := byID[id]
					if !ok {
						t.Fatalf("missing shape %s", id)
					}
					if i > 0 {
						prev := byID[row.children[i-1]]
						if !(prev.Pos.X < s.Pos.X) {
							t.Fatalf("declaration order broken in %s between %s (%v) and %s (%v)", row.container, row.children[i-1], prev.Pos, id, s.Pos)
						}
					}
					// When sibling grids carry outside-top labels, an unlabeled spacer taller
					// than the grid body cannot shift past rowH without expanding the row, so
					// alignRowBodyTops shifts it down by its full slack until its bottom matches.
					wantY := firstY
					if row.container == "blank_ot" {
						if extra := s.Height - ref.Height; extra > 0 {
							wantY -= extra
						}
					}
					if math.Abs(float64(s.Pos.Y-wantY)) > 5 {
						t.Fatalf("shape %s misaligned or wrapped (Y=%d vs expected Y=%d)", id, s.Pos.Y, wantY)
					}
				}
			}

			// Specifically assert blank_ot's unlabeled spacers shift downward by the
			// full available row slack under alignRowBodyTops (aligning body tops
			// when blank1 fits within OutsideTopLeft's height, or bottoms when taller).
			b1, ot := byID["blank_ot.blank1"], byID["blank_ot.OutsideTopLeft"]
			wantBlank1Y := ot.Pos.Y
			if extra := b1.Height - ot.Height; extra > 0 {
				wantBlank1Y -= extra
			}
			if got := b1.Pos.Y; got != wantBlank1Y {
				t.Fatalf("blank_ot.blank1 Y=%d != expected Y=%d (blank1 H=%d, OutsideTopLeft Y=%d H=%d)",
					got, wantBlank1Y, b1.Height, ot.Pos.Y, ot.Height)
			}

			// 2. All 5 rows share one centered vertical spine.
			midCenter := rowCenters[2]
			for i, cx := range rowCenters {
				if math.Abs(cx-midCenter) > 25 {
					t.Fatalf("row %s center X=%.1f misaligned from middle row center X=%.1f", rows[i].container, cx, midCenter)
				}
			}

			// 3. No outside label overlaps any sibling grid body or other outside label.
			type rectBox struct {
				id  string
				box geo.Box
			}
			var outsideLabels, gridBodies []rectBox
			for _, row := range rows {
				for _, id := range row.children {
					s := byID[id]
					body := geo.Box{TopLeft: geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), Width: float64(s.Width), Height: float64(s.Height)}
					gridBodies = append(gridBodies, rectBox{id, body})
					if s.LabelPosition != "" && label.FromString(s.LabelPosition).IsOutside() {
						w, h := float64(s.LabelWidth), float64(s.LabelHeight)
						p := label.FromString(s.LabelPosition).GetPointOnBox(&body, label.PADDING, w, h)
						outsideLabels = append(outsideLabels, rectBox{id, geo.Box{TopLeft: p, Width: w, Height: h}})
					}
				}
			}
			for i, lbl := range outsideLabels {
				for _, body := range gridBodies {
					if lbl.id == body.id {
						continue
					}
					if lbl.box.Overlaps(body.box) {
						t.Fatalf("outside label of %s (%v) overlaps %s (%v)", lbl.id, lbl.box, body.id, body.box)
					}
				}
				for j := i + 1; j < len(outsideLabels); j++ {
					if lbl.box.Overlaps(outsideLabels[j].box) {
						t.Fatalf("outside label of %s (%v) overlaps outside label of %s (%v)", lbl.id, lbl.box, outsideLabels[j].id, outsideLabels[j].box)
					}
				}
			}
		})
	}
}
