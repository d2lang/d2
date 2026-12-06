package d2talalayout_test

import (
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
stored_data: {shape: "stored_data"}
person: {shape: "person"}
diamond: {shape: "diamond"}
oval: {shape: "oval"}
circle: {shape: "circle"}
hexagon: {shape: "hexagon"}
cloud: {shape: "cloud"}

rectangle -> square -> page
parallelogram -> document -> cylinder
queue -> package -> step
callout -> stored_data -> person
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

func TestCrossContainerAbductedFlowOrientsTopToBottom(t *testing.T) {
	const source = `
2 ExportOrder: {
  Atlas: {
    investment: {shape: cylinder}
    phxaOrder: {shape: cylinder}
    position: {shape: cylinder}
    investmentConfirmed: {shape: stored_data}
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
