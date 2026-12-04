package d2talalayout_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// connectionLabelCollisions lists each connection label that overlaps a shape,
// a segment of another connection, or another connection's label.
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
