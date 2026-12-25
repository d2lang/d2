package lspserver

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/assert"
)

func TestKeyArrayRename(t *testing.T) {
	const uri = "untitled:array"
	for _, tc := range []struct{ name, source, want string }{
		{"Item", "[ap¦ple; melon]: {shape: circle}\napple -> melon", "[out; melon]: {shape: circle}\nout -> melon"},
		{"UseOfItem", "[apple; melon].style.fill: red\nx: {_.mel¦on}", "[apple; out].style.fill: red\nx: {_.out}"},
		{"ItemPath", "[x.a¦; y.a]: hi\nx.a -> y.a", "[x.out; y.a]: hi\nx.out -> y.a"},
		{"Overlap", "[a¦; a.b]: hi\na.b", "[out; out.b]: hi\nout.b"},
		// A name in the shared part belongs to every item.
		{"SharedChild", "[a; b]: {x¦; x -> y}\na.x -> b.x", "[a; b]: {out; out -> y}\na.out -> b.out"},
		{"SharedPath", "[a; b].core: hi\na.co¦re -> b.core", "[a; b].out: hi\na.out -> b.out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t)
			pos := openAtCursor(t, c, uri, tc.source)
			got := applyEdits(t, strings.Replace(tc.source, "¦", "", 1), c.rename(pos, "out")[uri])
			assert.Equal(t, tc.want, got)
			_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
			assert.Success(t, err)
		})
	}
}

func TestKeyArrayNavigation(t *testing.T) {
	const uri = "untitled:array"
	c := newTestClient(t)
	pos := openAtCursor(t, c, uri, "[apple; melon]: fruit {shape: circle}\nap¦ple -> melon")
	refs := c.references(pos, true)
	assert.Equal(t, 2, len(refs))
	assert.Equal(t, location{URI: uri, Range: lineRange(0, 1, 6)}, refs[0])
	assert.Equal(t, refs[0], decode[location](t, c.request("textDocument/definition", pos)))
	got := decode[*hover](t, c.request("textDocument/hover", pos))
	assert.True(t, got != nil)
	for _, part := range []string{"**apple** (shape)", "label: fruit", "shape: circle"} {
		if !strings.Contains(got.Contents.Value, part) {
			t.Errorf("missing %q in hover %q", part, got.Contents.Value)
		}
	}
}

func TestKeyArraySymbols(t *testing.T) {
	const uri = "untitled:array"
	c := newTestClient(t)
	c.open(uri, "[a; b]: hi {\n  c\n}\n[d; e].core: x\n[a; b].style.fill: red")
	got := decode[[]documentSymbol](t, c.request("textDocument/documentSymbol", docParams(uri)))
	// A style is not a symbol of its own, as with a.style.fill.
	assert.Equal(t, 2, len(got))
	assert.Equal(t, "[a; b]", got[0].Name)
	assert.Equal(t, "hi", got[0].Detail)
	assert.Equal(t, 1, len(got[0].Children))
	assert.Equal(t, "c", got[0].Children[0].Name)
	assert.Equal(t, "[d; e].core", got[1].Name)

	// An array that is still empty declares nothing.
	c.change(uri, 2, "[;]\n[ # core\n].style.fill: red\n[;].x: {y}\nz")
	got = decode[[]documentSymbol](t, c.request("textDocument/documentSymbol", docParams(uri)))
	assert.Equal(t, 1, len(got))
	assert.Equal(t, "z", got[0].Name)
}
