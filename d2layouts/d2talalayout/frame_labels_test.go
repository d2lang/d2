package d2talalayout_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// frameLabelModes lays a source out without ranking, with ranking at the root
// only, and with every frame ranked as well.
func frameLabelModes(frames ...string) []struct{ name, header string } {
	keyword := func(direction string) string {
		header := "layout: hierarchical\ndirection: " + direction + "\n"
		for _, frame := range frames {
			header += frame + ": {layout: hierarchical; direction: " + direction + "}\n"
		}
		return header
	}
	return []struct{ name, header string }{
		{"default", ""},
		{"root keyword", "layout: hierarchical\n"},
		{"keyword", keyword("down")},
		{"keyword up", keyword("up")},
	}
}

// assertLabelsInsideFrames checks that each connection label lies inside every
// container that holds the connection's whole route, that is one holding both
// ends, including an end that holds the other. It also checks that no label
// covers a shape without children. It returns how many such pairs it checked.
func assertLabelsInsideFrames(t *testing.T, diagram *d2target.Diagram) int {
	t.Helper()
	within := func(id, frame string) bool { return id == frame || strings.HasPrefix(id, frame+".") }
	boxes := map[string]geo.Box{}
	parents := map[string]bool{}
	for _, shape := range diagram.Shapes {
		boxes[shape.ID] = *geo.NewBox(geo.NewPoint(float64(shape.Pos.X), float64(shape.Pos.Y)), float64(shape.Width), float64(shape.Height))
		if i := strings.LastIndexByte(shape.ID, '.'); i >= 0 {
			parents[shape.ID[:i]] = true
		}
	}
	checked := 0
	for _, connection := range diagram.Connections {
		if connection.Label == "" {
			continue
		}
		text := *geo.NewBox(connection.GetLabelTopLeft(), float64(connection.LabelWidth), float64(connection.LabelHeight))
		for id, box := range boxes {
			if !parents[id] {
				if text.Overlaps(box) {
					t.Errorf("label of %s at %v (%g×%g) covers %s at %v (%g×%g)", connection.ID, *text.TopLeft, text.Width, text.Height, id, *box.TopLeft, box.Width, box.Height)
				}
				continue
			}
			if !within(connection.Src, id) || !within(connection.Dst, id) || connection.Src == id && connection.Dst == id {
				continue
			}
			checked++
			if text.TopLeft.X < box.TopLeft.X || text.TopLeft.Y < box.TopLeft.Y ||
				text.TopLeft.X+text.Width > box.TopLeft.X+box.Width || text.TopLeft.Y+text.Height > box.TopLeft.Y+box.Height {
				t.Errorf("label of %s at %v (%g×%g) is not inside %s at %v (%g×%g)", connection.ID, *text.TopLeft, text.Width, text.Height, id, *box.TopLeft, box.Width, box.Height)
			}
		}
	}
	return checked
}

// A connection between a container and one of its own shapes runs entirely
// inside that container, so its label belongs inside the container as well,
// not across the border where the route leaves the container's edge.
func TestContainerEndpointLabelStaysInside(t *testing.T) {
	for _, tc := range []struct {
		name, frame, source string
	}{
		{"to child", "frame", "frame.alpha -> frame.beta: a to b\nframe -> frame.beta: frame to b\n"},
		{"from child", "frame", "frame.alpha -> frame.beta: a to b\nframe.beta -> frame: b to frame\n"},
		{"other names", "team", "team.lead -> team.dev: plans\nteam -> team.dev: assigns\n"},
		{"lone child", "store", "store.disk\nstore -> store.disk: writes\n"},
		{"nested", "outer", "outer.inner.leaf -> outer.inner.other: next\nouter -> outer.inner.leaf: reaches\n"},
	} {
		for _, mode := range frameLabelModes(tc.frame) {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				diagram := compileDefaultMode(t, mode.header+tc.source)
				if checked := assertLabelsInsideFrames(t, diagram); checked == 0 {
					t.Fatal("no connection runs inside a container")
				}
			})
		}
	}
}

// A frame is fitted to its shapes, so a label beside a connection inside it
// can be much wider than the frame. The frame must make room for the label,
// on whichever side of the connection is free, without bending it.
func TestFrameMakesRoomForConnectionLabel(t *testing.T) {
	const long = "this label is much wider than the two shapes it joins"
	for _, tc := range []struct {
		name, source string
		frames       []string
	}{
		{"alone", "frame: {start -> finish: " + long + "}\n", []string{"frame"}},
		{"between neighbors", "build: {one -> two}\nframe: {start -> finish: " + long + "}\nrelease: {three -> four}\n", []string{"build", "frame", "release"}},
		{"nested", "outer: {inner: {start -> finish: " + long + "}}\n", []string{"outer", "outer.inner"}},
		{"other names", "pipeline: {fetch -> parse: every record goes through the slow parser first}\n", []string{"pipeline"}},
		{"written backwards", "frame: {finish <- start: " + long + "}\n", []string{"frame"}},
		{"beside another pair", "frame: {start -> finish: " + long + "\nother -> more: short}\n", []string{"frame"}},
		{"entered from outside", "frame: {start -> finish: " + long + "}\nfar -> frame.finish\n", []string{"frame"}},
	} {
		for _, mode := range frameLabelModes(tc.frames...) {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				diagram := compileDefaultMode(t, mode.header+tc.source)
				if checked := assertLabelsInsideFrames(t, diagram); checked == 0 {
					t.Fatal("no connection runs inside a container")
				}
				for _, connection := range diagram.Connections {
					if connection.Label != "" && len(connection.Route) != 2 {
						t.Errorf("%s bends to make room for its label: %s", connection.ID, geo.Points(connection.Route).ToString())
					}
				}
			})
		}
	}
}

// The caption can sit beside a short, bent segment on either side of a
// fork. The return path of the other branch can pass above the title.
func TestFrameContainsForkConnections(t *testing.T) {
	const caption = "send the pending changes to the review queue"
	for _, fork := range []struct{ name, body string }{
		{"split", "start -> draft: " + caption + "\nstart -> review\ndraft -> done\nreview -> done"},
		{"join", "start -> draft\nstart -> review\ndraft -> done: " + caption + "\nreview -> done"},
		{"wide", "start -> draft\nstart -> review\nstart -> publish\ndraft -> done: " + caption + " before publication\nreview -> done\npublish -> done"},
	} {
		for _, mode := range frameLabelModes("stage") {
			t.Run(fork.name+"/"+mode.name, func(t *testing.T) {
				d := compileDefaultMode(t, mode.header+"stage: {\n"+fork.body+"\n}")
				if checked := assertLabelsInsideFrames(t, d); checked != 1 {
					t.Fatalf("checked %d captions, want 1", checked)
				}
				assertZeroBundleLabelOverlaps(t, d)
				frame := shapeMap(d)["stage"]
				box := geo.NewBox(geo.NewPoint(float64(frame.Pos.X), float64(frame.Pos.Y)), float64(frame.Width), float64(frame.Height))
				for _, edge := range d.Connections {
					for _, point := range edge.Route {
						if !box.Contains(point) {
							t.Fatalf("connection %s leaves the frame at %v", edge.ID, *point)
						}
					}
				}
			})
		}
	}
}
