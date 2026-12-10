package d2scenebuild_test

import (
	"bytes"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestTerminalFontRoles(t *testing.T) {
	t.Parallel()
	const script = `
vars.d2-config.theme: 300
a: |md iiiii iiii iiiii iiii | {style.font: default}
b: |md mono |
a -> b: |md edge | {style.font: default}
annotation: |md Caption |
inventory: {shape: sql_table; style.font: default; iiiiiiiii: integer}
ledger: {shape: sql_table; iiiiiiii: decimal}
`
	// Choose two non-default families so hardcoding either bundled
	// default during export cannot accidentally pass.
	primary, mono := d2fonts.HandDrawn, d2fonts.SourceSansPro
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	ctx := t.Context()
	diagram, _, err := d2lib.Compile(ctx, script, &d2lib.CompileOptions{
		Ruler: ruler, LayoutFunc: d2dagrelayout.DefaultLayout,
		FontFamily: &primary, MonoFontFamily: &mono,
	})
	require.NoError(t, err)
	type label struct {
		text                string
		size, width, height int
		role                string
		family              d2fonts.FontFamily
	}
	explicit, inherited, edge, caption := diagram.Shapes[0], diagram.Shapes[1], diagram.Connections[0], diagram.Root.Annotation
	labels := []label{
		{explicit.Label, explicit.FontSize, explicit.LabelWidth, explicit.LabelHeight, "text", primary},
		{inherited.Label, inherited.FontSize, inherited.LabelWidth, inherited.LabelHeight, "text-mono", mono},
		{edge.Label, edge.FontSize, edge.LabelWidth, edge.LabelHeight, "text", primary},
		{caption.Label, d2target.CaptionFontSize, caption.LabelWidth, caption.LabelHeight, "text-mono", mono},
	}
	out, err := d2svg.Render(diagram, nil)
	require.NoError(t, err)
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(out))
	require.NoError(t, err)
	scene, err := d2scenebuild.Build(ctx, diagram, d2scenebuild.Options{})
	require.NoError(t, err)
	families := map[string]string{}
	var walk func(*d2scene.Node)
	walk = func(n *d2scene.Node) {
		if run, ok := n.Primitive.(d2scene.TextRun); ok {
			families[run.Text] = run.Font.Family
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(scene.Root)
	for _, table := range diagram.Shapes {
		if table.Type != d2target.ShapeSQLTable {
			continue
		}
		family, class := primary, "text"
		if table.ID == "ledger" {
			family, class = mono, "text-mono"
		}
		require.Len(t, table.Columns, 1)
		col := table.Columns[0]
		for i, value := range []d2target.Text{col.Name, col.Type} {
			size := d2graph.GetTextDimensions(nil, ruler, col.Texts(table.FontSize)[i], &family)
			require.Equal(t, size.Width, value.LabelWidth, "%s.%s", table.ID, value.Label)
		}
		for _, value := range []string{table.Label, col.Name.Label, col.Type.Label} {
			require.Equal(t, string(family), families[value], value)
			elem := doc.Find("text").FilterFunction(func(_ int, s *goquery.Selection) bool { return s.Text() == value })
			require.Equal(t, 1, elem.Length())
			require.True(t, elem.HasClass(class), "%s: expected %s", value, class)
		}
	}
	for _, l := range labels {
		t.Run(l.text, func(t *testing.T) {
			w, h, err := textmeasure.MeasureMarkdown(l.text, ruler, &l.family, &mono, l.size)
			require.NoError(t, err)
			require.Equal(t, w, l.width)
			require.Equal(t, h, l.height)
			require.Equal(t, string(l.family), families[l.text])
			elem := doc.Find(".md-text").FilterFunction(func(_ int, s *goquery.Selection) bool { return s.Text() == l.text })
			require.Equal(t, 1, elem.Length())
			require.True(t, elem.HasClass(l.role), "%s: expected %s", l.text, l.role)
		})
	}
}
