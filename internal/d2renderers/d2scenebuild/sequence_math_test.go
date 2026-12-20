package d2scenebuild

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestSequenceMathFill(t *testing.T) {
	d := validDiagram()
	c := &d.Connections[0]
	c.SequenceRole = "message"
	c.Text = d2target.Text{Label: "x+y", Language: "latex", LabelWidth: 48, LabelHeight: 18, FontSize: 16}
	c.LabelPosition = "INSIDE_MIDDLE_CENTER"
	c.LabelPercentage = .5
	c.Color = "#000000"
	c.Fill = "#00ff00"
	doc, err := Build(t.Context(), d, Options{Assets: testAssetOptions(t)})
	if err != nil {
		t.Fatal(err)
	}
	findSceneNode(t, doc.Root, "a-b:label-fill")
	findSceneNode(t, doc.Root, "a-b:label:0")
}
