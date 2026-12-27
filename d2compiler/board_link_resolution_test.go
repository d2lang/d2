package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestBoardAndFileLinkResolution(t *testing.T) {
	files := fstest.MapFS{"module.d2": {Data: []byte(`vars: {target: layers.detail}
modulePortal.link: ${target}
moduleFile.link: root.html
lhs -> rhs: {link: ${target}}
layers.detail: {inside}
`)}}
	src := `vars: {destination: 'layers."a.b"'; part: html; file: README; bad: steps.missing}
classes: {portal: {link: ${destination}}}
fromclass.class: portal
portal.link: ${destination}
a -> b: {link: ${destination}}
b -> c: {link: ${file}}
c -> d: {link: root.html}
d -> e: {link: ./layers.pdf}
e -> f: {link: layers.pdf}
f -> g: {link: ${bad}}
doc.link: root.html
keyword.link: layers.${part}
qualified.link: root.LAYERS.html
layers: {"a.b": {inside}; html: {inside}; imported: @module}
steps: {s1: {}; s2: {bad.link: _.s1}}
layers.layer: {next.link: steps.inner; steps: {inner: {oops.link: _.missing}}; bad.link: _.neighbor}
`
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: files, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	check := func(id string, got *d2graph.Scalar, want string) {
		t.Helper()
		if got == nil || got.Value != want {
			t.Errorf("%s link = %v, want %q", id, got, want)
		}
	}
	for _, name := range []string{"portal", "fromclass"} {
		check(name, g.Root.Children[name].Link, `root.layers."a.b"`)
	}
	check("keyword", g.Root.Children["keyword"].Link, "root.layers.html")
	check("qualified", g.Root.Children["qualified"].Link, "root.layers.html")
	check("doc", g.Root.Children["doc"].Link, "root.html")
	for i, want := range []string{`root.layers."a.b"`, "README", "root.html", "./layers.pdf"} {
		check("connection", g.Edges[i].Link, want)
	}
	for _, edge := range g.Edges[4:] {
		if edge.Link != nil {
			t.Errorf("invalid board links should be omitted: %s", edge.Link.Value)
		}
	}
	imported := g.GetBoard("imported")
	check("modulePortal", imported.Root.Children["moduleportal"].Link, "root.layers.imported.layers.detail")
	check("module edge", imported.Edges[0].Link, "root.layers.imported.layers.detail")
	check("moduleFile", imported.Root.Children["modulefile"].Link, "root.html")
	check("inherited", g.GetBoard("s2").Root.Children["portal"].Link, `root.layers."a.b"`)
	layer := g.GetBoard("layer")
	check("nested board", layer.Root.Children["next"].Link, "root.layers.layer.steps.inner")
	if layer.GetBoard("inner").Root.Children["next"].Link != nil {
		t.Error("the inherited portal links to its own board")
	}
	var messages []string
	for _, w := range warnings {
		messages = append(messages, w.Message)
	}
	all := strings.Join(messages, "\n")
	for _, want := range []string{`board link "layers.pdf"`, "./layers.pdf", `board link "steps.missing"`, "${bad}", `board link "_.s1"`, "_.steps.s1", "_.steps.missing", "_.layers.neighbor"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in warnings:\n%s", want, all)
		}
	}
	if len(warnings) != 5 {
		t.Errorf("got %d warnings, want one per unresolved link; %s", len(warnings), all)
	}
}

func TestValidateWarnsAtExplicitBoardLinks(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         int
	}{
		{"direct", "x.link: steps.missing", 1},
		{"class", "classes.go: {link: steps.missing}\nx.class: go", 0},
		{"glob", "x\n*.link: steps.missing", 0},
		{"inherited", "x.link: steps.missing\nscenarios.reuse: {y}", 1},
		{"global glob", "x\n***.link: steps.missing\nscenarios.reuse: {y}", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
			_, _, err := d2compiler.Compile("links.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != tc.want {
				t.Fatalf("warnings = %v; want %d", warnings, tc.want)
			}
			for _, w := range warnings {
				if w.Code != "unresolved-board-link" || w.Range.Start.Line != 0 {
					t.Errorf("warning = %+v", w)
				}
			}
		})
	}
}

func TestCaseInsensitiveBoardReferences(t *testing.T) {
	t.Parallel()
	const src = `open.link: layers.build
nested.link: LAYERS.BUILD.STEPS."us.east"
rooted.link: ROOT.LAYERS.build
file.link: ./Build.html
a -> b: {link: layers.BUILD}
layers.Build: {one; steps."US.East": {done}; self.link: _.layers.bUILD}
layers.build: {two}`
	g := compileImplicit(t, src, nil)
	b := g.GetBoard("BUILD")
	if b == nil || b.Name != "Build" || len(g.Layers) != 1 || len(b.Objects) != 3 {
		t.Fatalf("expected one merged Build board, got %v", b)
	}
	for name, want := range map[string]string{"open": "root.layers.Build", "rooted": "root.layers.Build", "nested": `root.layers.Build.steps."US.East"`, "file": "./Build.html"} {
		got := g.Root.Children[name].Link
		if got == nil || got.Value != want {
			t.Errorf("link of %q = %v, want %q", name, got, want)
		}
	}
	if link := g.Edges[0].Link; link == nil || link.Value != "root.layers.Build" {
		t.Errorf("connection link = %v", link)
	}
	if b.Root.Children["self"].Link != nil {
		t.Error("self link should be omitted")
	}
	compileImplicitErr(t, `layers.Build: {one}; scenarios.build: {two}`, "already used by another board")
}
