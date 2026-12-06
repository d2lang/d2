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

func TestBuildCarriageReturnLabelsAndCodeBlocks(t *testing.T) {
	t.Parallel()

	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	source := "a: \"eighty\\reight\"\nb: \"seventy\\r\\nseven\"\nc: {\n  shape: code\n  label: \"x := 1\\ry := 2\"\n}\n"
	diagram, _, err := d2lib.Compile(context.Background(), source, &d2lib.CompileOptions{
		Ruler:      ruler,
		LayoutFunc: d2dagrelayout.DefaultLayout,
	})
	require.NoError(t, err)

	scene, err := d2scenebuild.Build(context.Background(), diagram, d2scenebuild.Options{})
	require.NoError(t, err)

	var texts []string
	var walk func(n *d2scene.Node)
	walk = func(n *d2scene.Node) {
		if n == nil {
			return
		}
		if tr, ok := n.Primitive.(d2scene.TextRun); ok {
			texts = append(texts, tr.Text)
			assert.False(t, strings.ContainsRune(tr.Text, '\r'), "TextRun leaked raw CR: %q", tr.Text)
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(scene.Root)

	assert.Contains(t, texts, "eighty eight")
	assert.Contains(t, texts, "seventy")
	assert.Contains(t, texts, "seven")
}
