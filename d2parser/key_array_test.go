package d2parser_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/grammartest"
)

func TestKeyArraySyntax(t *testing.T) {
	grammar := grammartest.Load(t)
	for _, tc := range []struct{ input, want string }{
		{`[Apple;Pear]`, `[Apple; Pear]`},
		{`[Apple;]`, `[Apple;]`},
		{`[Apple;Pear]:fruit{shape:circle}`, `[Apple; Pear]: fruit {shape: circle}`},
		{`[Apple;Pear] {shape:circle}`, `[Apple; Pear]: {shape: circle}`},
		{`[Apple;Pear]:null`, `[Apple; Pear]: null`},
		{`[Apple;Pear].style.fill:red`, `[Apple; Pear].style.fill: red`},
		{`[Apple;Pear] . core`, `[Apple; Pear].core`},
		{`[Apple;Pear].[canary]`, `[Apple; Pear].[canary]`},
		{`["a;b"; 'x.y'; x.y; queue[1]; *.z]`, `["a;b"; 'x.y'; x.y; queue[1]; *.z]`},
		{`[_.a; b]: ${x}`, `[_.a; b]: ${x}`},
		{"[\n  # first\nb # second\nc\n]: x", "[\n  # first\n  b # second\n  c\n]: x"},
		{"[🍎\r\n梨]: 🍇", "[\n  🍎\n  梨\n]: 🍇"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			grammartest.Check(t, grammar, tc.input)
			k, err := d2parser.ParseMapKey(tc.input)
			require.NoError(t, err)
			require.True(t, k.HasKeyArray())
			require.False(t, k.HasEndpointArray())
			require.Equal(t, tc.want, d2format.Format(k))
			again, err := d2parser.ParseMapKey(tc.want)
			require.NoError(t, err)
			require.True(t, k.Equals(again))
			require.Equal(t, tc.want, d2format.Format(again))
		})
	}
}

func TestKeyArrayAST(t *testing.T) {
	const src = "[foo.bar; # note\n cache.*].style.fill: red"
	k, err := d2parser.ParseMapKey(src)
	require.NoError(t, err)
	require.Equal(t, "[foo.bar; # note\n cache.*]", src[k.Key.Range.Start.Byte:k.Key.Range.End.Byte])
	require.Equal(t, src, src[k.Range.Start.Byte:k.Range.End.Byte])
	require.Len(t, k.Key.Array.Nodes, 3)
	require.Equal(t, []string{"foo", "bar"}, k.Key.Array.Nodes[0].KeyPath.StringIDA())
	require.Equal(t, []string{"style", "fill"}, k.EdgeKey.StringIDA())
	require.True(t, k.HasGlob())
	var seen bool
	d2ast.Walk(k, func(n d2ast.Node) bool {
		seen = seen || n == k.Key.Array.Nodes[2].KeyPath
		return true
	})
	require.True(t, seen)

	// The items and the path after them are both part of the key's identity.
	for _, other := range []string{"[foo.bar].style.fill: red", "[foo.bar; cache.*].style.stroke: red", "[foo.bar; cache.*]: red"} {
		o, err := d2parser.ParseMapKey(other)
		require.NoError(t, err)
		require.False(t, k.Equals(o), other)
		require.False(t, k.D2OracleEquals(o), other)
	}
}

func TestBracketedKeyNames(t *testing.T) {
	for _, src := range []string{"[]", "[canary]", "queue[1]", "[Apple, Pear]", `[a\;b]`, `"[a;b]"`, "[draft: label", "x.[canary]: label", "class: [a; b]"} {
		k, err := d2parser.ParseMapKey(src)
		require.NoError(t, err)
		require.False(t, k.HasKeyArray(), src)
	}
}

func TestInvalidKeyArrays(t *testing.T) {
	for src, msg := range map[string]string{
		"[;]":                         "at least one key",
		"[a; b":                       "terminated with ]",
		"[a; [b; c]]":                 "cannot be nested",
		"[a: label; b]":               "unexpected text after key path",
		"[a; b -> c]":                 "unexpected text after key path",
		"[a; (x -> y)[0]]: {}":        "can only declare shapes, not connections",
		"[a; style.fill]: red":        "can only declare shapes, not the keyword style",
		"[label; shape]: x":           "can only declare shapes, not the keyword label",
		"[vars; a]: {}":               "not the keyword vars",
		"vars: {[a; b]: 1}":           "not variables, classes or boards",
		"layers: {[a; b]: {x}}":       "not variables, classes or boards",
		"[a; b].[c; d]":               "only the start of a key can be an array",
		"[a; b].x.[c; d].y":           "only the start of a key can be an array",
		"&[shape; label]: x":          "not filters",
		"[a; b].core -> x":            "a path cannot follow an array in a connection",
		"x: {[a; b].c.[d; e]: label}": "only the start of a key can be an array",
	} {
		_, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
		assert.ErrorContains(t, err, msg, src)
	}
}
