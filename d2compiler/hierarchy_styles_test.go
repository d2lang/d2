package d2compiler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

// layout: hierarchical only switches on layered layout. Every key must be accepted
// or refused as it is on the shape drawn in its place, and keep the same value:
// a rectangle, or on the diagram, the board, which has no shape.
func TestHierarchyTakesRectangleStyles(t *testing.T) {
	t.Parallel()

	keys := []struct{ key, value string }{
		{"style.opacity", "0.4"},
		{"style.stroke", "red"},
		{"style.fill", "honeydew"},
		{"style.fill-pattern", "dots"},
		{"style.stroke-width", "3"},
		{"style.stroke-dash", "4"},
		{"style.border-radius", "4"},
		{"style.animated", "true"},
		{"style.font", "mono"},
		{"style.font-size", "20"},
		{"style.font-color", "navy"},
		{"style.bold", "false"},
		{"style.italic", "true"},
		{"style.underline", "true"},
		{"style.text-transform", "uppercase"},
		{"style.shadow", "true"},
		{"style.multiple", "true"},
		{"style.double-border", "true"},
		{"style.3d", "true"},
		{"style.filled", "true"},
		{"width", "320"},
		{"height", "240"},
		{"icon", "https://icons.terrastruct.com/essentials/004-picture.svg"},
		{"icon.near", "top-left"},
		{"label.near", "bottom-center"},
		{"tooltip", "kept"},
		{"link", "https://example.com"},
		{"direction", "right"},
		{"near", "top-center"},
		{"constraint", "primary-key"},
	}
	// Each pair differs only in one line, of equal length, so that positions
	// in errors and keys match.
	sources := []struct {
		name, layout, object string
		shapes               [2]string
	}{
		{"container", "a: {\n  %s\n  x -> y\n  %s: %s\n}\n", "a", [2]string{"shape: rectangle    ", "layout: hierarchical"}},
		{"leaf", "a: {\n  %s\n  %s: %s\n}\nb\n", "a", [2]string{"shape: rectangle    ", "layout: hierarchical"}},
		{"glob", "*.%[2]s: %[3]s\na: {\n  %[1]s\n  x -> y\n}\n", "a", [2]string{"shape: rectangle    ", "layout: hierarchical"}},
		{"diagram", "%s\n%s: %s\nx -> y\n", "", [2]string{"# the board only    ", "layout: hierarchical"}},
	}
	for _, src := range sources {
		for _, k := range keys {
			t.Run(src.name+"/"+k.key, func(t *testing.T) {
				t.Parallel()
				var errs [2]string
				var attrs [2]string
				for i, shape := range src.shapes {
					g, _, err := d2compiler.Compile("styles.d2", strings.NewReader(fmt.Sprintf(src.layout, shape, k.key, k.value)), nil)
					if err != nil {
						errs[i] = err.Error()
						continue
					}
					obj := g.Root
					if src.object != "" {
						obj = findHierarchyStylesObject(t, g, src.object)
					}
					a := obj.Attributes
					a.Shape, a.Hierarchy, a.Layout = d2graph.Scalar{}, nil, nil
					b, err := json.Marshal(a)
					require.NoError(t, err)
					attrs[i] = string(b)
				}
				require.Equal(t, errs[0], errs[1], "accepted or refused unlike %q", src.shapes[0])
				require.Equal(t, attrs[0], attrs[1], "compiled unlike %q", src.shapes[0])
			})
		}
	}
}

// The position keywords stay refused inside a keyworded scope, also next to
// the styles it now takes.
func TestHierarchyStillRefusesPositions(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		`a: {
  layout: hierarchical
  style.3d: true
  style.double-border: true
  x -> y
  x.top: 20
  x.left: 20
}
`,
		`layout: hierarchical
style.double-border: true
x -> y
x.top: 20
x.left: 20
`,
	} {
		_, _, err := d2compiler.Compile("positions.d2", strings.NewReader(text), nil)
		require.Error(t, err)
		require.Equal(t, 2, strings.Count(err.Error(), `position keywords cannot be used with hierarchical layout`), err.Error())
		require.NotContains(t, err.Error(), "can only be applied")
	}
}

func findHierarchyStylesObject(t *testing.T, g *d2graph.Graph, id string) *d2graph.Object {
	t.Helper()
	for _, obj := range g.Objects {
		if obj.AbsID() == id {
			return obj
		}
	}
	t.Fatalf("object %q not found", id)
	return nil
}
