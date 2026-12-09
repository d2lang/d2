package d2ir

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

func TestGlobPropertySpecificity(t *testing.T) {
	for _, pair := range []struct{ direct, rule string }{
		{"a.style.fill: red", "*.style.fill: blue"},
		{"a: {style: {fill: red}}", "*: {style: {fill: blue}}"},
		{"a.style.fill: red", "*: {...${palette}}"},
		{"a.style.fill: red", "*.style: ${palette.style}"},
		{"a: {...${palette2}}", "*.style.fill: blue"},
	} {
		for _, order := range []string{pair.rule + "; " + pair.direct, pair.direct + "; " + pair.rule} {
			t.Run(order, func(t *testing.T) {
				root := compileIndexTestSource(t, "vars.palette: {style.fill: blue}; vars.palette2: {style.fill: red}\n"+order)
				assertSpreadPrimaries(t, root, map[string]string{"a.style.fill": "red"})
			})
		}
	}
	root := compileIndexTestSource(t, `a: direct
*: fallback {style.fill: red}
b
a -> b: direct
b -> c
(* -> *)[*]: fallback {style.stroke: blue}`)
	assertSpreadPrimaries(t, root, map[string]string{"a": "direct", "a.style.fill": "red", "b": "fallback", "(a -> b)[0]": "direct", "(b -> c)[0]": "fallback", "(a -> b)[0].style.stroke": "blue"})
}

func TestClassAssignmentSpecificity(t *testing.T) {
	for _, pair := range []struct{ direct, rule, want string }{
		{"a.class: [x; y]", "*.class: z", "[x; y]"},
		{"a.class: x", "*.class: [y; z]", "x"},
		{"a: {...${classes1}}", "*.class: [y; z]", "x"},
		{"a: {...${classes2}}", "*.class: z", "[x; y]"},
		{"a.class: [x; y]", "*: {...${classes1}}", "[x; y]"},
		{"a.class: x", "*: {...${classes2}}", "x"},
	} {
		for _, order := range []string{pair.direct + "; " + pair.rule, pair.rule + "; " + pair.direct} {
			t.Run(order, func(t *testing.T) {
				root := compileIndexTestSource(t, "vars.classes1: {class: x}; vars.classes2: {class: [x; y]}\n"+order)
				c := root.GetField(d2ast.FlatUnquotedString("a"), d2ast.FlatUnquotedString("class"))
				got := ""
				if c.Primary() != nil {
					got = c.Primary().String()
				} else if c.Composite != nil {
					got = c.Composite.String()
				}
				if got != pair.want {
					t.Errorf("class = %q, want %q", got, pair.want)
				}
			})
		}
	}
}

func TestGlobImportProvenance(t *testing.T) {
	const src = `a.style.fill: red
a*: { ...@palette }
b: @palette
b*.style.fill: green
c: @clear
c*.shape.src: ./glob.png
d.shape.src: ./direct.png
d*: @clear
e.shape.src: null
e*: @picture
`
	ast, err := d2parser.Parse("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := Compile(ast, &CompileOptions{FS: fstest.MapFS{
		"palette.d2": {Data: []byte("style.fill: blue; style.stroke: black")},
		"clear.d2":   {Data: []byte("shape.src: null")},
		"picture.d2": {Data: []byte("shape.src: ./glob.png")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	assertSpreadPrimaries(t, root, map[string]string{"a.style.fill": "red", "a.style.stroke": "black", "b.style.fill": "blue", "d.shape.src": "./direct.png"})
	for _, name := range []string{"c", "e"} {
		m := root.GetField(d2ast.FlatUnquotedString(name), d2ast.FlatUnquotedString("shape")).Map()
		if !m.HasClearedField("src") || m.GetField(d2ast.FlatUnquotedString("src")) != nil {
			t.Errorf("%s lost direct null: %s", name, m)
		}
	}
}

func TestGlobSpreadShapeOption(t *testing.T) {
	const prelude = `vars: {clear: {shape.src: null}; image: {shape.src: ./direct.png}}` + "\n"
	for _, tc := range []struct {
		src     string
		cleared bool
	}{
		{"a.shape.src: ./direct.png; a*: {...${clear}}", false},
		{"a*: {...${clear}}; a.shape.src: ./direct.png", false},
		{"a: {...${image}}; a*.shape.src: null", false},
		{"a*.shape.src: null; a: {...${image}}", false},
		{"a.shape.src: null; a*: {...${image}}", true},
		{"a*: {...${image}}; a.shape.src: null", true},
		{"a: {...${clear}}; a*.shape.src: ./glob.png", true},
		{"a*.shape.src: ./glob.png; a: {...${clear}}", true},
	} {
		t.Run(tc.src, func(t *testing.T) {
			root := compileIndexTestSource(t, prelude+tc.src)
			m := root.GetField(d2ast.FlatUnquotedString("a"), d2ast.FlatUnquotedString("shape")).Map()
			if tc.cleared {
				if m == nil || !m.HasClearedField("src") || m.GetField(d2ast.FlatUnquotedString("src")) != nil {
					t.Fatalf("lost direct shape option clear: %v", m)
				}
			} else {
				assertSpreadPrimaries(t, root, map[string]string{"a.shape.src": "./direct.png"})
			}
		})
	}
}
