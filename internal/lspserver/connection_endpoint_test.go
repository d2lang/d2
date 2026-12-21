package lspserver

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/assert"
)

func TestConnectionEndpointNavigation(t *testing.T) {
	const uri = "untitled:tap"
	for _, tc := range []struct {
		name, source string
		want         []lspRange
	}{
		{"ArrayMember", "[a, b] -> [¦c, d] -> e\n(a -> c)[0]: hi", []lspRange{lineRange(0, 11, 12), lineRange(1, 6, 7)}},
		{"ForwardShape", "(¦a -> b)[0] -> c\na -> b", []lspRange{lineRange(1, 0, 1), lineRange(0, 1, 2)}},
		{"HostArrow", "a -> b\na -> b\nc -> (b <¦- a)[1]", []lspRange{lineRange(1, 0, 6), lineRange(2, 6, 12)}},
		{"RepeatedInChain", "a -> b\nx -> (a -> ¦b)[0] -> y", []lspRange{lineRange(0, 5, 6), lineRange(1, 11, 12)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t)
			pos := openAtCursor(t, c, uri, tc.source)
			got := c.references(pos, true)
			assert.Equal(t, len(tc.want), len(got))
			for i, r := range tc.want {
				assert.Equal(t, location{URI: uri, Range: r}, got[i])
			}
			def := decode[location](t, c.request("textDocument/definition", pos))
			assert.Equal(t, got[0], def)
		})
	}
}

func TestConnectionEndpointRename(t *testing.T) {
	const uri = "untitled:tap"
	for _, tc := range []struct {
		name, source, rename, want string
	}{
		{"Comma", `Fruit -> [¦Apple, Pear]`, "0,1", `Fruit -> ["0,1", Pear]`},
		{"Array", "[a, b] -> [¦c, d] -> e\n(a -> c)[0]: hi",
			"out", "[a, b] -> [out, d] -> e\n(a -> out)[0]: hi"},
		{"Declaration", "¦a -> b\n(a -> b)[0] -> c", "inlet", "inlet -> b\n(inlet -> b)[0] -> c"},
		{"ScopedShape", "rack.a -> rack.b\na -> b\nmonitor -> rack.(¦a -> b)[0]\n((rack.b <- rack.a)[0] <- monitor)[0].style.stroke: red",
			"style", "rack.\"style\" -> rack.b\na -> b\nmonitor -> rack.(\"style\" -> b)[0]\n((rack.b <- rack.\"style\")[0] <- monitor)[0].style.stroke: red"},
		{"Container", "rack: {a -> b; c -> d}\nother.rack.a\nrack.(a -> b)[0] -> ¦rack.(c -> d)[0]",
			"cluster", "cluster: {a -> b; c -> d}\nother.rack.a\ncluster.(a -> b)[0] -> cluster.(c -> d)[0]"},
		{"Parent", "a -> b\nops: {a -> b; x -> _.(a -> ¦b)[0]}",
			"output", "a -> output\nops: {a -> b; x -> _.(a -> output)[0]}"},
		{"Selector", "a -> b\n(a -> b)[0] -> c\n((a -> ¦b)[0] -> c)[*].style.stroke: red",
			"output", "a -> output\n(a -> output)[0] -> c\n((a -> output)[0] -> c)[*].style.stroke: red"},
		{"SelectorShape", "a -> b\n(a -> b)[0] -> ¦c\n((a -> b)[0] -> c)[*].style.stroke: red",
			"output", "a -> b\n(a -> b)[0] -> output\n((a -> b)[0] -> output)[*].style.stroke: red"},
		{"Scenario", "a -> b\n(a -> b)[0] -> c\nscenarios.new: {x -> (¦a -> b)[0]}\nlayers.other: {a -> b}",
			"src", "src -> b\n(src -> b)[0] -> c\nscenarios.new: {x -> (src -> b)[0]}\nlayers.other: {a -> b}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t)
			pos := openAtCursor(t, c, uri, tc.source)
			source := strings.Replace(tc.source, "¦", "", 1)
			got := applyEdits(t, source, c.rename(pos, tc.rename)[uri])
			assert.Equal(t, tc.want, got)
			_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
			assert.Success(t, err)
		})
	}
}

func TestConnectionEndpointImportedRename(t *testing.T) {
	dir := t.TempDir()
	main, included := pathToURI(filepath.Join(dir, "index.d2")), pathToURI(filepath.Join(dir, "tap.d2"))
	c := newTestClient(t)
	c.open(included, "(a -> b)[0] -> monitor")
	c.open(main, "rack: {a -> b; ...@tap}\nother: {a -> b; ...@tap}")
	// A single physical selector cannot be updated in just one of its imports.
	err := c.requestError("textDocument/rename", renameParams{posParams(main, 0, 7), "input"})
	assert.True(t, strings.Contains(err.Message, "shared connection endpoint"))
}

func TestConnectionEndpointSuspendedRename(t *testing.T) {
	c := newTestClient(t)
	pos := openAtCursor(t, c, "untitled:tap", "¦a -> b\n(a -> b)[0] -> c\n((a -> b)[0] -> c)[0]: suspend")
	err := c.requestError("textDocument/rename", renameParams{pos, "input"})
	assert.True(t, strings.Contains(err.Message, "removed or suspended"))
}
