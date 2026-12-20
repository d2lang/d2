package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestEndpointLabelsUseClearRow(t *testing.T) {
	board := d2target.NewDiagram()
	for i, id := range []string{"Browser", "Auth"} {
		node := d2target.BaseShape()
		node.ID, node.Type, node.Label = id, d2target.ShapeRectangle, id
		node.Pos.X, node.Width, node.Height = i*520, 110, 80
		board.Shapes = append(board.Shapes, *node)
	}
	edge := d2target.BaseConnection()
	edge.Src, edge.Dst, edge.DstArrow = "Browser", "Auth", d2target.TriangleArrowhead
	edge.Route = geo.Route{{X: 110, Y: 40}, {X: 520, Y: 40}}
	edge.SrcLabel = &d2target.Text{Label: "verify", LabelWidth: 44, LabelHeight: 20}
	edge.DstLabel = &d2target.Text{Label: "OK", LabelWidth: 20, LabelHeight: 20}
	edge.Label, edge.LabelWidth, edge.LabelHeight = "HTTPS", 44, 20

	for _, position := range []label.Position{label.OutsideTopCenter, label.OutsideBottomCenter} {
		edge.LabelPosition = position.String()
		board.Connections = []d2target.Connection{*edge}
		output, err := d2ascii.Render(log.WithDefault(t.Context()), board, &d2ascii.RenderOpts{Charset: d2ascii.ASCII})
		if err != nil {
			t.Fatal(err)
		}
		order := []string{"HTTPS", ">", "verify"}
		if position == label.OutsideBottomCenter {
			order = []string{"verify", ">", "HTTPS"}
		}
		rows := strings.Split(string(output), "\n")
		cursor := 0
		for _, row := range rows {
			if strings.Contains(row, "verify") != strings.Contains(row, "OK") {
				t.Fatalf("endpoint labels must share a row:\n%s", output)
			}
			if cursor < len(order) && strings.Contains(row, order[cursor]) {
				cursor++
			}
		}
		if cursor != len(order) {
			t.Fatalf("expected %v on successive rows:\n%s", order, output)
		}
	}
}

func TestMultilineCaptionClearsEndpointLabels(t *testing.T) {
	for _, reversed := range []bool{false, true} {
		board := d2target.NewDiagram()
		for i, id := range []string{"a", "b"} {
			node := d2target.BaseShape()
			node.ID, node.Type, node.Label = id, d2target.ShapeRectangle, id
			node.Pos.X, node.Width, node.Height = i*300, 90, 60
			board.Shapes = append(board.Shapes, *node)
		}
		edge := d2target.BaseConnection()
		edge.Src, edge.Dst = "a", "b"
		edge.Route = geo.Route{{X: 90, Y: 30}, {X: 300, Y: 30}}
		arrow := ">"
		if reversed {
			edge.Src, edge.Dst = edge.Dst, edge.Src
			edge.Route[0], edge.Route[1] = edge.Route[1], edge.Route[0]
			arrow = "<"
		}
		edge.DstArrow = d2target.TriangleArrowhead
		edge.SrcLabel = &d2target.Text{Label: "SENT\nLOCAL", LabelWidth: 42, LabelHeight: 38}
		edge.DstLabel = &d2target.Text{Label: "ACK\nREMOTE", LabelWidth: 54, LabelHeight: 38}
		for _, tc := range []struct {
			position label.Position
			caption  string
			rows     []string
		}{
			{label.OutsideTopCenter, "DEPLOY\nSTATUS\nProduction deployment", []string{"DEPLOY", "STATUS", "Production deployment", arrow, "SENT", "LOCAL"}},
			{label.OutsideBottomCenter, "DEPLOY\nSTATUS\nProduction deployment", []string{"SENT", "LOCAL", arrow, "DEPLOY", "STATUS", "Production deployment"}},
			// The text grid can need more vertical room than the graphical label bounds.
			{label.OutsideTopCenter, "One\nTwo\nThree\nFour\nFive\nSix", []string{"One", "Two", "Three", "Four", "Five", "Six", arrow, "SENT", "LOCAL"}},
			{label.OutsideBottomCenter, "One\nTwo\nThree\nFour\nFive\nSix", []string{"SENT", "LOCAL", arrow, "One", "Two", "Three", "Four", "Five", "Six"}},
			// A tall, narrow caption fits the cell budget in both directions.
			{label.OutsideTopCenter, strings.Repeat("é\n", 99) + "終", []string{"é", "終", arrow, "SENT", "LOCAL"}},
			{label.InsideMiddleCenter, "DEPLOY\nSTATUS\nProduction deployment", []string{"SENT", "LOCAL", "DEPLOY", "STATUS", "Production deployment"}},
			// This inline caption spans the arrow, so the canvas inserts it above the wire.
			{label.InsideMiddleCenter, "Production deployment completed\nDelivered", []string{"SENT", "LOCAL", "Production deployment completed", "Delivered", arrow}},
			{label.InsideMiddleCenter, "", []string{arrow, "SENT", "LOCAL"}},
		} {
			edge.Label, edge.LabelPosition = tc.caption, tc.position.String()
			edge.LabelWidth, edge.LabelHeight = 165, 57
			board.Connections = []d2target.Connection{*edge}
			out, err := d2ascii.Render(log.WithDefault(t.Context()), board, &d2ascii.RenderOpts{Charset: d2ascii.ASCII, MaxCells: 10_000})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(out), "é") != strings.Count(tc.caption, "é") {
				t.Fatalf("%s %s caption rows clipped", arrow, tc.position)
			}
			for _, line := range []string{"SENT", "LOCAL", "ACK", "REMOTE"} {
				if strings.Count(string(out), line) != 1 {
					t.Fatalf("%s %s endpoint text %q must appear once:\n%s", arrow, tc.position, line, out)
				}
			}
			next := 0
			for row := range strings.SplitSeq(string(out), "\n") {
				if strings.Contains(row, "SENT") != strings.Contains(row, "ACK") ||
					strings.Contains(row, "LOCAL") != strings.Contains(row, "REMOTE") {
					t.Fatalf("%s %s endpoint rows are incomplete:\n%s", arrow, tc.position, out)
				}
				if next < len(tc.rows) && strings.Contains(row, tc.rows[next]) {
					next++
				}
			}
			if next < len(tc.rows) {
				t.Fatalf("%s %s missing or misplaced %q:\n%s", arrow, tc.position, tc.rows[next], out)
			}
		}
	}
}

func TestSubcellOffsetKeepsStraightRoute(t *testing.T) {
	board := d2target.NewDiagram()
	src, dst := d2target.BaseShape(), d2target.BaseShape()
	src.ID, src.Type, src.Label = "A", d2target.ShapeStoredData, "Cache"
	src.Pos.X, src.Pos.Y, src.Width, src.Height = 33, 21, 141, 44
	dst.ID, dst.Type, dst.Label = "B", d2target.ShapePerson, "Reader"
	dst.Pos.X, dst.Pos.Y, dst.Width, dst.Height = 72, 152, 63, 66
	board.Shapes = []d2target.Shape{*src, *dst}
	edge := d2target.BaseConnection()
	edge.Src, edge.Dst, edge.DstArrow = "A", "B", d2target.TriangleArrowhead
	render := func(x float64) string {
		t.Helper()
		edge.Route = geo.Route{{X: 103, Y: 65}, {X: x, Y: 152}}
		board.Connections = []d2target.Connection{*edge}
		out, err := d2ascii.Render(t.Context(), board, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if want, got := render(103), render(103.5); got != want {
		t.Errorf("a subcell offset changed a straight wire\n%s\n%s", want, got)
	}
}
