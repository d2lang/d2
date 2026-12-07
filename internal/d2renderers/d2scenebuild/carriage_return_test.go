package d2scenebuild_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestBuildCarriageReturnLabelsCodeAndStructuredShapes(t *testing.T) {
	t.Parallel()

	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	source := "a: \"eighty\\reight\"\n" +
		"b: \"seventy\\r\\nseven\"\n" +
		"a -> b: \"edge\\rlabel\"\n" +
		"cls: \"Class\\rTitle\" {\n  shape: class\n  \"field\\rname\": string\n}\n" +
		"code_cr: |go\nx := 1\ry := 2\n|\n" +
		"code_sp: |go\nx := 1 y := 2\n|\n"

	diagram, _, err := d2lib.Compile(context.Background(), source, &d2lib.CompileOptions{
		Ruler:      ruler,
		LayoutFunc: d2dagrelayout.DefaultLayout,
	})
	require.NoError(t, err)

	scene, err := d2scenebuild.Build(context.Background(), diagram, d2scenebuild.Options{})
	require.NoError(t, err)

	var texts []string
	var crTokens, spTokens []d2scene.TextRun
	var walk func(n *d2scene.Node)
	walk = func(n *d2scene.Node) {
		if n == nil {
			return
		}
		if tr, ok := n.Primitive.(d2scene.TextRun); ok {
			texts = append(texts, tr.Text)
			assert.False(t, strings.ContainsRune(tr.Text, '\r'), "TextRun leaked raw CR: %q (id=%s)", tr.Text, n.ID)
			switch {
			case strings.HasPrefix(n.ID, "code_cr:code"):
				crTokens = append(crTokens, tr)
			case strings.HasPrefix(n.ID, "code_sp:code"):
				spTokens = append(spTokens, tr)
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(scene.Root)

	assert.Contains(t, texts, "eighty eight")
	assert.Contains(t, texts, "seventy")
	assert.Contains(t, texts, "seven")
	assert.Contains(t, texts, "edge label")
	assert.Contains(t, texts, "Class Title")
	assert.Contains(t, texts, "field name")

	// Real Go-highlighted code block must preserve the inline space advance from bare '\r'
	// rather than dropping the whitespace token and jamming "1" and "y" together.
	require.NotEmpty(t, crTokens)
	require.Len(t, crTokens, len(spTokens))
	crOriginX := crTokens[0].Origin.X
	spOriginX := spTokens[0].Origin.X
	for i := range crTokens {
		assert.Equal(t, spTokens[i].Text, crTokens[i].Text)
		assert.InDelta(t, spTokens[i].Origin.X-spOriginX, crTokens[i].Origin.X-crOriginX, 0.01, "token %d (%q) X offset diverged", i, crTokens[i].Text)
	}
}
