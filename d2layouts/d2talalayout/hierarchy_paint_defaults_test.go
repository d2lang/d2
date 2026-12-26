package d2talalayout

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The exporter draws layout: hierarchical as a rectangle, with a rectangle's
// default corners. Written out, those corners must not change the drawing.
func TestHierarchyDefaultCornersKeepDrawing(t *testing.T) {
	for _, names := range [][4]string{{"a", "b", "x", "z"}, {"queue", "store", "intake", "audit"}} {
		source := strings.NewReplacer("A", names[0], "B", names[1], "X", names[2], "Z", names[3]).Replace(`layout: hierarchical
A: {
  layout: hierarchical
  X -> Z
}
B: {y}
A.X -> B.y
B.y -> c
c -> d
`)
		t.Run(names[0], func(t *testing.T) {
			want := handoffGeometry(t, handoffGraph(t, source))
			corners := names[0] + ".style.border-radius: 10"
			if got := handoffGeometry(t, handoffGraph(t, source+corners+"\n")); !reflect.DeepEqual(want, got) {
				t.Fatalf("%s changed geometry", corners)
			}
		})
	}
}

// The optional passes judge a layout: hierarchical container or shape by the same
// painted style as the same one written as a rectangle.
func TestHierarchyRefinementStyleMatchesRectangle(t *testing.T) {
	for _, radius := range []string{"", "0", "3", "6", "10"} {
		t.Run("radius="+radius, func(t *testing.T) {
			styles := func(shape string) map[string]string {
				source := fmt.Sprintf("group: {\n  %s\n  x -> y\n}\nsingle: {%[1]s}\n", shape)
				if radius != "" {
					source += fmt.Sprintf("group.style.border-radius: %s\nsingle.style.border-radius: %[1]s\n", radius)
				}
				g := handoffGraph(t, source)
				out := map[string]string{}
				for _, o := range g.Objects {
					b, err := json.Marshal(refinementShapeStyle(g, o))
					if err != nil {
						t.Fatal(err)
					}
					out[o.AbsID()] = string(b)
				}
				return out
			}
			if want, got := styles("shape: rectangle"), styles("layout: hierarchical"); !reflect.DeepEqual(want, got) {
				t.Fatalf("hierarchy styles %v, want the rectangle's %v", got, want)
			}
		})
	}
}
