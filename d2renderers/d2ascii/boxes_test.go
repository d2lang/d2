package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func textBox(id string, x, y, width, height int) d2target.Shape {
	s := *d2target.BaseShape()
	s.ID, s.Type, s.Label = id, d2target.ShapeRectangle, id
	s.LabelPosition = label.InsideMiddleCenter.String()
	s.Pos, s.Width, s.Height, s.Level = d2target.NewPoint(x, y), width, height, 1
	return s
}

func textWire(src, dst string, route ...*geo.Point) d2target.Connection {
	c := *d2target.BaseConnection()
	c.Src, c.Dst, c.DstArrow, c.Route = src, dst, d2target.TriangleArrowhead, route
	return c
}

// textPort is a port of 10 px with its caption inside the owner.
func textPort(owner, name string, x, y int, position label.Position) d2target.Shape {
	s := textBox(owner+"."+name, x-5, y-5, 10, 10)
	s.Label, s.LabelPosition, s.LabelWidth = name, position.String(), 8*len(name)
	s.PortMarker, s.Level, s.Color = "square", 2, "N1"
	return s
}

// renderText returns the drawing without the spaces that end its rows.
func renderText(t *testing.T, d *d2target.Diagram) string {
	t.Helper()
	out, err := d2ascii.Render(t.Context(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rows strings.Builder
	for row := range strings.Lines(string(out)) {
		rows.WriteString(strings.TrimRight(row, " \n") + "\n")
	}
	return rows.String()
}

// A layout with ports or fixed positions can start away from the origin.
func TestDrawingAwayFromOrigin(t *testing.T) {
	render := func(x, y int) string {
		d := d2target.NewDiagram()
		d.Shapes = []d2target.Shape{textBox("Hub", x, y, 78, 54), textBox("Bill", x+156, y, 78, 54)}
		wireY := float64(y + 27)
		d.Connections = []d2target.Connection{textWire("Hub", "Bill", geo.NewPoint(float64(x+78), wireY), geo.NewPoint(float64(x+156), wireY))}
		return renderText(t, d)
	}
	want := render(0, 0)
	// Whole cells, so that only the position differs.
	for _, at := range [][2]int{{390, 0}, {0, 360}} {
		if got := render(at[0], at[1]); got != want {
			t.Errorf("at %v:\n%s\nwant:\n%s", at, got, want)
		}
	}
}

// Rounding must not change the height of a box, cover the second line of its
// label, or move a connection at its side off the row of the label.
func TestBoxRows(t *testing.T) {
	want := `
┌────┐    ┌─────┐
│Hub │───▶│Bill │
└────┘    └─────┘
┌────┐
│ a  │
│ b  │
└────┘
`[1:]
	// The default height, and that of a label with a larger font.
	for _, height := range []int{44, 48} {
		for y := range 36 {
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{textBox("Hub", 0, y, 49, height), textBox("Bill", 98, y, 59, height), textBox("a\nb", 0, y+height+20, 49, 40)}
			wireY := float64(y + height/2)
			d.Connections = []d2target.Connection{textWire("Hub", "Bill", geo.NewPoint(49, wireY), geo.NewPoint(98, wireY))}
			var got strings.Builder
			for line := range strings.Lines(renderText(t, d)) {
				if line = strings.TrimSpace(line); line != "" {
					got.WriteString(line + "\n")
				}
			}
			if got.String() != want {
				t.Errorf("height %d at y=%d:\n%s\nwant:\n%s", height, y, got.String(), want)
			}
		}
	}
}

// A layout in whole pixels can put a connection up to one pixel off the middle
// of a box. The box still has to meet it on the row of its label.
func TestBoxRowsOfUnevenHeights(t *testing.T) {
	want := `
┌────┐    ┌─────┐
│Hub │───▶│Bill │
└────┘    └─────┘
`[1:]
	for y := range 36 {
		for _, billY := range []int{y - 4, y - 3} {
			for _, wireY := range []float64{float64(y + 22), float64(billY) + 25.5} {
				d := d2target.NewDiagram()
				// The second box has the height of a Markdown title.
				d.Shapes = []d2target.Shape{textBox("Hub", 0, y, 49, 44), textBox("Bill", 98, billY, 59, 51)}
				d.Shapes[1].Type = d2target.ShapeText
				d.Connections = []d2target.Connection{textWire("Hub", "Bill", geo.NewPoint(49, wireY), geo.NewPoint(98, wireY))}
				got := strings.TrimLeft(renderText(t, d), "\n")
				if got = strings.TrimRight(got, "\n") + "\n"; got != want {
					t.Errorf("boxes at %d and %d, wire at %v:\n%s\nwant:\n%s", y, billY, wireY, got, want)
				}
			}
		}
	}
}

// A second connection at a side can round to the row next to the first one's.
// The box grows by that row, so that it does not leave from a corner.
func TestBoxRowsOfTwoWires(t *testing.T) {
	for _, offset := range []float64{-4, 4} {
		for y := range 36 {
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{textBox("Hub", 0, y, 49, 44), textBox("Bill", 98, y, 59, 44)}
			middle := float64(y + 22)
			d.Connections = []d2target.Connection{
				textWire("Hub", "Bill", geo.NewPoint(49, middle), geo.NewPoint(98, middle)),
				textWire("Bill", "Hub", geo.NewPoint(157, middle+offset), geo.NewPoint(196, middle+offset), geo.NewPoint(196, float64(y+90)), geo.NewPoint(24, float64(y+90)), geo.NewPoint(24, float64(y+44))),
			}
			got := renderText(t, d)
			if strings.Contains(got, "┐─") || strings.Contains(got, "┘─") || strings.Contains(got, "▶┌") || strings.Contains(got, "▶└") {
				t.Errorf("box at %d, second wire %v off the middle:\n%s", y, offset, got)
			}
		}
	}
}

// An arrow has to reach the box below it, whatever its kind.
func TestArrowReachesBox(t *testing.T) {
	for _, shape := range []string{d2target.ShapeRectangle, d2target.ShapeText, d2target.ShapeCode} {
		for y := range 18 {
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{textBox("Hub", 0, y, 59, 44), textBox("Bill", 0, y+104, 59, 51)}
			d.Shapes[1].Type = shape
			d.Connections = []d2target.Connection{textWire("Hub", "Bill", geo.NewPoint(29, float64(y+44)), geo.NewPoint(29, float64(y+104)))}
			got := renderText(t, d)
			_, below, _ := strings.Cut(got, "▼\n")
			if !strings.HasPrefix(below, "┌─────┐\n") {
				t.Errorf("%s at y=%d:\n%s", shape, y, got)
			}
		}
	}
}

// The title of a container has a row of its own above the shapes inside.
func TestContainerTitleRow(t *testing.T) {
	for _, shape := range []string{d2target.ShapeRectangle, d2target.ShapePage} {
		for height := 90; height < 126; height++ {
			frame := textBox("Checkout", 0, 0, 160, height)
			frame.Type, frame.LabelPosition = shape, label.InsideTopCenter.String()
			child := textBox("App", 40, 36, 78, 44)
			child.ID = "Checkout.App"
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{frame, child}
			got := renderText(t, d)
			rows := strings.Split(strings.TrimSpace(got), "\n")
			if !strings.Contains(rows[1], "Checkout") || strings.Contains(rows[1], "┌") || strings.Contains(rows[len(rows)-1], "┘ ") {
				t.Errorf("%s %d:\n%s", shape, height, got)
			}
		}
	}
}

// Boxes one row apart leave a single cell for a wire. It shows the arrowhead,
// or the stroke or corner that joins the box, and the labels of both ends.
func TestShortWires(t *testing.T) {
	const none, tip = d2target.NoArrowhead, d2target.TriangleArrowhead
	for _, tc := range []struct {
		src, dst d2target.Arrowhead
		x        int
		want     string
	}{
		{none, tip, 0, "1 ▼  many"},
		{tip, none, 0, "1 ▲  many"},
		{tip, tip, 0, "1 ▼  many"},
		{none, none, 0, "1 │  many"},
		{none, tip, 98, "1 └─────────▼  many"},
		{tip, none, 98, "1 ▲─────────┐  many"},
	} {
		d := d2target.NewDiagram()
		d.Shapes = []d2target.Shape{textBox("Hub", 0, 0, 49, 44), textBox("Bill", tc.x, 72, 59, 44)}
		x := float64(tc.x + 29)
		wire := textWire("Hub", "Bill", geo.NewPoint(29, 44), geo.NewPoint(29, 58), geo.NewPoint(x, 58), geo.NewPoint(x, 72))
		wire.SrcArrow, wire.DstArrow = tc.src, tc.dst
		wire.SrcLabel, wire.DstLabel = &d2target.Text{Label: "1"}, &d2target.Text{Label: "many"}
		d.Connections = []d2target.Connection{wire}
		got := renderText(t, d)
		if rows := strings.Split(strings.TrimSpace(got), "\n"); len(rows) != 7 || strings.TrimSpace(rows[3]) != tc.want {
			t.Errorf("%s\nwant between the boxes:\n%s", got, tc.want)
		}
	}
}

// The label of a wire in a single cell gets a row of its own.
func TestShortWireLabel(t *testing.T) {
	want := `
┌────┐
│Hub │
└────┘
 reads
   │
┌─────┐
│Bill │
└─────┘
`[1:]
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{textBox("Hub", 0, 0, 59, 44), textBox("Bill", 0, 72, 59, 44)}
	wire := textWire("Hub", "Bill", geo.NewPoint(29, 44), geo.NewPoint(29, 72))
	wire.DstArrow, wire.Label, wire.LabelPosition = d2target.NoArrowhead, "reads", label.InsideMiddleCenter.String()
	d.Connections = []d2target.Connection{wire}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A label that needs more columns than its box has must not take the room of
// the connection, the neighbor or the border next to it.
func TestLongLabels(t *testing.T) {
	want := `
┌────────────────────────────────────────┐
│                 Money                  │
│  ┌──────────────────┐    ┌──────┐      │
│  │Utility bill list │───▶│ Pay  │      │
│  └──────────────────┘    └──────┘      │
│                                        │
│               ┌──────────┐  ┌────┐     │
│               │Utility   │─▶│Due │     │
│               │bill list │  └────┘     │
│               └──────────┘             │
└────────────────────────────────────────┘
`[1:]
	d := d2target.NewDiagram()
	frame := textBox("Money", 0, 0, 260, 200)
	frame.LabelPosition = label.InsideTopCenter.String()
	bills, lines := textBox("Utility bill list", 20, 36, 118, 44), textBox("Utility\nbill list", 100, 120, 62, 60)
	pay, due := textBox("Pay", 172, 36, 48, 44), textBox("Due", 190, 128, 40, 44)
	for _, s := range []*d2target.Shape{&bills, &lines, &pay, &due} {
		s.ID = "Money." + s.ID
	}
	d.Shapes = []d2target.Shape{frame, bills, lines, pay, due}
	d.Connections = []d2target.Connection{
		textWire(bills.ID, pay.ID, geo.NewPoint(138, 58), geo.NewPoint(172, 58)),
		textWire(lines.ID, due.ID, geo.NewPoint(162, 150), geo.NewPoint(190, 150)),
	}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Labels must leave the fold, the tab, the curve and the borders intact.
func TestLabelsInsideOutlines(t *testing.T) {
	want := `
┌──────┐    ┌───┐        ┌───────┐     ╱‾‾‾‾‾‾‾‾‾‾╱
│      ╲┐   │   └───┐    │Invoice│    ╱ Invoice  ╱
│Invoice│   │Invoice│    │   .-. │   ╱__________╱
└───────┘   └───────┘     '-'

┌──────┐    ┌───┐        ┌───────┐      ╱‾‾‾‾‾‾‾‾‾╱
│      ╲┐   │   └───┐    │Bills  │     ╱Bills    ╱
│Bills  │   │Bills  │    │and tax│    ╱ and tax ╱
│and tax│   │and tax│    │   .-. │   ╱_________╱
└───────┘   └───────┘     '-'
`[1:]
	d := d2target.NewDiagram()
	for i, shape := range []string{d2target.ShapePage, d2target.ShapePackage, d2target.ShapeDocument, d2target.ShapeParallelogram} {
		width := 78
		if shape == d2target.ShapeParallelogram {
			width = 136
		}
		one, two := textBox("Invoice", 120*i, 0, width, 44), textBox("Bills\nand tax", 120*i, 90, width, 60)
		one.Type, two.Type = shape, shape
		d.Shapes = append(d.Shapes, one, two)
	}
	if got := strings.ReplaceAll(renderText(t, d), "`", "'"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The borders of a box with ports stay on the ports, so its title has to fit.
func TestPortOwnerTitle(t *testing.T) {
	want := `
┌──────────────────┐
│Utility bill list │
│                  │            ┌──────┐
│            v1.ok □───────────▶│ Pay  │
│                  │            └──────┘
└──────────────────┘
`[1:]
	d := d2target.NewDiagram()
	owner := textBox("Utility bill list", 0, 0, 144, 80)
	owner.LabelPosition = label.InsideTopCenter.String()
	d.Shapes = []d2target.Shape{owner, textPort(owner.ID, "v1.ok", 144, 58, label.OutsideLeftMiddle), textBox("Pay", 240, 36, 58, 44)}
	d.Connections = []d2target.Connection{textWire(owner.ID+".v1.ok", "Pay", geo.NewPoint(149, 58), geo.NewPoint(240, 58))}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The label of a short vertical connection must not cover its arrowhead.
func TestShortVerticalLabels(t *testing.T) {
	want := `
┌────────┐  ┌────────┐
│  Hub   │  │  App   │
└────────┘  └────────┘
     │           ▲
   ships         │
     │         asks
     ▼           │
┌───────┐   ┌────────┐
│ Bill  │   │  Pay   │
└───────┘   └────────┘
`[1:]
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{textBox("Hub", 0, 0, 88, 44), textBox("Bill", 0, 90, 88, 44), textBox("App", 120, 0, 88, 44), textBox("Pay", 120, 90, 88, 44)}
	down := textWire("Hub", "Bill", geo.NewPoint(44, 44), geo.NewPoint(44, 90))
	up := textWire("Pay", "App", geo.NewPoint(164, 90), geo.NewPoint(164, 44))
	down.Label, up.Label = "ships", "asks"
	down.LabelPosition, up.LabelPosition = label.InsideMiddleCenter.String(), label.InsideMiddleCenter.String()
	d.Connections = []d2target.Connection{down, up}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Chinese characters take two cells each. Every row of the box has to end at
// the same column of the terminal.
func TestWidePortCaption(t *testing.T) {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{textBox("Orders", 0, 0, 180, 80), textPort("Orders", "注文を送信", 180, 58, label.OutsideLeftMiddle)}
	d.Shapes[0].LabelPosition = label.InsideTopCenter.String()
	tab := textPort("Orders", "注文", 30, 0, label.InsideMiddleCenter)
	tab.PortMarker, tab.Width = "tab", 60
	d.Shapes = append(d.Shapes, tab)
	got := renderText(t, d)
	rows := strings.Split(strings.TrimSpace(got), "\n")
	for _, row := range rows[1:] {
		if uniseg.StringWidth(row) != uniseg.StringWidth(rows[1]) {
			t.Fatalf("got:\n%s", got)
		}
	}
}

// The layout moves the title of a box to one side to clear the port captions
// at the top, so the text must not center it again.
func TestPortOwnerTitleAtSide(t *testing.T) {
	want := `
┌───────────□───────────┐
│ Orders      in        │
│                       │
└───────────────────────┘

┌───────────□───────────┐
│             inOrders  │
│                       │
└───────────────────────┘
`[1:]
	d := d2target.NewDiagram()
	for i, position := range []label.Position{label.InsideTopLeft, label.InsideTopRight} {
		owner := textBox("Orders", 0, 100*i, 234, 72)
		owner.LabelPosition = position.String()
		owner.ID = position.String()
		d.Shapes = append(d.Shapes, owner, textPort(owner.ID, "in", 117, 100*i, label.OutsideCornerSE))
	}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The layout also moves the title of a container to one side to clear the
// connections to the shapes inside.
func TestContainerTitleAtSide(t *testing.T) {
	want := `
        │                    │
┌───────│──────┐     ┌───────│──────┐    ┌──────────────┐     ┌──────────────┐
│ Web   ▼      │     │       ▼ Web  │    │              │     │     Web      │
│    ┌────┐    │     │    ┌────┐    │    │    ┌────┐    │     │    ┌────┐    │
│    │App │    │     │    │App │    │    │    │App │    │     │    │App │    │
│    └────┘    │     │    └────┘    │    │    └────┘    │     │    └────┘    │
│              │     │              │    │       ▲      │     │              │
│              │     │              │    │ Web   │      │     │              │
└──────────────┘     └──────────────┘    └───────│──────┘     └──────────────┘
                                                 │
`[1:]
	d := d2target.NewDiagram()
	for i, position := range []label.Position{label.InsideTopLeft, label.InsideTopRight, label.InsideBottomLeft, label.InsideTopLeft} {
		id, x, y := string(rune('a'+i)), 200*i, 60.
		if position == label.InsideBottomLeft {
			y = 250
		}
		frame, app := textBox("Web", x, 90, 156, 126), textBox("App", x+49, 126, 58, 44)
		frame.ID, app.ID, frame.LabelPosition = id, id+".App", position.String()
		d.Shapes = append(d.Shapes, frame, app)
		if i < 3 {
			wire := textWire("Git", app.ID, geo.NewPoint(float64(x+78), y), geo.NewPoint(float64(x+78), min(max(y, 126), 170)))
			d.Connections = append(d.Connections, wire)
		}
	}
	// The title of an old sequence group stays off the first lifeline.
	d.Shapes[6].Blend = true
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A title can take the cell next to a box where a connection ends. Its
// arrowhead moves to the last free cell before the title.
func TestArrowheadClearOfTitle(t *testing.T) {
	want := `
     │            │             │              │                        │
     ▼            ▼             ▼              │               ▼────────┘
  Order        A - B         In use            │            Order
┌────────┐   ┌────────┐    ┌─────────┐  ┌──────▼──────┐   ┌────────┐
│        │   │        │    │         │  │  Payments   │   │        │
└────────┘   └────────┘    └─────────┘  │   ┌────┐    │   └────────┘
                                        │   │App │    │
┌────────┐   ┌────────┐    ┌─────────┐  │   └────┘    │   ┌────────┐
│        │   │        │    │         │  │             │   │        │
└────────┘   └────────┘    └─────────┘  └─────────────┘   └────────┘
  Order        A - B         In use                         Order
     ▲0..n        ▲  many       ▲                          ▲  1
     │            │             │                          │
`[1:]
	d := d2target.NewDiagram()
	box := func(id, title string, x, y, width, height int, position label.Position) {
		s := textBox(title, x, y, width, height)
		s.ID, s.LabelPosition = id, position.String()
		d.Shapes = append(d.Shapes, s)
	}
	// From above and from below, at either end of the connection, where the
	// title has a letter, a sign and a space.
	for i, title := range []string{"Order", "A - B", "In use"} {
		id, x := string(rune('a'+i)), 130*i
		box(id, title, x, 72, 98, 44, label.OutsideTopCenter)
		box(id+"2", title, x, 144, 98, 44, label.OutsideBottomCenter)
		up := textWire(id+"2", "", geo.NewPoint(float64(x+49), 188), geo.NewPoint(float64(x+49), 252))
		up.SrcArrow, up.DstArrow = up.DstArrow, up.SrcArrow
		d.Connections = append(d.Connections, textWire("", id, geo.NewPoint(float64(x+49), 0), geo.NewPoint(float64(x+49), 72)), up)
	}
	// Under the title of a container, and after a bend next to the title.
	box("d", "Payments", 390, 72, 136, 116, label.InsideTopCenter)
	box("d.App", "App", 429, 108, 58, 44, label.InsideMiddleCenter)
	box("e", "Order", 560, 72, 98, 44, label.OutsideTopCenter)
	box("e2", "Order", 560, 144, 98, 44, label.OutsideBottomCenter)
	d.Connections = append(d.Connections,
		textWire("", "d.App", geo.NewPoint(458, 0), geo.NewPoint(458, 108)),
		textWire("", "e", geo.NewPoint(700, 0), geo.NewPoint(700, 36), geo.NewPoint(609, 36), geo.NewPoint(609, 72)),
		textWire("", "e2", geo.NewPoint(573, 252), geo.NewPoint(573, 206)))
	// The labels at either end stay out of the title as well.
	d.Connections[1].SrcLabel = &d2target.Text{Label: "0..n"}
	d.Connections[3] = textWire("", "b2", geo.NewPoint(179, 252), geo.NewPoint(179, 188))
	d.Connections[3].DstLabel, d.Connections[8].DstLabel = &d2target.Text{Label: "many"}, &d2target.Text{Label: "1"}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The same holds for a slanted connection, which gets its bends in the text.
func TestSlantedArrowheadClearOfTitle(t *testing.T) {
	for x := 0; x < 240; x += 9 {
		for y := 90; y < 144; y += 9 {
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{textBox("Hub", 100, 0, 58, 44), textBox("Target dimension matrix", x, y, 78, 44)}
			d.Shapes[1].LabelPosition = label.OutsideTopCenter.String()
			d.Connections = []d2target.Connection{textWire("Hub", d.Shapes[1].ID, geo.NewPoint(130, 44), geo.NewPoint(float64(x+39), float64(y)))}
			got := renderText(t, d)
			if !strings.Contains(got, d.Shapes[1].Label) || strings.Count(got, "▼")+strings.Count(got, "◀")+strings.Count(got, "▶") != 1 {
				t.Errorf("box at %d, %d:\n%s", x, y, got)
			}
		}
	}
}

// Legs in line are drawn as one, which makes an earlier leg the last.
func TestArrowheadOfMergedLegs(t *testing.T) {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{textBox("Shop", 0, 0, 78, 44), textBox("Logs", 0, 140, 78, 44)}
	d.Connections = []d2target.Connection{textWire("Shop", "Logs", geo.NewPoint(39, 44), geo.NewPoint(39, 90), geo.NewPoint(39, 140))}
	if got := renderText(t, d); strings.Count(got, "▼") != 1 {
		t.Errorf("expected an arrowhead:\n%s", got)
	}
}

// A tab would move the rest of its row in a terminal.
func TestTabsInLabels(t *testing.T) {
	want := `
┌───────────────┐                       ┌──────┐
│               │                       │      │
│  if ok {      │                       │ Pay  │
│      return   │────────a    b────────▶│      │
│  }            │                 0    1│      │
└───────────────┘                       └──────┘
`[1:]
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{textBox("if ok {\n\treturn\n}", 0, 0, 156, 90), textBox("Pay", 390, 0, 78, 90)}
	wire := textWire(d.Shapes[0].ID, "Pay", geo.NewPoint(156, 45), geo.NewPoint(390, 45))
	wire.Label, wire.LabelPosition = "a\tb", label.InsideMiddleCenter.String()
	wire.DstLabel = &d2target.Text{Label: "0\t1"}
	d.Connections = []d2target.Connection{wire}
	if got := renderText(t, d); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if wire.DstLabel.Label != "0\t1" || !strings.Contains(d.Shapes[0].Label, "\t") {
		t.Error("the text export changed the diagram")
	}

	// The layout can break the lines of a message or a note.
	d = compileSequence(t, "layout: sequence\na -> b: Send it now\na.n: Check it now {shape: page}")
	for i := range d.Shapes {
		if s := &d.Shapes[i]; s.SequenceRole == "note" {
			s.WrappedLabel = "Check\tit\nnow"
		}
	}
	for i := range d.Connections {
		if c := &d.Connections[i]; c.SequenceRole == "message" {
			c.WrappedLabel = "Send\tit\nnow"
		}
	}
	if got := renderText(t, d); !strings.Contains(got, "Send    it") || !strings.Contains(got, "Check    it") {
		t.Errorf("got:\n%s", got)
	}
}
