package d2exporter_test

import (
	"context"
	"encoding/base64"
	"html"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSequenceV2ExportedRoles(t *testing.T) {
	const timeline = `shape: sequence-diagram {mirrored: true}
system: {shape: actor-group; api}
"client.app"
request: {shape: edge-group; "client.app" -> system.api.work: Start}
system.api.note: Check {shape: page}
system.api.event: Ready {shape: diamond}
system.api.again: {shape: actor}
system.api.work -> "client.app": Done
`
	for _, nested := range []bool{false, true} {
		source, prefix := timeline, ""
		if nested {
			source = "modern: {\n" + timeline + "\n}\nplain: {a -> b: Ordinary}\nother -> modern: Outside"
			prefix = "modern."
		}
		d, err := compile(context.Background(), source)
		require.NoError(t, err)
		roles := make(map[string]string)
		for _, n := range d.Shapes {
			roles[n.ID] = n.SequenceRole
		}
		for id, role := range map[string]string{
			"system": "group", "system.api": "actor", `"client.app"`: "actor", "request": "group",
			"system.api.work": "span", "system.api.note": "note", "system.api.event": "event",
			"system.api.again": "repeat", "system.api.mirror": "repeat",
		} {
			require.Equal(t, role, roles[prefix+id], "%s%s", prefix, id)
		}
		if nested {
			require.Equal(t, "container", roles["modern"])
			require.Empty(t, roles["plain.a"])
			require.Empty(t, roles["other"])
		}
		var segments int
		for _, edge := range d.Connections {
			switch edge.Label {
			case "Start", "Done":
				require.Equal(t, "message", edge.SequenceRole, edge.ID)
			case "Outside", "Ordinary":
				require.Empty(t, edge.SequenceRole)
			default:
				if edge.SequenceRole == "" {
					continue
				}
				require.Equal(t, "lifeline", edge.SequenceRole, edge.ID)
				if edge.Src == prefix+"system.api" {
					segments++
				}
			}
		}
		require.Greater(t, segments, 1, "events split the API's lifeline")
	}
}

func TestCompactSequenceTypeAndInk(t *testing.T) {
	source := `flow: {
  shape: sequence-diagram
  a: Client
  b: Service {style: {font-size: 22; bold: false; fill: yellow; stroke: green; stroke-width: 3; border-radius: 0}}
  a -> b.work: Read
  b.work -> a: Result {style: {font-size: 21; italic: true; font-color: purple}}
  cut: {shape: sequence-diagram-checkpoint}
}
flow.a -> outside: External
`
	d, err := compile(t.Context(), source)
	require.NoError(t, err)
	shapes := map[string]d2target.Shape{}
	for _, s := range d.Shapes {
		shapes[s.ID] = s
	}
	for _, id := range []string{"flow.a", "flow.a.cut"} {
		s := shapes[id]
		require.Equal(t, 16, s.FontSize, id)
		require.True(t, s.Bold, id)
		require.Equal(t, 1.5, s.StrokeWidth, id)
		require.Equal(t, color.B1, s.Stroke, id)
		require.Equal(t, color.B6, s.Fill, id)
		require.Equal(t, 6, s.BorderRadius, id)
	}
	for _, id := range []string{"flow.b", "flow.b.cut"} {
		s := shapes[id]
		require.Equal(t, 22, s.FontSize, id)
		require.False(t, s.Bold, id)
		require.Equal(t, float64(3), s.StrokeWidth, id)
		require.Equal(t, "green", s.Stroke, id)
		require.Equal(t, "yellow", s.Fill, id)
		require.Zero(t, s.BorderRadius, id)
	}
	require.Equal(t, color.B1, shapes["flow.b.work"].Stroke)
	require.Equal(t, 2, shapes["flow.b.work"].BorderRadius)
	labels := map[string]d2target.Connection{}
	for _, c := range d.Connections {
		labels[c.Label] = c
		if c.SequenceRole == "lifeline" {
			require.Equal(t, float64(1), c.StrokeWidth)
			require.Equal(t, 5.0, c.StrokeDash)
			if c.Src == "flow.a" {
				require.Equal(t, color.N3, c.Stroke)
			} else {
				require.Equal(t, "green", c.Stroke)
			}
		}
	}
	require.Equal(t, 18, labels["Read"].FontSize)
	require.False(t, labels["Read"].Italic)
	require.Equal(t, color.N1, labels["Read"].Color)
	require.Equal(t, 21, labels["Result"].FontSize)
	require.True(t, labels["Result"].Italic)
	require.Equal(t, "purple", labels["Result"].Color)
	require.Equal(t, 13, labels["External"].FontSize)
	require.False(t, labels["External"].Italic)
}

func TestCompactSequenceStructuredHeaderFaces(t *testing.T) {
	d, err := compile(t.Context(), `shape: sequence-diagram
db: Records {shape: sql-table; style: {italic: true; font-size: 21}; id: int}
event: Event {shape: class; style: {bold: true; font-size: 20}; id: int}
db -> event
cut: {shape: sequence-diagram-checkpoint}
`)
	require.NoError(t, err)
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	require.Regexp(t, `class="text-italic[^"]*"[^>]*font-size:25px[^>]*>Records</text>`, string(svg))
	require.Regexp(t, `class="text-mono-bold[^"]*"[^>]*font-size:24px[^>]*>Event</text>`, string(svg))
	doc, err := d2scenebuild.Build(t.Context(), d, d2scenebuild.Options{})
	require.NoError(t, err)
	counts := map[string]int{}
	var visit func(*d2scene.Node)
	visit = func(n *d2scene.Node) {
		if run, ok := n.Primitive.(d2scene.TextRun); ok {
			switch run.Text {
			case "Records":
				require.Equal(t, "italic", run.Font.Style)
				require.EqualValues(t, 25, run.Font.Size)
				counts[run.Text]++
			case "Event":
				require.Equal(t, "bold", run.Font.Style)
				require.EqualValues(t, 24, run.Font.Size)
				counts[run.Text]++
			}
		}
		for _, child := range n.Children {
			visit(child)
		}
	}
	visit(doc.Root)
	require.Equal(t, map[string]int{"Records": 2, "Event": 2}, counts)
}

func TestSequenceV2RepeatedActorAppearance(t *testing.T) {
	t.Parallel()
	for _, theme := range []int64{0, 303} {
		ruler, err := textmeasure.NewRuler()
		require.NoError(t, err)
		source := `shape: sequence-diagram {mirrored: true}
a: Person {shape: person}
group: {shape: actor-group; b: Service}
a -> group.b
 a.note: Note {shape: page}
a.again: {shape: actor}
group.b -> a
`
		opts := &d2lib.CompileOptions{Ruler: ruler, ThemeID: &theme, LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2dagrelayout.DefaultLayout, nil }}
		d, g, err := d2lib.Compile(context.Background(), source, opts)
		require.NoError(t, err)
		byID := make(map[string]d2target.Shape)
		for _, s := range d.Shapes {
			byID[s.ID] = s
		}
		count := 0
		for _, obj := range g.Objects {
			if !obj.IsSequenceDiagramActorRepeat() {
				continue
			}
			count++
			repeated, ok := byID[obj.AbsID()]
			require.True(t, ok)
			original := byID[obj.SequenceDiagramActor().AbsID()]
			repeated.ID = original.ID
			repeated.Pos = original.Pos
			repeated.Level = original.Level
			repeated.ZIndex = original.ZIndex
			repeated.SequenceRole = original.SequenceRole
			require.Equal(t, original, repeated, "theme %d repeat %s", theme, obj.AbsID())
		}
		require.Equal(t, 3, count)
		plain, _, err := d2lib.Compile(context.Background(), strings.Replace(source, "mirrored: true", "mirrored: false", 1), opts)
		require.NoError(t, err)
		for _, original := range plain.Shapes {
			if original.ID != "group.b" {
				continue
			}
			mirrored := byID[original.ID]
			mirrored.Pos = original.Pos
			require.Equal(t, original, mirrored, "mirror must not change the original actor in theme %d", theme)
		}

	}
}

func TestNestedFrameUsesDarkerShadeInBothThemes(t *testing.T) {
	const source = `shape: sequence-diagram
outer: {shape: edge-group; inner: {shape: edge-group; a -> b}}`
	d, err := compile(t.Context(), source)
	require.NoError(t, err)

	inner := slices.IndexFunc(d.Shapes, func(s d2target.Shape) bool { return s.ID == "outer.inner" })
	require.NotEqual(t, -1, inner)
	require.Equal(t, color.N5, d.Shapes[inner].Fill)
	require.Empty(t, d.Shapes[inner].LabelFill)
	require.Equal(t, color.B1, d.Shapes[inner].Color)
	require.Equal(t, label.BorderTopCenter.String(), d.Shapes[inner].LabelPosition)
	require.Equal(t, d2target.SequenceFrameRadius, d.Shapes[inner].BorderRadius)
	require.Equal(t, float64(1), d.Shapes[inner].StrokeWidth)
	require.Equal(t, color.N3, d.Shapes[inner].Stroke)
	light, dark := int64(0), int64(200)
	lightPaint, darkPaint := "#dee4ec", "#1c1d29"
	opts := d2svg.RenderOpts{
		ThemeID:            &light,
		ThemeOverrides:     &d2target.ThemeOverrides{N5: &lightPaint},
		DarkThemeID:        &dark,
		DarkThemeOverrides: &d2target.ThemeOverrides{N7: &darkPaint},
	}
	for _, sketch := range []bool{false, true} {
		opts.Sketch = &sketch
		out, err := d2svg.Render(d, &opts)
		require.NoError(t, err)
		before, after, ok := strings.Cut(string(out), "@media screen and (prefers-color-scheme:dark)")
		require.True(t, ok)
		selector := ".fill-" + color.NestedFrameFill + "{fill:"
		require.Contains(t, before, selector+lightPaint)
		require.Contains(t, after, selector+darkPaint)
	}

	opts.ThemeID, opts.ThemeOverrides = &dark, opts.DarkThemeOverrides
	opts.DarkThemeID, opts.Sketch = nil, nil
	out, err := d2svg.Render(d, &opts)
	require.NoError(t, err)
	require.Contains(t, string(out), `fill="`+darkPaint+`"`)
}

func TestSequenceV2FrameCaptionFill(t *testing.T) {
	t.Parallel()
	const source = `shape: sequence-diagram
vars: {caption: "linear-gradient(red, blue)"}
classes.frame: {shape: edge-group; style.fill: green; label.style.fill: ${caption}}
one: First {class: frame; a -> b}
two: Second {class: frame; label.style.fill: transparent; b -> a}
three: Third {shape: edge-group; style.fill: orange; a -> b}
`
	d, err := compile(context.Background(), source)
	require.NoError(t, err)
	frames := map[string]d2target.Shape{}
	for _, s := range d.Shapes {
		if s.SequenceRole == "group" {
			frames[s.ID] = s
		}
	}
	require.True(t, frames["one"].Blend, "the authored frame fill should tint its backdrop")
	require.Equal(t, "green", frames["one"].Fill)
	require.Equal(t, "linear-gradient(red, blue)", frames["one"].LabelFill)
	require.Equal(t, "green", frames["two"].Fill)
	require.Equal(t, "transparent", frames["two"].LabelFill)
	require.Equal(t, frames["three"].Fill, frames["three"].LabelFill)
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	gradient, err := color.ParseGradient(frames["one"].LabelFill)
	require.NoError(t, err)
	_, def, found := strings.Cut(string(svg), `<linearGradient id="`)
	require.True(t, found)
	gradient.ID, _, found = strings.Cut(def, `"`)
	require.True(t, found)
	require.NotEmpty(t, gradient.ID)
	require.Contains(t, string(svg), color.GradientToSVG(gradient))
	require.Contains(t, html.UnescapeString(string(svg)), `url('#`+gradient.ID+`')`)

	for _, src := range []string{
		"shape: sequence-diagram\na.label.style.fill: red",
		"shape: sequence-diagram\na -> b: {label.style.fill: red}",
		"shape: sequence-diagram\na: {shape: edge-group; label.style.stroke: red}",
		"shape: sequence-diagram\na: {shape: edge-group; label.style.fill: nonsense}",
	} {
		_, err := compile(context.Background(), src)
		require.Error(t, err, src)
	}
}

func TestSequenceFrameTitleGap(t *testing.T) {
	d, err := compile(t.Context(), `shape: sequence-diagram
style.fill: transparent
a; b; c
pay: Payment {shape: edge-group; style.fill: transparent; a -> c: Request}
`)
	require.NoError(t, err)
	i := slices.IndexFunc(d.Shapes, func(s d2target.Shape) bool { return s.ID == "pay" })
	require.NotEqual(t, -1, i)
	frame := d.Shapes[i]
	require.True(t, frame.HasSequenceFrameTitle())
	lane := slices.IndexFunc(d.Connections, func(c d2target.Connection) bool { return c.SequenceRole == "lifeline" && c.Src == "b" })
	require.NotEqual(t, -1, lane)
	for _, sketch := range []bool{false, true} {
		gaps := d.SequenceLifelineLabelGaps(sketch, nil)
		require.True(t, slices.ContainsFunc(gaps[lane], func(g d2target.SequenceLabelGap) bool {
			return g.TopLeft.Y < float64(frame.Pos.Y) && g.TopLeft.Y+g.Height > float64(frame.Pos.Y)
		}))
		out, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		require.NoError(t, err)
		require.Regexp(t, `mask="url\(#[^"]+-frame-[^"]+\)"`, string(out))
		doc, err := d2scenebuild.Build(t.Context(), d, d2scenebuild.Options{
			Sketch:       sketch,
			SketchBudget: d2scenebuild.SketchBudget{MaxOperationSets: 1000, MaxOperations: 10000, MaxPathCommands: 10000},
		})
		require.NoError(t, err)
		var mask *d2scene.Mask
		var visit func(*d2scene.Node)
		visit = func(n *d2scene.Node) {
			if n.ID == "pay:shape" {
				mask = n.Mask
			}
			for _, child := range n.Children {
				visit(child)
			}
		}
		visit(doc.Root)
		require.NotNil(t, mask)
		require.Len(t, mask.Root.Children, 2, "no holes for message labels in the frame fill")
		gap := mask.Root.Children[1].Primitive.(d2scene.Rect).Box
		require.Equal(t, float64(frame.Pos.X)+float64(frame.Width)/2, gap.X+gap.Width/2)
		require.Equal(t, float64(frame.Pos.Y), gap.Y+gap.Height/2)
		require.EqualValues(t, frame.LabelWidth+2*d2target.SequenceTitlePadding, gap.Width)
	}
}

func TestSequenceV2BranchedFrames(t *testing.T) {
	const config = `vars: {enable: true}
classes: {alternatives: {shape: edge-group; shape.branched: ${enable}}}
`
	const timeline = `shape: sequence-diagram {numbered: true}
outcome: Payment outcome {
  class: alternatives
  success: Approved {api -> client: Receipt {vertical-gap: 0}}
  pending: "[On hold]" {
    wait: Wait {shape: edge-group; api -> worker: Await}
  }
  decline: {}
}
after: {shape: edge-group; api -> client: Done}`
	for _, nested := range []bool{false, true} {
		source, prefix := timeline, ""
		if nested {
			source = "trace: {\n" + timeline + "\n}\nexternal -> trace"
			prefix = "trace."
		}
		d, err := compile(context.Background(), config+source)
		require.NoError(t, err)
		shapes := map[string]d2target.Shape{}
		for _, s := range d.Shapes {
			shapes[s.ID] = s
		}
		frame := shapes[prefix+"outcome"]
		require.Equal(t, "group", frame.SequenceRole)
		var lastY int
		branches := []string{"success", "pending", "decline"}
		for i, id := range branches {
			guard := shapes[prefix+"outcome."+id]
			require.Equal(t, "branch", guard.SequenceRole, id)
			require.Equal(t, d2target.ShapeText, guard.Type)
			require.Equal(t, []string{"[Approved]", "[On hold]", "[decline]"}[i], guard.Label)
			require.Greater(t, guard.Pos.Y, lastY)
			require.Equal(t, shapes[prefix+"outcome.success"].Pos.X, guard.Pos.X)
			require.GreaterOrEqual(t, guard.Pos.X, frame.Pos.X)
			require.GreaterOrEqual(t, guard.Pos.Y, frame.Pos.Y+frame.LabelHeight)
			require.LessOrEqual(t, guard.Pos.X+guard.Width, frame.Pos.X+frame.Width)
			require.Equal(t, frame.Fill, guard.LabelFill)
			lastY = guard.Pos.Y
		}
		require.Equal(t, "group", shapes[prefix+"outcome.pending.wait"].SequenceRole)
		var dividers, lifelines int
		var receiptY float64
		for _, e := range d.Connections {
			switch e.SequenceRole {
			case "message":
				if e.Label == "Receipt" && e.SequenceNumber == 1 {
					receiptY = e.Route[0].Y
				}
				require.Equal(t, prefix+"api", e.Src)
				require.Contains(t, []string{prefix + "client", prefix + "worker"}, e.Dst)
			case "divider":
				guard := shapes[e.Dst]
				require.Equal(t, float64(guard.Pos.Y), e.Route[0].Y)
				require.Equal(t, e.Route[0].Y, e.Route[1].Y)
				require.Equal(t, float64(frame.Pos.X), e.Route[0].X)
				require.Equal(t, float64(frame.Pos.X+frame.Width), e.Route[1].X)
				require.Positive(t, e.StrokeDash)
				require.Less(t, e.Opacity, 1.)
				require.Positive(t, e.Opacity)
				require.Equal(t, frame.Stroke, e.Stroke)
				require.Positive(t, receiptY)
				require.Greater(t, e.Route[0].Y, receiptY)
				dividers++
			case "lifeline":
				lifelines++
			}
		}
		require.Equal(t, 2, dividers)
		require.Equal(t, 3, lifelines)
	}
}

func TestSequenceV2BranchOverlay(t *testing.T) {
	const base = `shape: sequence-diagram
decision: {shape: edge-group {branched: true}
  yes: {api -> client: Yes}
  no: {api -> client: No}
}
`
	_, err := compile(context.Background(), base+"decision.yes.(api -> client)[0].style.stroke: green")
	require.NoError(t, err, "restyling an earlier branch must preserve the message's position")
	_, err = compile(context.Background(), base+"decision.yes: {api -> client: Another}")
	require.ErrorContains(t, err, "events in sequence diagram branch decision.yes must be consecutive")
}

func TestNumberedSequencePreservesRichLabels(t *testing.T) {
	d, err := compile(context.Background(), `shape: sequence-diagram {numbered: inline}
a -> b: |md **bold** message|
b -> a: |md
  - item one
  - item two
|
a -> b: |js const value = 1|
b -> a: |latex x^2|
a -> b
`)
	require.NoError(t, err)
	var messages []d2target.Connection
	for _, c := range d.Connections {
		if c.SequenceRole == "message" {
			messages = append(messages, c)
		}
	}
	require.Len(t, messages, 5)
	for i, want := range []string{"**bold** message", "- item one\n- item two", "const value = 1", "x^2", ""} {
		c := messages[i]
		require.Equal(t, i+1, c.SequenceNumber)
		require.Equal(t, want, c.Label)
		require.Positive(t, c.LabelWidth)
		if c.Language != "" {
			require.Greater(t, c.SequenceNumberWidth, d2target.SequenceNumberGap)
			require.Greater(t, c.LabelWidth, c.SequenceNumberWidth)
		}
	}
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for _, n := range []string{">1.</text>", ">2.</text>", ">3.</text>", ">4.</text>", ">5</text>"} {
		require.Contains(t, string(svg), n)
	}
}

func TestSequenceConstantNearRoles(t *testing.T) {
	for _, tc := range []struct {
		source string
		roles  map[string]string
	}{
		{"shape: sequence-diagram\ntitle: Flow {near: top-center; extra}\na -> b", map[string]string{"title": "", "title.extra": "", "a": "actor", "b": "actor"}},
		{"main\ntrace: {near: top-center; shape: sequence-diagram; a -> b.work; b.n: Note {shape: page}; b.work -> a}", map[string]string{"main": "", "trace": "container", "trace.a": "actor", "trace.b.work": "span", "trace.b.n": "note"}},
	} {
		d, err := compile(context.Background(), tc.source)
		require.NoError(t, err)
		roles := make(map[string]string)
		for _, s := range d.Shapes {
			roles[s.ID] = s.SequenceRole
		}
		for id, want := range tc.roles {
			require.Contains(t, roles, id)
			require.Equal(t, want, roles[id], id)
		}
		for _, edge := range d.Connections {
			require.Contains(t, []string{"message", "lifeline"}, edge.SequenceRole, edge.ID)
		}
	}
}

func TestSequenceFrameAndGuardPaintAboveActivation(t *testing.T) {
	const source = `shape: sequence-diagram
a; b; c
c -> a.work: start
check: Retry on failure {
  shape: edge-group {branched: true}
  label.style.fill: "#ffe085"
  link: https://example.com/
  yes: Approved {a.work -> b: retry}
  no: Fallback while active {a.work -> b: give up}
}
a.work -> c: done`
	d, err := compile(context.Background(), source)
	require.NoError(t, err)
	for _, sketch := range []bool{false, true} {
		out, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		require.NoError(t, err)
		svg := string(out)
		shapeClass := func(id string) string {
			return `class="` + base64.URLEncoding.EncodeToString([]byte(id)) + `"`
		}
		bar := strings.Index(svg, shapeClass("a.work"))
		frame := strings.Index(svg, shapeClass("check"))
		require.GreaterOrEqual(t, frame, 0)
		require.Greater(t, bar, frame)
		require.Contains(t, svg, `aria-label="Retry on failure"`)
		require.Contains(t, svg, `tabindex="-1" aria-hidden="true"`)
		for _, caption := range []string{">Retry on failure</text>", ">[Fallback while active]</text>"} {
			require.Equal(t, 1, strings.Count(svg, caption))
			require.Greater(t, strings.Index(svg, caption), bar)
			require.Less(t, strings.Index(svg, caption), strings.Index(svg, ">give up</text>"))
		}
		// The caption backdrop is part of the overlay. The frame body still
		// sits behind the bar, and the original hyperlink stays accessible.
		require.Greater(t, strings.Index(svg, `fill="#ffe085"`), bar)

		doc, err := d2scenebuild.Build(context.Background(), d, d2scenebuild.Options{
			Sketch:       sketch,
			LinkBudget:   d2scenebuild.LinkBudget{MaxRegions: 1, MaxStringBytes: 64},
			SketchBudget: d2scenebuild.SketchBudget{MaxOperationSets: 1000, MaxOperations: 10000, MaxPathCommands: 10000},
		})
		require.NoError(t, err)
		require.Len(t, doc.Links, 1)
		var ids []string
		count := make(map[string]int)
		var walk func(*d2scene.Node)
		walk = func(n *d2scene.Node) {
			ids = append(ids, n.ID)
			count[n.ID]++
			for _, child := range n.Children {
				walk(child)
			}
		}
		walk(doc.Root)
		bar = slices.Index(ids, "a.work")
		frame = slices.Index(ids, "check")
		require.GreaterOrEqual(t, frame, 0)
		require.Greater(t, bar, frame)
		for _, id := range []string{"check:label-fill", "check:label:0", "check.no:label-fill", "check.no:label:0"} {
			require.Greater(t, slices.Index(ids, id), bar)
			require.Equal(t, 1, count[id])
		}
	}
}

func TestSequenceMessageIDsAddressRenderedConnections(t *testing.T) {
	const source = `seq: {
	shape: sequence-diagram
	f: {shape: edge-group {branched: true}; ok: {a -> b: One; a -> b: Two}}
	a -> b: Root
	f.ok.(a -> b)[1].style.stroke: green
}`
	d, err := compile(context.Background(), source)
	require.NoError(t, err)
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	ids := map[string]string{}
	for _, c := range d.Connections {
		if c.SequenceRole != "message" {
			continue
		}
		ids[c.Label] = c.ID
		require.Equal(t, "seq.a", c.Src)
		require.Equal(t, "seq.b", c.Dst)
		require.Contains(t, string(svg), `class="`+base64.URLEncoding.EncodeToString([]byte(html.EscapeString(c.ID)))+`"`)
		if c.Label == "Two" {
			require.Equal(t, "green", c.Stroke)
		}
	}
	require.Equal(t, map[string]string{"One": "seq.f.ok.(a -> b)[0]", "Two": "seq.f.ok.(a -> b)[1]", "Root": "seq.(a -> b)[0]"}, ids)
}

func TestExportIntoReusesOnlyOutputStorage(t *testing.T) {
	r, err := textmeasure.NewRuler()
	require.NoError(t, err)
	var dst d2target.Diagram
	for i, source := range []string{
		"shape: sequence-diagram {mirrored: true}\nA -> B.job: Start\nB.job -> A: Done",
		"shape: sequence-diagram\nA -> B: Retry",
		"shape: sequence-diagram\nA",
		"shape: sequence-diagram {numbered: inline}\nA -> B: 1\nB -> A: 2",
	} {
		_, g, err := d2lib.Compile(t.Context(), source, &d2lib.CompileOptions{Ruler: r, LayoutFunc: d2dagrelayout.DefaultLayout})
		require.NoError(t, err)
		want, err := d2exporter.Export(t.Context(), g, nil, nil)
		require.NoError(t, err)
		dst.Name = "stale"
		dst.Legend = &d2target.Legend{Label: "stale"}
		prevShapes, prevEdges := dst.Shapes, dst.Connections
		require.NoError(t, d2exporter.ExportInto(t.Context(), &dst, g, nil, nil))
		require.Equal(t, want, &dst)
		if i == 1 {
			require.Same(t, &prevShapes[0], &dst.Shapes[0])
			require.Same(t, &prevEdges[0], &dst.Connections[0])
			for j := len(dst.Connections); j < len(prevEdges); j++ {
				require.Zero(t, prevEdges[j])
			}
		}
	}
}

func TestSequenceLayoutConnectionMatchesExport(t *testing.T) {
	r, err := textmeasure.NewRuler()
	require.NoError(t, err)
	const source = `shape: sequence-diagram {numbered: paired}
A -> B.job: Start {height: 24; target-arrowhead: id}
B.job -> A: Done`
	_, g, err := d2lib.Compile(t.Context(), source, &d2lib.CompileOptions{Ruler: r, LayoutFunc: d2dagrelayout.DefaultLayout})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(g.Edges), 2)
	var trial d2target.Connection
	for _, e := range g.Edges {
		want := d2exporter.ToConnection(e, g.Theme)
		require.NotEmpty(t, want.ID)
		want.ID, want.Src, want.Dst = "", "", ""
		trial.ID = "stale"
		d2exporter.ExportConnectionForLayout(&trial, e, g.Theme)
		require.Equal(t, want, trial)
	}
}
