package d2ir_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"github.com/d2lang/util-go/assert"

	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/lib/localfile"
)

type cancelOnOpenFS struct {
	fs.FS
	cancel context.CancelFunc
}

func (c cancelOnOpenFS) Open(name string) (fs.File, error) {
	file, err := c.FS.Open(name)
	if err == nil {
		c.cancel()
	}
	return file, err
}

func TestCanceledContextPropagatesFromImportedParse(t *testing.T) {
	ast, err := d2parser.Parse("index.d2", strings.NewReader("...@child"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, _, err = d2ir.Compile(ast, &d2ir.CompileOptions{
		Context: ctx,
		FS: cancelOnOpenFS{
			FS: fstest.MapFS{
				"child.d2": &fstest.MapFile{Data: []byte("x")},
			},
			cancel: cancel,
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Compile error = %v, want context.Canceled", err)
	}
}

func TestNilFSDeniesImports(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "secret.d2"), []byte("disclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	inputPath := filepath.Join(directory, "index.d2")
	ast, err := d2parser.Parse(inputPath, strings.NewReader("...@secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = d2ir.Compile(ast, nil)
	if err == nil || !strings.Contains(err.Error(), "imports are disabled") {
		t.Fatalf("Compile error = %v, want imports-disabled error", err)
	}
}

func testCompileImports(t *testing.T) {
	t.Parallel()

	tca := []testCase{
		{
			name: "value",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "x: @x.d2",
					"x.d2": `shape: circle
label: meow`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 3, 0, nil, "")
				assertQuery(t, m, 2, 0, nil, "x")
				assertQuery(t, m, 0, 0, "circle", "x.shape")
				assertQuery(t, m, 0, 0, "meow", "x.label")
			},
		},
		{
			name: "nested/map",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "x: @x.y",
					"x.d2": `y: {
	shape: circle
	label: meow
}`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 3, 0, nil, "")
				assertQuery(t, m, 2, 0, nil, "x")
				assertQuery(t, m, 0, 0, "circle", "x.shape")
				assertQuery(t, m, 0, 0, "meow", "x.label")
			},
		},
		{
			name: "nested/array",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "x: @x.y",
					"x.d2":     `y: [1, 2]`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 1, 0, nil, "")
				x := assertQuery(t, m, 0, 0, nil, "x")
				xf, ok := x.(*d2ir.Field)
				assert.True(t, ok)
				assert.Equal(t, `[1, 2]`, xf.Composite.String())
			},
		},
		{
			name: "nested/scalar",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "x: @x.y",
					"x.d2":     `y: meow`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 1, 0, nil, "")
				assertQuery(t, m, 0, 0, "meow", "x")
			},
		},
		{
			name: "boards",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `x.link: layers.x; layers: { x: @x }`,
					"x.d2":     `y.link: layers.y; layers: { y: @y }`,
					"y.d2":     `meow`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 0, 0, "root.layers.x", "x.link")
				assertQuery(t, m, 0, 0, "root.layers.x.layers.y", "layers.x.y.link")
			},
		},
		{
			name: "boards-deep",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `a.link: layers.b; layers: { b: @b }`,
					"b.d2":     `b.link: layers.c; layers: { c: @c }`,
					"c.d2":     `c.link: layers.d; layers: { d: @d }`,
					"d.d2":     `d`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 0, 0, "root.layers.b.layers.c.layers.d", "layers.b.layers.c.c.link")
			},
		},
		{
			name: "steps-inheritence",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `z; steps: { 1: @x; 2: @y }; scenarios: { x: @x; y: @y }`,
					"x.d2":     `a`,
					"y.d2":     `b`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 2, 0, nil, "scenarios.x")
				assertQuery(t, m, 2, 0, nil, "scenarios.y")
				assertQuery(t, m, 2, 0, nil, "steps.1")
				assertQuery(t, m, 3, 0, nil, "steps.2")
			},
		},
		{
			name: "spread",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "...@x.d2",
					"x.d2":     "x: wowa",
				})
				assert.Success(t, err)
				assertQuery(t, m, 1, 0, nil, "")
				assertQuery(t, m, 0, 0, "wowa", "x")
			},
		},
		{
			name: "nested/spread",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "...@x.y",
					"x.d2":     "y: { jon; jan }",
				})
				assert.Success(t, err)
				assertQuery(t, m, 2, 0, nil, "")
				assertQuery(t, m, 0, 0, nil, "jan")
				assertQuery(t, m, 0, 0, nil, "jon")
			},
		},
		{
			name: "nested/spread_primary",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "q: { ...@x.y }",
					"x.d2":     "y: meow { jon; jan }",
				})
				assert.Success(t, err)
				assertQuery(t, m, 3, 0, nil, "")
				assertQuery(t, m, 2, 0, "meow", "q")
				assertQuery(t, m, 0, 0, nil, "q.jan")
				assertQuery(t, m, 0, 0, nil, "q.jon")
			},
		},
		{
			name: "vars/1",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "vars: { ...@x }; q: ${meow}",
					"x.d2":     "meow: var replaced",
				})
				assert.Success(t, err)
				assertQuery(t, m, 0, 0, "var replaced", "q")
			},
		},
		{
			name: "vars/2",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "vars: { x: 1 }; ...@a",
					"a.d2":     "vars: { x: 2 }; hi: ${x}",
				})
				assert.Success(t, err)
				assertQuery(t, m, 0, 0, 2, "hi")
			},
		},
		{
			name: "vars/3",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": "...@a; vars: { x: 1 }; hi: ${x}",
					"a.d2":     "vars: { x: 2 }",
				})
				assert.Success(t, err)
				assertQuery(t, m, 0, 0, 1, "hi")
			},
		},
		{
			name: "pattern-value",
			run: func(t testing.TB) {
				_, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `userWebsite
userMobile

user*: @x
`,
					"x.d2": `shape: person
label: meow`,
				})
				assert.Success(t, err)
			},
		},
		{
			name: "merge-arrays",
			run: func(t testing.TB) {
				_, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `x.class: [a]
...@d
`,
					"d.d2": `x.class: [b]`,
				})
				assert.Success(t, err)
			},
		},
		{
			name: "nested-scope",
			run: func(t testing.TB) {
				m, err := compileFS(t, "index.d2", map[string]string{
					"index.d2": `...@second
`,
					"second.d2": `elem: {
  ...@third
}`,
					"third.d2": `third: {
  elem
}`,
				})
				assert.Success(t, err)
				assertQuery(t, m, 3, 0, nil, "")
			},
		},
	}

	runa(t, tca)

	t.Run("errors", func(t *testing.T) {
		tca := []testCase{
			{
				name: "not_exist",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "...@x.d2",
					})
					want := `index.d2:1:1: failed to import "x.d2": open x.d2: no such file or directory`
					if runtime.GOOS == "windows" {
						// Windows reports a missing file with its own system message.
						want = `index.d2:1:1: failed to import "x.d2": open x.d2: ` + syscall.ENOENT.Error()
					}
					assert.ErrorString(t, err, want)
				},
			},
			{
				name: "escape",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "...@'./../x.d2'",
					})
					assert.ErrorString(t, err, `index.d2:1:1: failed to import "../x.d2": open ../x.d2: invalid argument`)
				},
			},
			{
				name: "missing_key",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "a: @x.b\nc: @x.gone.c\n...@x.'b.c'",
						"x.d2":     "b",
					})
					assert.ErrorString(t, err, `index.d2:2:4: import key "gone.c" doesn't exist inside import
index.d2:3:1: import key "\"b.c\"" doesn't exist inside import`)
				},
			},
			{
				name: "parse",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "...@x.d2",
						"x.d2":     "x<-><-><-><->q",
					})
					assert.ErrorString(t, err, `x.d2:1:1: connection missing destination
x.d2:1:5: connection missing source
x.d2:1:5: connection missing destination
x.d2:1:8: connection missing source
x.d2:1:8: connection missing destination
x.d2:1:11: connection missing source`)
				},
			},
			{
				name: "cyclic",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "...@x",
						"x.d2":     "...@y",
						"y.d2":     "...@q",
						"q.d2":     "...@x",
					})
					assert.ErrorString(t, err, `q.d2:1:1: detected cyclic import chain: x.d2 -> y.d2 -> q.d2 -> x.d2`)
				},
			},
			{
				name: "spread_non_map",
				run: func(t testing.TB) {
					_, err := compileFS(t, "index.d2", map[string]string{
						"index.d2": "...@x.y",
						"x.d2":     "y: meow",
					})
					assert.ErrorString(t, err, `index.d2:1:1: cannot spread import non map into map`)
				},
			},
		}
		runa(t, tca)
	})
}

func TestImportRelativeToNativeInputPath(t *testing.T) {
	// d2cli passes the input file as an absolute native path, so on Windows
	// the importer path uses backslashes. Relative imports must still resolve
	// against the importing file's directory, not the working directory.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(dir, "sub", "a.d2"): "...@b",
		filepath.Join(dir, "sub", "b.d2"): "x: meow",
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	inputPath := filepath.Join(dir, "index.d2")
	ast, err := d2parser.Parse(inputPath, strings.NewReader("...@sub/a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{FS: localfile.Unrestricted()})
	if err != nil {
		t.Fatal(err)
	}
	assertQuery(t, m, 0, 0, "meow", "x")
}

func TestImportVirtualDirectoryWithBackslash(t *testing.T) {
	ast, err := d2parser.Parse(`team\archive/index.d2`, strings.NewReader("...@sub/a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		`team\archive/sub/a.d2`: {Data: []byte("...@b")},
		`team\archive/sub/b.d2`: {Data: []byte("x: meow")},
	}
	m, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{FS: files})
	if err != nil {
		t.Fatal(err)
	}
	assertQuery(t, m, 0, 0, "meow", "x")
}

func TestSelectedImportScopesFilterSubstitutionErrors(t *testing.T) {
	opts := d2ir.CompileOptions{FS: fstest.MapFS{
		"lib.d2": {Data: []byte(`common.node: Ready
deployment: {node: ${env}; *: {&label: production; style.fill: red}}`)},
		"nested.d2": {Data: []byte(`plain: @lib.common; scoped: @lib.deployment`)},
	}}
	root, err := compileTween(t, `a: @lib.common
b: @nested.plain
staging: {vars.env: staging; app: @lib.deployment}
prod: {vars.env: production; app: @lib.deployment}`, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if got := tweenText(t, root, id, "node"); got != "Ready" {
			t.Errorf("%s.node = %q", id, got)
		}
	}
	if got := tweenText(t, root, "prod", "app", "node", "style", "fill"); got != "red" {
		t.Errorf("production fill = %q", got)
	}
	if f := tweenField(root, "staging", "app", "node", "style", "fill"); f != nil {
		t.Errorf("staging fill = %v", f)
	}
	for _, imp := range []string{"lib", "lib.deployment", "nested.scoped"} {
		if _, err := compileTween(t, "app: @"+imp, opts); err == nil {
			t.Errorf("missing env compiled for @%s", imp)
		}
	}
}

func TestFilterErrorsAndScopeAcrossReexports(t *testing.T) {
	const library = `good.node: working
bad: {one: ready; two: ready; *: {&label: ${env}; style.fill: green}}`
	for _, wrapper := range []string{"both: @leaf", "both: {...@leaf}"} {
		opts := d2ir.CompileOptions{FS: fstest.MapFS{
			"leaf.d2":   {Data: []byte(library)},
			"middle.d2": {Data: []byte(wrapper)},
			"top.d2":    {Data: []byte("...@middle")},
		}}
		root, err := compileTween(t, "out: @top.both.good", opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := tweenText(t, root, "out", "node"); got != "working" {
			t.Errorf("selected label = %q", got)
		}
		root, err = compileTween(t, "out: @top.both.bad; out.vars.env: ready", opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := tweenText(t, root, "out", "two", "style", "fill"); got != "green" {
			t.Errorf("selected fill = %q", got)
		}
		for _, path := range []string{"both", "both.bad", "both.bad.one", "both.bad.two"} {
			_, err := compileTween(t, "out: @top."+path, opts)
			if err == nil || strings.Count(err.Error(), `could not resolve variable "env"`) != 1 {
				t.Errorf("@top.%s: expected one missing env error, got %v", path, err)
			}
		}
	}
}
