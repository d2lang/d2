package d2scenebuild

import (
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func TestSequenceTitleIconInTab(t *testing.T) {
	s := effectTestShape("frame", d2target.ShapeRectangle, 20, 20, 150, 100)
	s.SequenceRole, s.Icon = "group", testRasterAssetURL(t)
	s.Label, s.LabelPosition, s.LabelFill = "Apply", "INSIDE_TOP_LEFT", "#caf"
	s.LabelWidth, s.LabelHeight, s.FontSize, s.Color = 40, 20, 16, "#000"
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{s}
	doc, err := Build(t.Context(), d, Options{Assets: testAssetOptions(t)})
	if err != nil {
		t.Fatal(err)
	}
	icon := findSceneNode(t, doc.Root, "frame:icon").Primitive.(d2scene.Image)
	if icon.Box != (d2scene.Box{X: 25, Y: 25, Width: 20, Height: 20}) {
		t.Fatalf("icon on tab = %+v", icon.Box)
	}
	nodes := childIDs(findSceneNode(t, doc.Root, "frame").Children)
	if nodes[len(nodes)-1] != "frame:icon" {
		t.Fatalf("icon must paint above the tab: %v", nodes)
	}
}
