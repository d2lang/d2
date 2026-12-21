package d2parser_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/grammartest"
)

func TestConnectionArraySyntax(t *testing.T) {
	grammar := grammartest.Load(t)
	for _, tc := range []struct{ input, want string }{
		{`Fruit->[Apple,Pear]`, `Fruit -> [Apple, Pear]`},
		{`[aaa,bbb]--[ccc,ddd]->eee`, `[aaa, bbb] -- [ccc, ddd] -> eee`},
		{`([get(),put()] -> z)[0]`, `([get(), put()] -> z)[0]`},
		{`a->[x<,y<]`, `a -> [x<, y<]`},
		{`[a,]->z`, `[a,] -> z`},
		{`["a;b", 'x.y', x.y, queue[1]]->z`, `["a;b", 'x.y', x.y, queue[1]] -> z`},
		{`a->[""" note """, b, c]`, `a -> [""" note """, b, c]`},
		{`x -> [(a->b)[0], c]`, `x -> [(a -> b)[0], c]`},
		{`net.([a,b]->c)[0].style.stroke: red`, `net.([a, b] -> c)[0].style.stroke: red`},
		{"a -> [\n  # first\nb # second\nc\n]", "a -> [\n  # first\n  b # second\n  c\n]"},
		{"[🍎\r\n梨] -> 🍇", "[\n  🍎\n  梨\n] -> 🍇"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			grammartest.Check(t, grammar, tc.input)
			k, err := d2parser.ParseMapKey(tc.input)
			require.NoError(t, err)
			require.True(t, k.HasEndpointArray())
			require.Equal(t, tc.want, d2format.Format(k))
			again, err := d2parser.ParseMapKey(tc.want)
			require.NoError(t, err)
			require.True(t, k.Equals(again))
			require.Equal(t, tc.want, d2format.Format(again))
		})
	}
}

func TestConnectionArrayAST(t *testing.T) {
	const src = "a -> [foo.bar, # note\n cache.*] -> z"
	k, err := d2parser.ParseMapKey(src)
	require.NoError(t, err)
	require.Len(t, k.Edges, 2)
	list := k.Edges[0].Dst
	require.Same(t, list, k.Edges[1].Src)
	require.Equal(t, "[foo.bar, # note\n cache.*]", src[list.Range.Start.Byte:list.Range.End.Byte])
	require.Len(t, list.Array.Nodes, 3)
	require.Equal(t, []string{"foo", "bar"}, list.Array.Nodes[0].KeyPath.StringIDA())
	require.NotNil(t, list.Array.Nodes[1].Comment)
	require.True(t, list.Array.Nodes[2].KeyPath.HasGlob())
	require.True(t, k.HasGlob())
	var seen bool
	d2ast.Walk(k, func(n d2ast.Node) bool {
		seen = seen || n == list.Array.Nodes[2].KeyPath
		return true
	})
	require.True(t, seen)
	other, err := d2parser.ParseMapKey("a -> [Foo.bar, cache.*] -> z")
	require.NoError(t, err)
	require.True(t, list.EqualFold(other.Edges[0].Dst))
	require.False(t, list.Equals(other.Edges[0].Dst))
}

func TestBracketedConnectionNames(t *testing.T) {
	for _, name := range []string{"[]", "[canary]", "queue[1]", `"[Apple, Pear]"`, `[a\,b]`, `[a\;b]`, `"[a;b]"`} {
		k, err := d2parser.ParseMapKey(name + " -> " + name)
		require.NoError(t, err)
		require.False(t, k.HasEndpointArray(), name)
		require.Len(t, k.Edges[0].Dst.Path, 1)
	}
	k, err := d2parser.ParseMapKey("x -> [(a -> [canary])[0], b]")
	require.NoError(t, err)
	require.True(t, k.HasEndpointArray())
	require.NotNil(t, k.Edges[0].Dst.Array.Nodes[0].KeyPath.Edge)
	k, err = d2parser.ParseMapKey("class: [a, b]")
	require.NoError(t, err)
	require.NotNil(t, k.Value.Array.Nodes[0].UnquotedString)
}

func TestLiteralOpeningBracket(t *testing.T) {
	for _, src := range []string{"[draft", "x -> [draft", "[draft -> x", "[draft: label"} {
		m, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		formatted := d2format.Format(m)
		again, err := d2parser.Parse("test.d2", strings.NewReader(formatted), nil)
		require.NoError(t, err)
		require.Equal(t, formatted, d2format.Format(again))
		require.True(t, m.Nodes[0].MapKey.Equals(again.Nodes[0].MapKey))
	}
}

func TestInvalidConnectionArrays(t *testing.T) {
	for src, msg := range map[string]string{
		"a -> [(b -> c -> d)[0], z]":      "must name a single connection",
		"a -> [b -> c, d]":                "unexpected text after key path",
		"a -> [,]":                        "at least one endpoint",
		"[\n # comment\n] -> z":           "at least one endpoint",
		"a -> [b, c":                      "terminated with ]",
		"[a, b]":                          "part of a connection",
		"a -> [x, [b, c]]":                "cannot be nested",
		"a -> [x: label, y]":              "unexpected text after key path",
		"a -> [b, c -> d]":                "unexpected text after key path",
		"a -> (b -> [c, d])[0]":           "must name a single connection",
		"(a -> [b, c]).style.stroke: red": "require an index",
	} {
		_, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
		require.ErrorContains(t, err, msg, src)
	}
}

func TestBracketedPrefixChain(t *testing.T) {
	// Each leading bracket is a literal prefix. Array lookahead must
	// stop before the next candidate, including inside an apparent group.
	for _, prefix := range []string{"[node", "[(node"} {
		const n = 4096
		k, err := d2parser.ParseMapKey(strings.Repeat(prefix+" -> ", n) + "end")
		require.NoError(t, err)
		require.Len(t, k.Edges, n)
		require.False(t, k.HasEndpointArray())
	}
}

func TestArraySeparators(t *testing.T) {
	for _, src := range []string{
		`Fruit -> [Apple; Pear]`, `[A; B] -> C`, `[a;] -> b`, `x: [;]`,
		`x: [a, b; c]`, `x: [1, [2; 3]]`, `class: ["a"; "b"]`,
	} {
		_, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
		require.ErrorContains(t, err, "use a comma or newline", src)
	}
	for _, src := range []string{
		`x: ["a;b", 'c,d', | e,f |, g\,h, {a: b,c; d: e}, [f, g]]`,
		`x: [@"one,two", @file."three,four", ${a,b}]`,
		`x: [a,b,c,]`, "x: [one, # note\ntwo\nthree\n]",
		`a -> [b\,c, d]: hello, world`,
		`Origin -> ["0,1", "1,0"]`, `["0,1", "1,0"] -> [x, y]`,
	} {
		m, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
		require.NoError(t, err, src)
		formatted := d2format.Format(m)
		again, err := d2parser.Parse("test.d2", strings.NewReader(formatted), nil)
		require.NoError(t, err, formatted)
		require.Equal(t, formatted, d2format.Format(again))
		require.True(t, m.Nodes[0].MapKey.Equals(again.Nodes[0].MapKey), formatted)
	}
}

func TestArraySemicolonRange(t *testing.T) {
	const src = `a -> [🍎; 梨; 🍏]`
	for _, tc := range []struct {
		utf16  bool
		column int
	}{{false, 10}, {true, 8}} {
		_, err := d2parser.Parse("test.d2", strings.NewReader(src), &d2parser.ParseOptions{UTF16Pos: tc.utf16})
		var pe *d2parser.ParseError
		require.ErrorAs(t, err, &pe)
		require.Len(t, pe.Errors, 1)
		r := pe.Errors[0].Range
		require.Equal(t, tc.column, r.Start.Column)
		require.Equal(t, tc.column+1, r.End.Column)
	}
}
