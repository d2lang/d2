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

// connectionLabelCollisions lists each connection label that overlaps a shape
// other than a container of its connection, a segment of another connection,
// or another connection's label.
func connectionLabelCollisions(diagram *d2target.Diagram) []string {
	type text struct {
		id  string
		box geo.Box
	}
	var labels []text
	for i := range diagram.Connections {
		c := &diagram.Connections[i]
		if c.Label != "" {
			labels = append(labels, text{c.ID, *geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))})
		}
	}
	var collisions []string
	for i, l := range labels {
		for _, s := range diagram.Shapes {
			if strings.HasPrefix(l.id, s.ID+".") {
				continue
			}
			body := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
			if l.box.Overlaps(*body) {
				collisions = append(collisions, fmt.Sprintf("the label of %s is over %s", l.id, s.ID))
			}
		}
		for _, c := range diagram.Connections {
			if c.ID == l.id {
				continue
			}
			for k := 1; k < len(c.Route); k++ {
				a, b := c.Route[k-1], c.Route[k]
				segment := geo.NewBox(geo.NewPoint(min(a.X, b.X), min(a.Y, b.Y)), math.Abs(a.X-b.X), math.Abs(a.Y-b.Y))
				if l.box.Overlaps(*segment) {
					collisions = append(collisions, fmt.Sprintf("the label of %s is over the line of %s", l.id, c.ID))
					break
				}
			}
		}
		for _, other := range labels[i+1:] {
			if l.box.Overlaps(other.box) {
				collisions = append(collisions, fmt.Sprintf("the labels of %s and %s overlap", l.id, other.id))
			}
		}
	}
	return collisions
}

// Packing placed separate parts 20 apart before their connection labels
// existed. Each label, placed beside its connection afterwards, was printed
// over the next part: its shape, its line and its label. The parts now move
// apart until every connection label clears the other parts.
func TestSeparatePartsMakeRoomForConnectionLabels(t *testing.T) {
	for name, source := range map[string]string{
		"plain labels": `a -> b: a fairly long connection label
c -> d: another fairly long connection label
e -> f: and a third long connection label
`,
		"text blocks": `a -> b: |md
  **Bold** and *italic* text
  - one
  - two
|
c -> d: |go
  func main() {
    fmt.Println("Hello World")
  }
|
e -> f: regular
`,
	} {
		t.Run(name, func(t *testing.T) {
			diagram := compileDefaultMode(t, source)
			if collisions := connectionLabelCollisions(diagram); len(collisions) != 0 {
				t.Fatalf("connection labels collide: %v", collisions)
			}
		})
	}
}

// Names made way for a label of the part beside them. After the parts had moved
// apart there was nothing left to clear, but a name stayed off center or
// outside its box. A name that the input places stays there, and so does the
// title of a container: placed again, it would lie over the wires it cleared.
func TestSeparatePartsPlaceTheirNamesAgain(t *testing.T) {
	for name, source := range map[string]string{
		"off center": `direction: right
user -> cart
order -> ledger: {source-arrowhead: writes entries every night at two; target-arrowhead: many}
item -> stock
`,
		"outside its box": `order -> gateway
stock -> proxy: {target-arrowhead: writes entries every night at two}
billing -> queue
queue -> cache: sends the daily report to finance
user -> ledger
worker -> index
index -> audit
`,
		"beside a placed name": `direction: down
ledger: {label.near: top-center; width: 120; height: 80}
ledger -> stock: {target-arrowhead: sends the daily report to finance}
search -> billing
`,
		"beside a container title": `direction: down
item -> stock: many
tools: Shared libraries and tools
gateway <-> tools.web: reads
gateway -> tools.web: writes
tools.web -> search
tools.web -> search
`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, s := range compileDefaultMode(t, source).Shapes {
				want := label.InsideMiddleCenter
				if strings.Contains(source, s.ID+": {label.near: top-center") {
					want = label.InsideTopCenter
				} else if strings.Contains(source, s.ID+": Shared libraries") {
					want = label.OutsideLeftMiddle
				}
				if s.LabelPosition != want.String() {
					t.Errorf("%s has its name at %s, want %s", s.ID, s.LabelPosition, want)
				}
			}
		})
	}
}

// Short labels already clear the next part, and the parts keep the gap
// packing gives them. This guards the narrowness of the separation above; it
// passed before that change too.
func TestSeparatePartsWithClearLabelsStayPacked(t *testing.T) {
	diagram := compileDefaultMode(t, "a -> b: x\nc -> d: y\n")
	if gap := shapeGap(t, diagram, "a", "c"); gap != 20 {
		t.Fatalf("the two parts are %d apart, want the 20 packing leaves", gap)
	}
	if collisions := connectionLabelCollisions(diagram); len(collisions) != 0 {
		t.Fatalf("connection labels collide: %v", collisions)
	}
}

// Packing put twelve unconnected pairs in two rows, the three of the second
// row under pairs of the first. Separating them by moving parts down stepped
// each pair below the one before it, for labels that reached sideways into a
// row neighbour, and the rows became diagonals. A part now moves sideways
// within its row, and down only with its whole row; or the same with columns,
// which here keeps both the rows and the columns and so is preferred.
func TestSeparatePartsKeepTheirRowsAndColumns(t *testing.T) {
	diagram := compileDefaultMode(t, `a1 -> b1: label number one is fairly long
a2 -> b2: label number two is fairly long
a3 -> b3: label number three is fairly long
a4 -> b4: label number four is fairly long
a5 -> b5: label number five is fairly long
a6 -> b6: label number six is fairly long
a7 -> b7: label number seven is fairly long
a8 -> b8: label number eight is fairly long
a9 -> b9: label number nine is fairly long
a10 -> b10: label number ten is fairly long
a11 -> b11: label number eleven is fairly long
a12 -> b12: label number twelve is fairly long
`)
	if collisions := connectionLabelCollisions(diagram); len(collisions) != 0 {
		t.Fatalf("connection labels collide: %v", collisions)
	}
	// Each pair starts at its "a" shape. Pairs in a row share that top, and a
	// pair below another shares its left edge.
	tops := make(map[int]bool)
	firstRow := make(map[int]bool)
	top := -1
	for _, shape := range diagram.Shapes {
		if strings.HasPrefix(shape.ID, "a") {
			tops[shape.Pos.Y] = true
			if top < 0 || shape.Pos.Y < top {
				top = shape.Pos.Y
			}
		}
	}
	if len(tops) > 3 {
		t.Fatalf("the pairs start at %d different heights, want them in rows: at most 3", len(tops))
	}
	for _, shape := range diagram.Shapes {
		if strings.HasPrefix(shape.ID, "a") && shape.Pos.Y == top {
			firstRow[shape.Pos.X] = true
		}
	}
	for _, shape := range diagram.Shapes {
		if strings.HasPrefix(shape.ID, "a") && shape.Pos.Y != top && !firstRow[shape.Pos.X] {
			t.Errorf("%s is not under a pair of the first row", shape.ID)
		}
	}
}

// rootPositions maps the ID of each root-level shape to its top-left corner.
func rootPositions(diagram *d2target.Diagram) map[string]d2target.Point {
	positions := make(map[string]d2target.Point)
	for _, shape := range diagram.Shapes {
		if !strings.Contains(shape.ID, ".") {
			positions[shape.ID] = shape.Pos
		}
	}
	return positions
}

// Packing put three pairs side by side under a wide pair, and each of two
// labels reached sideways over the next pair. The wide pair overlaps all three
// horizontally, so the three fell into one column with it, and moving parts
// down within that column stepped each pair below the label of the pair
// beside it: a staircase, smaller than moving the pairs sideways, so it won.
// A part now moves within its column only to clear the parts above it, so the
// pairs move apart sideways and keep their row.
func TestSeparatePartsBesideEachOtherKeepTheirRow(t *testing.T) {
	diagram := compileDefaultMode(t, `x0 -> x1: waits for a free slot
x2 -> x3
x4 -> x5: sends the nightly batch
x6: {
  x7 -> x8
  *.width: 63
  *.height: 66
}
x9: {
  x10 -> x11
  *.width: 63
  *.height: 66
}
x12
x13 -> x14: ok
x0: { width: 63; height: 66 }; x1: { width: 63; height: 66 }
x2: { width: 63; height: 66 }; x3: { width: 63; height: 66 }
x4: { width: 63; height: 66 }; x5: { width: 63; height: 66 }
x12: { width: 68; height: 66 }; x13: { width: 68; height: 66 }; x14: { width: 68; height: 66 }
`)
	if collisions := connectionLabelCollisions(diagram); len(collisions) != 0 {
		t.Fatalf("connection labels collide: %v", collisions)
	}
	at := rootPositions(diagram)
	if at["x0"].Y != at["x4"].Y || at["x2"].Y != at["x4"].Y {
		t.Fatalf("the pairs start at heights %d (x4), %d (x0) and %d (x2), want one row",
			at["x4"].Y, at["x0"].Y, at["x2"].Y)
	}
}

// Packing put two pairs and a lone shape in a column at the right. Moving
// parts sideways within their rows cleared the labels with the smallest
// drawing, but moved only the top pair, out of the column. Moving whole
// columns cleared the same labels and kept the column, so it now wins, though
// it is larger: of two candidates that clear the same, the one keeping more
// of packing's lines is preferred.
func TestSeparatePartsKeepTheirLinesWhenTheyCan(t *testing.T) {
	diagram := compileDefaultMode(t, `y0: {
  y1 -> y2: a reasonably long connection label
}
y3 -> y4
y5: {
  y6 -> y7: checks in every minute
}
y8 -> y9
y10 -> y11: a reasonably long connection label
y11 -> y12: ok
y13 -> y14: waits for a free slot
y15
y16 -> y17: sync
y18 -> y19: gives up after three tries
`)
	if collisions := connectionLabelCollisions(diagram); len(collisions) != 0 {
		t.Fatalf("connection labels collide: %v", collisions)
	}
	at := rootPositions(diagram)
	// Both packed rows keep their shared horizontal lines after connection
	// labels are cleared.
	for _, id := range []string{"y5", "y10"} {
		if at[id].Y != at["y0"].Y {
			t.Fatalf("%s starts at y=%d, want row alignment with y0 at y=%d", id, at[id].Y, at["y0"].Y)
		}
	}
	for _, id := range []string{"y18", "y3", "y8", "y15", "y16"} {
		if at[id].Y != at["y13"].Y {
			t.Fatalf("%s starts at y=%d, want row alignment with y13 at y=%d", id, at[id].Y, at["y13"].Y)
		}
	}
	if at["y3"].X-at["y0"].X < -1 || at["y3"].X-at["y0"].X > 1 {
		t.Fatalf("y0 and y3 have left edges %d and %d, want one column", at["y0"].X, at["y3"].X)
	}
}
