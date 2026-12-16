package d2compiler_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/assert"
)

func compileAnnotated(t *testing.T, source string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), nil)
	assert.Success(t, err)
	return g
}

func deepEqual(t *testing.T, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func object(t *testing.T, g *d2graph.Graph, id string) *d2graph.Object {
	t.Helper()
	for _, obj := range g.Objects {
		if obj.AbsID() == id {
			return obj
		}
	}
	t.Fatalf("no object %q", id)
	return nil
}

func TestAnnotationForms(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `a: {annotation: 4 s behind {shape: box; near: top-center; style.stroke: red}}
b.annotation.shape: underline
c.annotation: |md **hot** path |
d.annotation: plain
a -> b: {annotation: slow}
(a -> b)[0].annotation.shape: cross
`)

	a := object(t, g, "a").Annotation
	assert.String(t, "4 s behind", a.Label.Value)
	assert.String(t, "box", a.Shape.Value)
	assert.String(t, "top-center", a.Position.Value)
	assert.String(t, "red", a.Stroke.Value)

	// A mark needs no words.
	b := object(t, g, "b").Annotation
	assert.String(t, "", b.Label.Value)
	assert.String(t, "underline", b.Shape.Value)

	assert.String(t, "**hot** path", object(t, g, "c").Annotation.Label.Value)

	// With no shape named, the renderer chooses.
	d := object(t, g, "d").Annotation
	assert.String(t, "plain", d.Label.Value)
	if d.Shape != nil {
		t.Fatalf("unset shape compiled to %q", d.Shape.Value)
	}

	// The dotted form refines the annotation set in the connection's map.
	edge := g.Edges[0].Annotation
	assert.String(t, "slow", edge.Label.Value)
	assert.String(t, "cross", edge.Shape.Value)
}

func TestAnnotationFromClass(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `classes: {flagged: {annotation: check this {shape: box}}}
a.class: flagged
b: {class: flagged; annotation.shape: circle}
`)
	a := object(t, g, "a").Annotation
	assert.String(t, "check this", a.Label.Value)
	assert.String(t, "box", a.Shape.Value)

	// The object's own fields refine what its class set.
	b := object(t, g, "b").Annotation
	assert.String(t, "check this", b.Label.Value)
	assert.String(t, "circle", b.Shape.Value)
}

func TestAnnotationLastsOneBoard(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `classes: {flagged: {annotation: from a class}}
a; b; c: {class: flagged}
a -> b
annotation: root caption
a.annotation: on root
(a -> b)[0].annotation: on root
scenarios: {
  alt: {b.annotation: on the scenario}
}
steps: {
  one: {
    annotation: first
    b.annotation: on one
  }
  two: {
    d
  }
  three: {
    b.annotation: on three
  }
}
`)
	annotated := func(board *d2graph.Graph) map[string]string {
		found := make(map[string]string)
		if board.Root.Annotation != nil {
			found["(board)"] = board.Root.Annotation.Label.Value
		}
		for _, obj := range board.Objects {
			if obj.Annotation != nil {
				found[obj.AbsID()] = obj.Annotation.Label.Value
			}
		}
		for _, edge := range board.Edges {
			if edge.Annotation != nil {
				found[edge.AbsID()] = edge.Annotation.Label.Value
			}
		}
		return found
	}
	deepEqual(t, map[string]string{"(board)": "root caption", "a": "on root", "(a -> b)[0]": "on root", "c": "from a class"}, annotated(g))

	// A scenario and a step start from another board without its annotations.
	// A class is a declaration, so the annotation it carries applies on every
	// board that uses the class.
	deepEqual(t, map[string]string{"b": "on the scenario", "c": "from a class"}, annotated(g.Scenarios[0]))
	deepEqual(t, map[string]string{"(board)": "first", "b": "on one", "c": "from a class"}, annotated(g.Steps[0]))
	deepEqual(t, map[string]string{"c": "from a class"}, annotated(g.Steps[1]))
	deepEqual(t, map[string]string{"b": "on three", "c": "from a class"}, annotated(g.Steps[2]))
}

func TestAnnotationQuotedNameIsAShape(t *testing.T) {
	t.Parallel()

	// A quoted key is an ordinary name and carries forward like any shape.
	g := compileAnnotated(t, `"annotation": a shape
steps: {one: {x}}
`)
	for _, board := range []*d2graph.Graph{g, g.Steps[0]} {
		if board.Root.Annotation != nil {
			t.Fatal("quoted name compiled as the board's caption")
		}
		if len(board.Objects) == 0 || board.Objects[0].Label.Value != "a shape" {
			t.Fatalf("quoted name is not a shape on board %q", board.Name)
		}
	}
}

func TestCaptionCues(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `api; db: {r2}
annotation: |md The [API](api) reads [a replica](db.r2), then the [API](api) again. See [the docs](https://d2lang.com) or [nothing](missing). |
`)
	caption := g.Root.Annotation
	// A link to an object on the board becomes emphasis and a cue. Other
	// links are left for Markdown.
	assert.String(t, "The **API** reads **a replica**, then the **API** again. See [the docs](https://d2lang.com) or [nothing](missing).", caption.Markdown())
	deepEqual(t, []string{"api", "db.r2"}, caption.Cues)
	// The authored text is what tools read back and edit.
	if !strings.Contains(caption.Label.Value, "[API](api)") {
		t.Fatalf("authored caption was rewritten: %q", caption.Label.Value)
	}

	plain := compileAnnotated(t, `x
annotation: No links here.
`).Root.Annotation
	assert.String(t, "No links here.", plain.Markdown())
	assert.Equal(t, 0, len(plain.Cues))
}

func TestAnnotationHighlightArrowLasso(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `x.annotation: note {shape: highlight; style.font-color: navy}
y.annotation.shape: arrow
z.annotation.shape: lasso
x -> y: 40 ms {annotation.shape: highlight}
y -> z: {annotation: slow {shape: arrow}}
`)
	shapes := map[string]string{}
	for _, obj := range g.Objects {
		shapes[obj.ID] = obj.Annotation.Shape.Value
	}
	deepEqual(t, map[string]string{"x": "highlight", "y": "arrow", "z": "lasso"}, shapes)
	if x := g.Objects[0].Annotation; x.FontColor == nil || x.FontColor.Value != "navy" || x.Stroke != nil {
		t.Fatalf("font-color was not kept apart from the pen: %+v", x)
	}
	deepEqual(t, []string{"highlight", "arrow"}, []string{g.Edges[0].Annotation.Shape.Value, g.Edges[1].Annotation.Shape.Value})
}

func TestCaptionCueWithSpaces(t *testing.T) {
	t.Parallel()

	// Markdown wants a destination with a space in it wrapped in angle brackets.
	g := compileAnnotated(t, `load balancer -> api
annotation: |md Traffic enters at the [balancer](<load balancer>) and reaches the [API](api). |
`)
	deepEqual(t, []string{"load balancer", "api"}, g.Root.Annotation.Cues)
	if !strings.Contains(g.Root.Annotation.Text, "**balancer**") {
		t.Fatalf("the cue was not set in bold: %q", g.Root.Annotation.Text)
	}
}

func TestCaptionCuesMarkdownAware(t *testing.T) {
	t.Parallel()

	t.Run("ignores code spans, fenced blocks, images, and escaped brackets", func(t *testing.T) {
		t.Parallel()

		g := compileAnnotated(t, `api; db
annotation: ||md
Inline `+"`[api](api)`"+` and `+"``[db](db)``"+` stay code.

`+"```"+`
[api](api)
`+"```"+`

~~~
[db](db)
~~~

    [api](api)

Image ![alt](api) and escaped \[text](db) are not cues.
||
`)
		caption := g.Root.Annotation
		assert.Equal(t, 0, len(caption.Cues))
		assert.String(t, "", caption.Text)
		if !strings.Contains(caption.Markdown(), "`[api](api)`") {
			t.Fatalf("code span was rewritten: %q", caption.Markdown())
		}
		if !strings.Contains(caption.Markdown(), "![alt](api)") {
			t.Fatalf("image syntax was rewritten: %q", caption.Markdown())
		}
		if !strings.Contains(caption.Markdown(), `\[text](db)`) {
			t.Fatalf("escaped bracket was rewritten: %q", caption.Markdown())
		}
	})

	t.Run("styled link text, angle brackets, code spans, and external links together", func(t *testing.T) {
		t.Parallel()

		g := compileAnnotated(t, `api; load balancer
annotation: ||md
The [**api**](api) sits behind [the balancer](<load balancer>),
calls `+"[`api`](api)"+` (`+"`[api](api)`"+` is literal),
ignores ![icon](api) and \[nope](api),
and links to [the docs](https://d2lang.com).
||
`)
		caption := g.Root.Annotation
		deepEqual(t, []string{"api", "load balancer"}, caption.Cues)
		got := caption.Markdown()
		for _, want := range []string{
			"The **api** sits behind **the balancer**,",
			"**`api`**",
			"`[api](api)` is literal",
			"![icon](api)",
			`\[nope](api)`,
			"[the docs](https://d2lang.com)",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("resolved caption missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "****") {
			t.Errorf("already-bold cue was double-wrapped:\n%s", got)
		}
	})
}

func TestAnnotationErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, source, want string }{
		{"unknown shape", `x.annotation.shape: squiggle`, `unknown annotation shape "squiggle"`},
		{"trace on a shape", `x.annotation.shape: trace`, `"trace" follows a connection`},
		{"ring on a connection", `x -> y: {annotation.shape: circle}`, `on a connection use trace, cross, highlight or arrow`},
		{"lasso on a connection", `x -> y: {annotation.shape: lasso}`, `"lasso" marks a shape`},
		{"highlight on a connection without a label", `x -> y: {annotation.shape: highlight}`, `this connection has none; use trace`},
		{"shape on a board", `x; annotation: caption {shape: box}`, `a board's annotation is its caption and has no shape`},
		{"near on a board", `x; annotation: caption {near: top-center}`, `always placed below the diagram`},
		{"corner near", `x.annotation: note {near: top-left}`, `invalid annotation near "top-left"`},
		{"code block", "x.annotation: |go\n  fmt.Println()\n|", `annotation text is Markdown`},
		{"unexpected field", `x.annotation: note {width: 3}`, `unexpected field width in annotation`},
		{"style other than stroke", `x.annotation: note {style.fill: red}`, `can only style its "stroke"`},
		{"bad stroke", `x.annotation: note {style.stroke: notacolor}`, `expected "stroke" to be a valid named color`},
		{"bad font color", `x.annotation: note {style.font-color: notacolor}`, `expected "font-color" to be a valid named color`},
		{"gradient pen", `x.annotation: note {style.stroke: "linear-gradient(#f00, #00f)"}`, `expected "stroke" to be a valid named color ("orange") or a hex code`},
		{"list", `x.annotation: [1; 2]`, `not a list`},
		{"composite shape", `x.annotation.shape: {a: b}`, `annotation shape must be a single value`},
		{"arrowhead", `x -> y: {target-arrowhead.annotation: tip}`, `an arrowhead cannot be annotated`},
		{"edge in map", `x.annotation: {a -> b}`, `unexpected edges in map`},
		// "annotation" was an ordinary name before it became a keyword. The
		// ways an existing shape of that name fails all say how to keep it.
		{"shape named annotation", `annotation: {shape: text; near: a}`, `If "annotation" is the name of a shape here, quote it`},
		{"shape named annotation placed near another", `a; annotation: note {near: a}`, `If "annotation" is the name of a shape here, quote it`},
		{"container named annotation", `annotation: {child}`, `If "annotation" is the name of a shape here, quote it`},
		{"shape named annotation in a connection", `annotation -> a`, `reserved keywords are prohibited in edges. If "annotation" is the name of a shape here, quote it`},
		{"shape named annotation inside a connection's path", `a -> b.annotation`, `If "annotation" is the name of a shape here, quote it`},
		{"unsupported script element on shape", `a: Box { annotation: "hello <script>alert(1)</script> world" }`, `native Markdown SVG does not support HTML element <script>`},
		{"standalone script element", `a.annotation: "<script>alert(1)</script>"`, `native Markdown SVG does not support HTML element <script>`},
		{"standalone style element", "a.annotation: |md\n<style>body{color:red}</style>\n|", `native Markdown SVG does not support HTML element <style>`},
		{"unsupported iframe on board caption unquoted", `a; annotation: "See <iframe src=x></iframe>"`, `native Markdown SVG does not support HTML element <iframe>`},
		{"unsupported iframe on board caption quoted", `a; annotation: 'See <iframe src="x"></iframe>'`, `native Markdown SVG does not support HTML element <iframe>`},
		{"unsupported svg on connection", `a -> b: { annotation: "bad <svg><circle/></svg>" }`, `native Markdown SVG does not support HTML element <svg>`},
		{"unsupported video element", `a.annotation: '<video src="movie.mp4"></video>'`, `native Markdown SVG does not support HTML element <video>`},
		{"unsupported div element", `a.annotation: "<div>note</div>"`, `native Markdown SVG does not support HTML element <div>`},
		{"unsupported span element", `a.annotation: "<span>note</span>"`, `native Markdown SVG does not support HTML element <span>`},
		{"unsupported i element", `a.annotation: "<i>italic</i>"`, `native Markdown SVG does not support HTML element <i>`},
		{"unsupported sub element", `a.annotation: "H<sub>2</sub>O"`, `native Markdown SVG does not support HTML element <sub>`},
		{"unsupported sup element", `a.annotation: "x<sup>2</sup>"`, `native Markdown SVG does not support HTML element <sup>`},
		{"unsupported html from class", `classes: { bad: { annotation: "hi <script>alert(1)</script>" } }; a.class: bad`, `native Markdown SVG does not support HTML element <script>`},
		{"unsupported html in step", `a; steps: { one: { a.annotation: 'hi <iframe src="x"></iframe>' } }`, `native Markdown SVG does not support HTML element <iframe>`},
		{"unsupported html via variable substitution", `vars: { x: "<script>alert(1)</script>" }; a.annotation: "hi ${x}"`, `native Markdown SVG does not support HTML element <script>`},
		{"malformed unclosed br", `a.annotation: "foo<br>bar"`, `malformed Markdown`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.source), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Compile: got %v, want an error containing %q", err, tc.want)
			}
			report, valErr := d2compiler.Validate("test.d2", strings.NewReader(tc.source), nil)
			if valErr != nil {
				t.Fatalf("Validate returned unexpected error: %v", valErr)
			}
			if report.Valid || report.ErrorCount == 0 {
				t.Fatalf("Validate accepted invalid annotation: %+v", report)
			}
			matched := false
			for _, d := range report.Diagnostics {
				if d.Severity == "error" && strings.Contains(d.Message, tc.want) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("Validate diagnostics %+v missing error containing %q", report.Diagnostics, tc.want)
			}
		})
	}
}

func TestAnnotationValidMarkdownAndAllowedHTML(t *testing.T) {
	t.Parallel()

	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)

	source := `a: Box {
  annotation: |md
    **bold**, *italic*, ~~strike~~, ` + "`code`" + `, [link](https://example.com)
    <b>b</b> <strong>s</strong> <em>e</em> <code>c</code> <del>d</del> <s>s</s> <strike>st</strike><br/>next line
  |
}
b: Box {
  annotation: "Use ` + "`<script>alert(1)</script>`" + ` and &lt;iframe&gt; safely"
}
c: Box {
  annotation: ||md
    ` + "```html" + `
    <script>alert(1)</script>
    <iframe src="x"></iframe>
    ` + "```" + `
  ||
}
a -> b: {
  annotation: |md
    Escaped \<script\>tag\</script\> and hard break  
    second line
  |
}
annotation: |md See [the box](a), [box*1](a), ![badge](https://example.invalid/b.png), and ` + "`<script>`" + `. |
`
	report, err := d2compiler.Validate("test.d2", strings.NewReader(source), nil)
	assert.Success(t, err)
	if !report.Valid || report.ErrorCount != 0 {
		t.Fatalf("Validate rejected valid annotations: %+v", report)
	}

	g := compileAnnotated(t, source)
	// Caption cue with '*' uses <strong>...</strong> fallback, which must remain valid.
	if !strings.Contains(g.Root.Annotation.Markdown(), "<strong>box*1</strong>") {
		t.Fatalf("expected <strong> fallback in resolved caption, got %q", g.Root.Annotation.Markdown())
	}

	// Every compiled annotation must also pass native Markdown SVG layout.
	for _, note := range []string{
		g.Root.Annotation.Markdown(),
		object(t, g, "a").Annotation.Markdown(),
		object(t, g, "b").Annotation.Markdown(),
		object(t, g, "c").Annotation.Markdown(),
		g.Edges[0].Annotation.Markdown(),
	} {
		if _, err := textmeasure.LayoutMarkdown(note, ruler, nil, nil, 16); err != nil {
			t.Fatalf("LayoutMarkdown(%q) failed: %v", note, err)
		}
	}

	// Multiple '*' cues rewrite to <strong>...</strong> fallbacks whose '*'
	// characters can pair across tag boundaries in Goldmark; HTML5 and
	// LayoutMarkdown handle this cleanly so Validate and Compile must accept it.
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"wildcard domains", `a; b; annotation: "Match [*.example.com](a) and [*.internal.org](b)"`},
		{"asterisk labels", `a; b; annotation: "See [box*1](a) and [box*2](b)"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := d2compiler.Validate("test.d2", strings.NewReader(tc.source), nil)
			assert.Success(t, err)
			if !report.Valid || report.ErrorCount != 0 {
				t.Fatalf("Validate rejected %s: %+v", tc.name, report)
			}
			g := compileAnnotated(t, tc.source)
			if _, err := textmeasure.LayoutMarkdown(g.Root.Annotation.Markdown(), ruler, nil, nil, 16); err != nil {
				t.Fatalf("LayoutMarkdown(%q) failed: %v", g.Root.Annotation.Markdown(), err)
			}
		})
	}

	// A board caption with both a cue link and unsupported HTML must emit
	// exactly one error (no duplicate diagnostic after cue resolution).
	t.Run("caption cue and unsupported html single error", func(t *testing.T) {
		const badCaption = `a; annotation: "See [a](a) <script>alert(1)</script>"`
		report, err := d2compiler.Validate("test.d2", strings.NewReader(badCaption), nil)
		assert.Success(t, err)
		if report.Valid || report.ErrorCount != 1 || len(report.Diagnostics) != 1 {
			t.Fatalf("expected exactly 1 error diagnostic, got %+v", report)
		}
		if !strings.Contains(report.Diagnostics[0].Message, "native Markdown SVG does not support HTML element <script>") {
			t.Fatalf("unexpected diagnostic message: %+v", report.Diagnostics[0])
		}
	})
}

func markdownLineCount(t *testing.T, ruler *textmeasure.Ruler, markdown string) int {
	t.Helper()
	layout, err := textmeasure.LayoutMarkdown(markdown, ruler, nil, nil, 16)
	assert.Success(t, err)
	lines := make(map[float64]struct{})
	for _, primitive := range layout.Primitives {
		if primitive.Kind == textmeasure.MarkdownTextPrimitive {
			lines[primitive.Y] = struct{}{}
		}
	}
	return len(lines)
}

func TestAnnotationNewlineEscape(t *testing.T) {
	t.Parallel()

	g := compileAnnotated(t, `vars: { note: "foo\nbar" }
classes: { marked: { annotation: "foo\nbar" } }
a.annotation: "foo\nbar" {shape: circle}
b.annotation: "foo<br/>bar" {shape: circle}
c.annotation: "foo\\nbar"
d.annotation: |md
  foo
  bar
|
e.annotation: "one\ntwo\nthree"
f.annotation: "keep  \nhard"
g.annotation: `+"\"```\\ncode\\n```\""+`
h.annotation: "**foo**\n*bar*"
i -> j: {annotation: "foo\nbar"}
k.annotation: ${note}
m.class: marked
n.annotation: 'foo\nbar'
p.annotation: "foo\n\nbar"
annotation: "cap\ntion"
`)

	assert.String(t, "foo<br/>bar", object(t, g, "a").Annotation.Label.Value)
	assert.String(t, object(t, g, "a").Annotation.Label.Value, object(t, g, "b").Annotation.Label.Value)
	assert.String(t, `foo\nbar`, object(t, g, "c").Annotation.Label.Value)
	if strings.Contains(object(t, g, "d").Annotation.Label.Value, "<br") {
		t.Fatalf("block string newline was rewritten: %q", object(t, g, "d").Annotation.Label.Value)
	}
	assert.String(t, "one<br/>two<br/>three", object(t, g, "e").Annotation.Label.Value)
	if strings.Contains(object(t, g, "f").Annotation.Label.Value, "<br") {
		t.Fatalf("markdown hard break was rewritten: %q", object(t, g, "f").Annotation.Label.Value)
	}
	assert.String(t, "```\ncode\n```", object(t, g, "g").Annotation.Label.Value)
	assert.String(t, "**foo**<br/>*bar*", object(t, g, "h").Annotation.Label.Value)
	assert.String(t, "foo<br/>bar", g.Edges[0].Annotation.Label.Value)
	assert.String(t, "foo<br/>bar", object(t, g, "k").Annotation.Label.Value)
	assert.String(t, "foo<br/>bar", object(t, g, "m").Annotation.Label.Value)
	assert.String(t, `foo\nbar`, object(t, g, "n").Annotation.Label.Value)
	if strings.Contains(object(t, g, "p").Annotation.Label.Value, "<br") {
		t.Fatalf("paragraph break was rewritten: %q", object(t, g, "p").Annotation.Label.Value)
	}
	assert.String(t, "cap<br/>tion", g.Root.Annotation.Label.Value)

	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)
	broken := object(t, g, "a").Annotation.Markdown()
	explicit := object(t, g, "b").Annotation.Markdown()
	if got, want := markdownLineCount(t, ruler, broken), markdownLineCount(t, ruler, explicit); got != 2 || got != want {
		t.Fatalf(`\n laid out on %d lines, <br/> on %d`, got, want)
	}
	if got := markdownLineCount(t, ruler, object(t, g, "d").Annotation.Markdown()); got != 1 {
		t.Fatalf("block string laid out on %d lines, want 1", got)
	}
	if got := markdownLineCount(t, ruler, object(t, g, "e").Annotation.Markdown()); got != 3 {
		t.Fatalf("three escapes laid out on %d lines, want 3", got)
	}
}
