package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestAutomaticActivationEndsClearWire(t *testing.T) {
	for name, middle := range map[string]string{
		"checkpoint": "p: {shape: sequence-diagram-checkpoint}",
		"repeat":     "API.p: {shape: actor}",
		"event":      "API.p: Sync {shape: diamond}",
	} {
		t.Run(name, func(t *testing.T) {
			g := compile(t, `Web; API; App
API.read: Read
API.write: Save
Web -> API.read: Fetch
App -> API.write: Update
`+middle+`
API.write -> App: Saved
API.read -> Web: Result`)
			checkCaptionClearance(t, g, "API.read", "API.write")
			span := obj(t, g, "API.write")
			caption := checkActivationCaption(t, g, "API.write", label.FromString(*span.LabelPosition))
			c := d2exporter.ToConnection(messages(g)[1], nil)
			lo, hi, ok := c.DstArrow.ProjectedBounds(c.Route[0], c.Route[1], c.StrokeWidth)
			if !ok || caption.Overlaps(*geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)) {
				t.Fatal("the activation label must clear the incoming arrowhead")
			}
		})
	}
}
