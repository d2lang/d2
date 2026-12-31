package d2ascii_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Changing the label can turn these two connections from vertical to
// horizontal. Neither placement may cost a box its top border.
func TestWireLabelBesideBox(t *testing.T) {
	for _, tc := range []struct{ text, ascii, unicode string }{
		{"write events", "+----+ write events |", "┌────┐ write events │"},
		{"replication", "replication      |\n|   +-----+      +-----+", "replication      │\n│   ┌─────┐      ┌─────┐"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			board, _, err := d2lib.Compile(t.Context(), `prod: {
  ui -> api
  east -> west: `+tc.text+`
}`, &d2lib.CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout})
			if err != nil {
				t.Fatal(err)
			}
			for mode, want := range map[d2ascii.Charset]string{d2ascii.ASCII: tc.ascii, d2ascii.Unicode: tc.unicode} {
				out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(out), want) || strings.Count(string(out), tc.text) != 1 {
					t.Errorf("expected an intact border and one label:\n%s", out)
				}
			}
		})
	}
}

// Both labels are centered on the row of e's bottom border. Moving the
// left one across the box would put it on the right wire instead.
func TestVerticalLabelsStayOnTheirWires(t *testing.T) {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{
		textBox("a", 21, 12, 39, 44), textBox("b", 21, 240, 39, 44),
		textBox("d", 89, 12, 40, 44), textBox("e", 90, 126, 39, 44),
		textBox("g", 157, 12, 40, 44), textBox("h", 158, 240, 39, 44),
	}
	left := textWire("a", "b", geo.NewPoint(41, 56), geo.NewPoint(41, 240))
	right := textWire("g", "h", geo.NewPoint(177.5, 56), geo.NewPoint(177.5, 240))
	left.Label, right.Label = "replication", "inspection"
	left.LabelPosition, right.LabelPosition = label.InsideMiddleCenter.String(), label.InsideMiddleCenter.String()
	d.Connections = []d2target.Connection{
		left, textWire("d", "e", geo.NewPoint(109.5, 56), geo.NewPoint(109.5, 126)), right,
	}
	for range 2 {
		for mode, want := range map[d2ascii.Charset]string{
			d2ascii.ASCII:   "|    +--+ inspection\nreplication        |",
			d2ascii.Unicode: "│    └──┘ inspection\nreplication        │",
		} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			if !strings.Contains(text, want) || strings.Count(text, left.Label) != 1 || strings.Count(text, right.Label) != 1 {
				t.Errorf("expected both labels on their own wires beside an intact box:\n%s", out)
			}
		}
		slices.Reverse(d.Connections)
	}
}

// The two outer wires leave eleven columns for the middle caption.
func TestWireLabelInNarrowGap(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"send lock data", "│ send lock │\n  │   data    │"},
		{"在家测试两次", "│ 在家测试两│\n  │    次     │"},
	} {
		d, _, err := d2lib.Compile(t.Context(), "a -> b\nc -> d: "+tc.text+"\ne -> f", &d2lib.CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout})
		if err != nil {
			t.Fatal(err)
		}
		if got := renderText(t, d); !strings.Contains(got, tc.want) {
			t.Errorf("expected both outer wires to continue beside the wrapped caption:\n%s", got)
		}
	}
}

// Measure only the renderer. A short, unobstructed caption should not
// require recomputing the bounds of every shape on the board.
func BenchmarkVerticalWireLabels(b *testing.B) {
	d := d2target.NewDiagram()
	for i := range 301 {
		id, y := strconv.Itoa(i), i*144
		d.Shapes = append(d.Shapes, textBox(id, 0, y, 78, 44))
		if i > 0 {
			edge := textWire(strconv.Itoa(i-1), id, geo.NewPoint(39, float64(y-100)), geo.NewPoint(39, float64(y)))
			edge.Label, edge.LabelPosition = "ok", label.InsideMiddleCenter.String()
			d.Connections = append(d.Connections, edge)
		}
	}
	for b.Loop() {
		if _, err := d2ascii.Render(b.Context(), d, nil); err != nil {
			b.Fatal(err)
		}
	}
}
