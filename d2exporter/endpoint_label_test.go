package d2exporter_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileExportArrowheads(t *testing.T, input string, themeID int64) *d2target.Diagram {
	t.Helper()
	g, _, err := d2compiler.Compile("", strings.NewReader(input), nil)
	require.NoError(t, err)
	require.NoError(t, g.ApplyTheme(themeID))
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	require.NoError(t, g.SetDimensions(nil, ruler, nil, nil))
	for _, obj := range g.Objects {
		obj.Box.TopLeft = geo.NewPoint(0, 0)
	}
	d, err := d2exporter.Export(context.Background(), g, nil, nil)
	require.NoError(t, err)
	return d
}

func TestExportEndpointLabelPillDefaultsAndStyles(t *testing.T) {
	t.Parallel()

	input := `
a -> b: {
  source-arrowhead: {
    label: "POST /pay"
  }
  target-arrowhead: {
    shape: diamond
    label: "200 OK"
    style: {
      filled: true
      fill: "#ECFDF5"
      stroke: "#10B981"
      stroke-width: 1.5
      border-radius: 6
      font-color: "#065F46"
      font-size: 11
      bold: true
      italic: false
      underline: true
      font: mono
      opacity: 0.9
    }
  }
}
b -> c: {
  source-arrowhead: {
    label: "bare"
    style.fill: transparent
  }
  target-arrowhead: {
    label: "tinted"
    style.fill: "#FEF3C7"
    style.font-color: "#92400E"
  }
}
c -> d: {
  source-arrowhead: {
    label: "hollow"
    style.fill: transparent
    style.stroke: "#059669"
  }
}
`
	d := compileExportArrowheads(t, input, 0)
	require.Len(t, d.Connections, 3)

	// Default pill on a -> b source
	src := d.Connections[0].SrcLabel
	require.NotNil(t, src)
	require.Equal(t, "POST /pay", src.Label)
	require.Equal(t, 13, src.FontSize)
	require.Equal(t, "default", src.FontFamily)
	require.False(t, src.Italic)
	require.False(t, src.Bold)
	require.Equal(t, "N1", src.Color)
	require.Equal(t, "B5", src.LabelFill)
	require.Equal(t, "B2", src.LabelStroke)
	require.Equal(t, 1.0, src.LabelStrokeWidth)
	require.Nil(t, src.LabelBorderRadius)
	require.Nil(t, src.LabelOpacity)
	require.True(t, src.HasEndpointLabelPill())

	// Fully custom styled pill + filled diamond marker on a -> b target
	require.Equal(t, d2target.FilledDiamondArrowhead, d.Connections[0].DstArrow)
	dst := d.Connections[0].DstLabel
	require.NotNil(t, dst)
	require.Equal(t, "200 OK", dst.Label)
	require.Equal(t, 11, dst.FontSize)
	require.Equal(t, "mono", dst.FontFamily)
	require.True(t, dst.Bold)
	require.False(t, dst.Italic)
	require.True(t, dst.Underline)
	require.Equal(t, "#065F46", dst.Color)
	require.Equal(t, "#ECFDF5", dst.LabelFill)
	require.Equal(t, "#10B981", dst.LabelStroke)
	require.Equal(t, 1.5, dst.LabelStrokeWidth)
	require.NotNil(t, dst.LabelBorderRadius)
	require.Equal(t, 6.0, *dst.LabelBorderRadius)
	require.NotNil(t, dst.LabelOpacity)
	require.Equal(t, 0.9, *dst.LabelOpacity)
	require.True(t, dst.HasEndpointLabelPill())

	// Transparent opt-out (bare text, no pill)
	bare := d.Connections[1].SrcLabel
	require.NotNil(t, bare)
	require.Empty(t, bare.LabelFill)
	require.Empty(t, bare.LabelStroke)
	require.Zero(t, bare.LabelStrokeWidth)
	require.False(t, bare.HasEndpointLabelPill())

	// Custom fill without stroke omits default B2 border so it doesn't clash
	tinted := d.Connections[1].DstLabel
	require.NotNil(t, tinted)
	require.Equal(t, "#FEF3C7", tinted.LabelFill)
	require.Empty(t, tinted.LabelStroke)
	require.Zero(t, tinted.LabelStrokeWidth)
	require.Equal(t, "#92400E", tinted.Color)
	require.True(t, tinted.HasEndpointLabelPill())

	// Hollow outline pill (fill: transparent + explicit stroke)
	hollow := d.Connections[2].SrcLabel
	require.NotNil(t, hollow)
	require.Empty(t, hollow.LabelFill)
	require.Equal(t, "#059669", hollow.LabelStroke)
	require.Equal(t, 1.0, hollow.LabelStrokeWidth)
	require.True(t, hollow.HasEndpointLabelPill())

	// Terminal theme (NoCornerRadius) defaults pill radius to 0
	terminal := compileExportArrowheads(t, `a -> b: { source-arrowhead: "GET" }`, 300)
	require.NotNil(t, terminal.Connections[0].SrcLabel.LabelBorderRadius)
	require.Equal(t, 0.0, *terminal.Connections[0].SrcLabel.LabelBorderRadius)

	// C4's B5 is too dark to read the label on.
	c4 := compileExportArrowheads(t, `a -> b: { source-arrowhead: "GET"; target-arrowhead: "OK" {style.fill: pink} }`, 303)
	require.Equal(t, "N7", c4.Connections[0].SrcLabel.LabelFill)
	require.Equal(t, "pink", c4.Connections[0].DstLabel.LabelFill)

	// Verify SVG rendering succeeds and emits pill rect + styled text
	for i := range d.Connections {
		d.Connections[i].Route = []*geo.Point{geo.NewPoint(0, float64(i*80)), geo.NewPoint(240, float64(i*80))}
	}
	terminal.Connections[0].Route = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(240, 0)}

	svgBytes, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	svgStr := string(svgBytes)
	require.Contains(t, svgStr, `class="shape stroke-B2 fill-B5"`)
	require.Contains(t, svgStr, `fill="#ECFDF5"`)
	require.Contains(t, svgStr, `stroke="#10B981"`)
	require.Contains(t, svgStr, `rx="6"`)
	require.Contains(t, svgStr, `text-mono-bold text-underline`)
	require.Contains(t, svgStr, `style="opacity:0.9"`)

	termBytes, err := d2svg.Render(terminal, nil)
	require.NoError(t, err)
	require.Contains(t, string(termBytes), `GET`)
}

// Any layout can leave a wire's last turn closer to a shape than the corner radius.
func TestShortEndsKeepArrowheadsForward(t *testing.T) {
	t.Parallel()
	// Both ends: a long run, then one too short for the default corner.
	routes := [][]*geo.Point{
		{geo.NewPoint(0, 0), geo.NewPoint(4, 0), geo.NewPoint(4, 100)},
		{geo.NewPoint(0, 0), geo.NewPoint(100, 0), geo.NewPoint(100, 4)},
	}
	for _, style := range []string{"", "style.stroke-width: 8", "style.border-radius: 40"} {
		g, _, err := d2compiler.Compile("", strings.NewReader("a <-> b: {"+style+"}\na <-> b: {"+style+"}"), nil)
		require.NoError(t, err)
		require.NoError(t, g.ApplyTheme(0))
		for _, obj := range g.Objects {
			obj.Box = geo.NewBox(geo.NewPoint(0, 0), 50, 50)
		}
		for i, e := range g.Edges {
			e.Route = routes[i]
		}
		d, err := d2exporter.Export(context.Background(), g, nil, nil)
		require.NoError(t, err)
		for i, c := range d.Connections {
			src, dst := c.ArrowheadAdjustmentsForWidths(g.Edges[i].EndpointStrokeWidths())
			var points []geo.Point
			for cmd := range c.PathCommands(src, dst) {
				points = append(points, cmd.End)
			}
			last := len(points) - 1
			require.Greater(t, points[1].X, points[0].X, "%q route %d leaves backwards", style, i)
			require.Greater(t, points[last].Y, points[last-1].Y, "%q route %d arrives backwards", style, i)
		}
	}
}

func TestEndpointLabelDarkThemeAndGradients(t *testing.T) {
	t.Parallel()

	t.Run("dark-theme-css", func(t *testing.T) {
		t.Parallel()
		d := compileExportArrowheads(t, `a -> b: { source-arrowhead: "req" }`, 0)
		d.Connections[0].Route = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(240, 0)}
		darkID := int64(200)
		svgBytes, err := d2svg.Render(d, &d2svg.RenderOpts{DarkThemeID: &darkID})
		require.NoError(t, err)
		svgStr := string(svgBytes)
		require.Contains(t, svgStr, `@media screen and (prefers-color-scheme:dark)`)
		require.Contains(t, svgStr, `.fill-B5`)
		require.Contains(t, svgStr, `.stroke-B2`)
		require.Contains(t, svgStr, `class="shape stroke-B2 fill-B5"`)
		// In dual-theme CSS mode, the pill rect must not hardcode light fill/stroke attributes.
		rectIdx := strings.Index(svgStr, `class="shape stroke-B2 fill-B5"`)
		require.Greater(t, rectIdx, 0)
		tagStart := strings.LastIndex(svgStr[:rectIdx], "<rect ")
		tagEnd := strings.Index(svgStr[tagStart:], "/>") + tagStart
		pillTag := svgStr[tagStart:tagEnd]
		require.NotContains(t, pillTag, ` fill="#`)
		require.NotContains(t, pillTag, ` stroke="#`)
	})

	t.Run("gradients-defined-and-non-mutating", func(t *testing.T) {
		t.Parallel()
		input := `
a -> b: {
  source-arrowhead: {
    label: "line1\nline2"
    style: {
      fill: "linear-gradient(45deg, #EFF6FF, #DBEAFE)"
      stroke: "linear-gradient(135deg, #3B82F6, #1D4ED8)"
      font-color: "linear-gradient(30deg, #1E3A8A, #7C3AED)"
    }
  }
}
`
		d := compileExportArrowheads(t, input, 0)
		d.Connections[0].Route = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(280, 0)}

		origSrc := *d.Connections[0].SrcLabel
		first, err := d2svg.Render(d, nil)
		require.NoError(t, err)
		second, err := d2svg.Render(d, nil)
		require.NoError(t, err)
		require.Equal(t, string(first), string(second), "repeated renders must be idempotent")
		require.Equal(t, origSrc, *d.Connections[0].SrcLabel, "Render must not mutate caller SrcLabel")

		svgStr := string(first)
		urlRe := regexp.MustCompile(`url\(['"]?#([^'"\)]+)['"]?\)`)
		matches := urlRe.FindAllStringSubmatch(svgStr, -1)
		require.NotEmpty(t, matches)
		for _, m := range matches {
			id := m[1]
			require.Contains(t, svgStr, `id="`+id+`"`, "referenced gradient %q missing from <defs>", id)
		}
	})
}
