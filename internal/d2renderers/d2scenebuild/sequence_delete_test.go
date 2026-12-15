package d2scenebuild

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func TestSequenceDeleteMarker(t *testing.T) {
	s := effectTestShape("worker.delete", d2target.ShapeText, 10, 20, 16, 16)
	s.SequenceRole, s.Stroke, s.Opacity = "delete", "B1", 0.5
	doc := buildEffectsDocument(t, s)
	group := findSceneNode(t, doc.Root, s.ID)
	if len(group.Children) != 1 || group.Opacity != s.Opacity {
		t.Fatalf("expected one translucent marker, got %+v", group)
	}
	want := []d2scene.PathCommand{
		d2scene.MoveTo(11, 21), d2scene.LineTo(25, 35),
		d2scene.MoveTo(25, 21), d2scene.LineTo(11, 35),
	}
	path, ok := group.Children[0].Primitive.(d2scene.Path)
	if !ok || path.Stroke == nil || path.Stroke.Cap != d2scene.CapRound || path.Stroke.Width != 2 ||
		path.Fill != nil || !slices.Equal(path.Commands, want) {
		t.Fatalf("unexpected deletion marker: %+v", group.Children[0].Primitive)
	}
}
