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
