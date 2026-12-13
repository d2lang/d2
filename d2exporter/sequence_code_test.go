package d2exporter_test

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/textmeasure"
)

const orderBody = "{\n  \"sku\": \"Tea<&>\",\n\n  \"quantity\": 2,\n  \"客户收货地址\": \"京都市左京区\"\n}"
const orderTitle = "**POST /orders**\n\n```json\n" + orderBody + "\n```"

func TestSequenceCodeLabels(t *testing.T) {
	for _, tag := range []string{"md", "json", "nested"} {
		t.Run(tag, func(t *testing.T) {
			src := orderBody
			language := tag
			switch tag {
			case "md":
				src = orderTitle
			case "nested":
				language = "md"
				src = "- " + strings.ReplaceAll(orderTitle, "\n", "\n    ") + "\n\n    Confirmed"
			}
			input := "shape: sequence-diagram {numbered: inline}\nApp -> API: |" + language + "\n" + src + "\n|\nAPI -> App: 201 Created"
			d, err := compile(t.Context(), input)
			require.NoError(t, err)
			var messages []d2target.Connection
			for _, c := range d.Connections {
				if c.SequenceRole == "message" {
					messages = append(messages, c)
				}
			}
			require.Len(t, messages, 2)
			message := messages[0]
			require.Equal(t, src, message.Label)
			require.Equal(t, 1, message.SequenceNumber)
			require.Equal(t, 2, messages[1].SequenceNumber)
			require.Greater(t, message.LabelHeight, 2*textmeasure.Padding_pre)
			require.Greater(t, messages[1].GetLabelTopLeft().Y, message.GetLabelTopLeft().Y+float64(message.LabelHeight))

			for _, theme := range []int64{0, 104, 200} {
				out, err := d2svg.Render(d, &d2svg.RenderOpts{ThemeID: &theme})
				require.NoError(t, err)
				var parsed any
				require.NoError(t, xml.Unmarshal(out, &parsed))
				svg := string(out)
				require.Equal(t, 1, strings.Count(svg, ">1.</text>"))
				require.Equal(t, 1, strings.Count(svg, ">2. 201 Created</text>"))
				require.Contains(t, svg, "Tea&lt;&amp;&gt;")
				require.Contains(t, svg, "fill-N6 stroke-N4")
				require.Contains(t, svg, "md-text text-mono fill-B1")
				require.NotContains(t, svg, "light-code")

				doc, err := d2scenebuild.Build(t.Context(), d, d2scenebuild.Options{ThemeID: &theme})
				require.NoError(t, err)
				var panel d2scene.Rect
				var ordinal, first, sku, qty, key, value, last d2scene.TextRun
				var walk func(*d2scene.Node)
				walk = func(n *d2scene.Node) {
					if strings.HasPrefix(n.ID, message.ID+":markdown:") {
						switch v := n.Primitive.(type) {
						case d2scene.Rect:
							panel = v
						case d2scene.TextRun:
							switch v.Text {
							case "1.":
								ordinal = v
							case "POST /orders":
								first = v
							case "{":
								if tag == "json" {
									first = v
								}
							case `"sku"`:
								sku = v
							case `"quantity"`:
								qty = v
							case `"客户收货地址"`:
								key = v
							case `"京都市左京区"`:
								value = v
							case "Confirmed":
								last = v
							}
						}
					}
					for _, child := range n.Children {
						walk(child)
					}
				}
				walk(doc.Root)
				require.NotNil(t, panel.Fill)
				require.NotNil(t, panel.Stroke)
				require.NotEmpty(t, first.Text)
				require.NotEmpty(t, ordinal.Text)
				require.Equal(t, first.Origin.Y, ordinal.Origin.Y)
				require.Less(t, ordinal.Origin.X, first.Origin.X)
				require.InDelta(t, 2*textmeasure.LineHeight_pre*sku.Font.Size, qty.Origin.Y-sku.Origin.Y, 0.01)
				require.Equal(t, sku.Origin.X, qty.Origin.X)
				require.Greater(t, sku.Origin.X, panel.Box.X)
				require.Less(t, qty.Origin.Y, panel.Box.Y+panel.Box.Height)
				require.LessOrEqual(t, panel.Box.X+panel.Box.Width, float64(message.LabelWidth))
				require.LessOrEqual(t, panel.Box.Y+panel.Box.Height, float64(message.LabelHeight))
				if tag == "nested" {
					require.InDelta(t, first.Origin.X, panel.Box.X, 1)
					require.Greater(t, last.Origin.Y, panel.Box.Y+panel.Box.Height)
					require.Less(t, last.Origin.Y, float64(message.LabelHeight))
				}
				// The key needs six full-width glyphs plus quotes, colon and space.
				require.NotEmpty(t, key.Text)
				require.Greater(t, value.Origin.X-key.Origin.X, 8*key.Font.Size)
				require.Less(t, value.Origin.X+6*value.Font.Size, panel.Box.X+panel.Box.Width)
			}
		})
	}
}

func TestSequenceCodeRespectsOverrides(t *testing.T) {
	const src = "shape: sequence-diagram\nA -> B: |json\n" + orderBody + "\n| {style.fill: transparent; style.font-color: \"#774022\"}"
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	theme := int64(300)
	d, _, err := d2lib.Compile(t.Context(), src, &d2lib.CompileOptions{Ruler: ruler, ThemeID: &theme, LayoutResolver: layoutResolver})
	require.NoError(t, err)
	output, err := d2svg.Render(d, &d2svg.RenderOpts{ThemeID: &theme})
	require.NoError(t, err)
	svg := string(output)
	require.Contains(t, svg, "Tea&lt;&amp;&gt;")
	require.Contains(t, svg, `fill="#774022"`)
	require.NotContains(t, svg, "fill-N6 stroke-N4")
	require.NotContains(t, svg, "md-text text-mono fill-B1")
}

func TestCodeLabelScope(t *testing.T) {
	for _, src := range []string{"A -> B: |json\n" + orderBody + "\n|", "shape: sequence_diagram\nA -> B: |json\n" + orderBody + "\n|"} {
		d, err := compile(t.Context(), src)
		require.NoError(t, err)
		out, err := d2svg.Render(d, nil)
		require.NoError(t, err)
		require.Contains(t, string(out), `class="light-code"`)
		require.NotContains(t, string(out), "fill-N6 stroke-N4")
	}
	d, err := compile(t.Context(), "shape: sequence-diagram\nA -> B: |md\n**hello**\n|")
	require.NoError(t, err)
	out, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	require.NotContains(t, string(out), "fill-N6 stroke-N4")
}
