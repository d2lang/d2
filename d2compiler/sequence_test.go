package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func compileSequence(t *testing.T, source string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(source), nil)
	require.NoError(t, err)
	return g
}

func sequenceObject(t *testing.T, g *d2graph.Graph, path string) *d2graph.Object {
	t.Helper()
	obj, ok := g.Root.HasChild(strings.Split(path, "."))
	require.True(t, ok, "missing %s", path)
	return obj
}

func TestSequenceV2Groups(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram {
  mirrored: true; numbered: true
}
team: {shape: actor-group; a}
first: {
  shape: edge-group
  a.work -> b: begin
  nested: {
    shape: edge-group
    b -> a.work: finish {vertical-gap: 0}
    team.a: {note: hello {shape: page}}
    team.a -> b
  }
}
`)
	require.Len(t, g.Objects, 8)
	require.True(t, g.Root.Sequence.Mirrored)
	require.True(t, g.Root.Sequence.Numbered)
	a := sequenceObject(t, g, "a")
	b := sequenceObject(t, g, "b")
	span := sequenceObject(t, g, "a.work")
	group := sequenceObject(t, g, "first")
	nested := sequenceObject(t, g, "first.nested")
	note := sequenceObject(t, g, "team.a.note")
	require.True(t, a.IsSequenceDiagramActor())
	require.True(t, b.IsSequenceDiagramActor())
	require.True(t, span.IsSequenceDiagramSpan())
	require.Empty(t, span.Label.Value)
	require.True(t, note.IsSequenceDiagramNote())
	require.True(t, note.ContainedBy(nested))
	require.True(t, sequenceObject(t, g, "team.a").IsSequenceDiagramActor())
	require.Len(t, group.ChildrenArray, 1)
	require.Empty(t, nested.ChildrenArray)
	require.Len(t, g.Edges, 3)
	require.Same(t, span, g.Edges[0].Src)
	require.Same(t, b, g.Edges[0].Dst)
	require.True(t, g.Edges[0].ContainedBy(group))
	require.Equal(t, "begin", g.Edges[0].Label.Value)
	require.Equal(t, 1, g.Edges[0].SequenceNumber)
	require.Equal(t, "finish", g.Edges[1].Label.Value)
	require.Equal(t, 2, g.Edges[1].SequenceNumber)
	require.Equal(t, "0", g.Edges[1].VerticalGap.Value)
	require.Equal(t, "", g.Edges[2].Label.Value)
	require.Equal(t, 3, g.Edges[2].SequenceNumber)
	require.Same(t, sequenceObject(t, g, "team.a"), g.Edges[2].Src)
}

func TestSequenceV2ActorDescendants(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
a: {
  a
  named: Work {label.near: top-left}
  event: Retry {shape: diamond}
  again: {shape: actor}
  note: hello {shape: page}
}
a.a -> a.named
`)
	require.True(t, sequenceObject(t, g, "a.a").IsSequenceDiagramSpan())
	require.Empty(t, sequenceObject(t, g, "a.a").Label.Value)
	require.Equal(t, "Work", sequenceObject(t, g, "a.named").Label.Value)
	require.True(t, sequenceObject(t, g, "a.event").IsSequenceDiagramEvent())
	require.True(t, sequenceObject(t, g, "a.again").IsSequenceDiagramActorRepeat())
	require.True(t, sequenceObject(t, g, "a.note").IsSequenceDiagramNote())
}

func TestSequenceConstantNearContents(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `layout: sequence
Title: {near: top-center}
App -> Bank.charge: Charge
Key: {
  near: bottom-center
  Team: {Customer}
  Request -> Reply
  Request -> Reply: Sends
}
App -> Title
Bank.charge -> App: Approved
`)
	for path, label := range map[string]string{
		"Key.Team": "Team", "Key.Team.Customer": "Customer", "Key.Request": "Request", "Key.Reply": "Reply", "Bank.charge": "",
	} {
		require.Equal(t, label, sequenceObject(t, g, path).Label.Value, path)
	}
	var numbers []int
	for _, e := range g.Edges {
		numbers = append(numbers, e.SequenceNumber)
	}
	require.Equal(t, []int{1, 0, 0, 0, 2}, numbers)
}

func TestSequenceV2ShapeOptions(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `plain: {
  shape: sequence-diagram
  vars: {numbered: chapter; mirror: true; mirrored: true}
  numbered -> mirrored: ${numbered}
}
configured: {
  vars: {enabled: true}
  shape.numbered: ${enabled}
  shape: sequence-diagram {mirrored: true}
  numbered -> mirror: chapter
}
scenarios: {unmirrored: {configured.shape.mirrored: false}}
`)
	plain := sequenceObject(t, g, "plain")
	configured := sequenceObject(t, g, "configured")
	require.Equal(t, &d2graph.SequenceOptions{Numbered: true, NumberStyle: "paired"}, plain.Sequence)
	require.Equal(t, &d2graph.SequenceOptions{Numbered: true, NumberStyle: "paired", Mirrored: true}, configured.Sequence)
	require.Len(t, g.Edges, 2)
	require.Equal(t, "chapter", g.Edges[0].Label.Value)
	require.Equal(t, "chapter", g.Edges[1].Label.Value)
	require.Equal(t, 1, g.Edges[1].SequenceNumber)
	require.True(t, sequenceObject(t, g, "plain.numbered").IsSequenceDiagramActor())
	require.True(t, sequenceObject(t, g, "plain.mirrored").IsSequenceDiagramActor())
	require.Len(t, g.Scenarios, 1)
	require.Equal(t, &d2graph.SequenceOptions{Numbered: true, NumberStyle: "paired"}, sequenceObject(t, g.Scenarios[0], "configured").Sequence)
}

func TestSequenceV2NumberStyles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ value, style string }{
		{"", "paired"}, {"true", "paired"}, {"false", ""},
		{"paired", "paired"}, {"inline", "inline"}, {"filled", "filled"}, {"tinted", "tinted"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			source := "shape: sequence-diagram"
			if tc.value != "" {
				source += " {numbered: " + tc.value + "}"
			}
			g := compileSequence(t, source+`
a -- b: Before
a -> b: Request
f: {
  shape: edge-group
  a -- b: Wait {style.stroke-dash: 0}
  a <- b: Reply {style.stroke-dash: 3}
}
b -- b
b <-> c: Sync
a -> c`)
			require.Equal(t, tc.style != "", g.Root.Sequence.Numbered)
			require.Equal(t, tc.style, g.Root.Sequence.NumberStyle)
			want := []int{0, 1, 0, 2, 0, 3, 4}
			require.Len(t, g.Edges, len(want))
			for i, number := range want {
				if tc.style == "" || number == 0 {
					require.Zero(t, g.Edges[i].SequenceNumber)
					require.Empty(t, g.Edges[i].SequenceNumberStyle)
					continue
				}
				require.Equal(t, number, g.Edges[i].SequenceNumber)
				require.Equal(t, tc.style, g.Edges[i].SequenceNumberStyle)
			}
		})
	}
}

func TestSequenceNumberStyleInheritance(t *testing.T) {
	t.Parallel()
	const source = `...@styles
vars: {mode: tinted}
first: {class: trace; a -> b}
second: {class: trace; shape.numbered: ${mode}; a -> b}
third: {class: trace; shape.numbered: false; a -> b}
scenarios: {variant: {first.shape.numbered: inline}}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), &d2compiler.CompileOptions{
		FS: fstest.MapFS{"styles.d2": {Data: []byte("classes.trace.shape: sequence-diagram {numbered: filled}")}},
	})
	require.NoError(t, err)
	require.Len(t, g.Scenarios, 1)
	for i, graph := range []*d2graph.Graph{g, g.Scenarios[0]} {
		require.Len(t, graph.Edges, 3)
		want := map[string]string{"first": "filled", "second": "tinted", "third": ""}
		if i == 1 {
			want["first"] = "inline"
		}
		for _, e := range graph.Edges {
			require.Contains(t, want, e.Src.Parent.ID)
			require.Equal(t, want[e.Src.Parent.ID], e.SequenceNumberStyle)
		}
	}
}

func TestSequenceV2ShapeOptionGlobs(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `vars: {show-footer: true}
*: {
  &shape: sequence-diagram
  shape.numbered: true
  shape.mirrored: ${show-footer}
}
checkout: {shape: sequence-diagram; buyer -> shop: Pay}
refund: {shape: sequence-diagram; shop -> buyer: Refund; shape.numbered: false}
plain: {a -> b: Ordinary}
box.shape: rectangle
*: {&shape.numbered: true; style.stroke: red}
*: {&shape.numbered: false; style.stroke: blue}
`)
	checkout := sequenceObject(t, g, "checkout")
	refund := sequenceObject(t, g, "refund")
	require.Equal(t, &d2graph.SequenceOptions{Numbered: true, NumberStyle: "paired", Mirrored: true}, checkout.Sequence)
	require.Equal(t, &d2graph.SequenceOptions{Mirrored: true}, refund.Sequence)
	require.Equal(t, "red", checkout.Style.Stroke.Value)
	require.Equal(t, "blue", refund.Style.Stroke.Value)
	require.Nil(t, sequenceObject(t, g, "plain").Style.Stroke)
	require.Nil(t, sequenceObject(t, g, "box").Style.Stroke)
	require.Len(t, g.Edges, 3)
	require.Equal(t, "Pay", g.Edges[0].Label.Value)
	require.Equal(t, 1, g.Edges[0].SequenceNumber)
	require.Equal(t, "Refund", g.Edges[1].Label.Value)
	require.Equal(t, "Ordinary", g.Edges[2].Label.Value)
}

func TestSequenceV2Invalid(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ source, want string }{
		{`shape: sequence-diagram {branched: true}`, "unknown sequence diagram shape option"},
		{`shape: sequence-diagram; result: {shape: edge-group {branched: yes}}`, "shape.branched must be true or false"},
		{`shape: sequence-diagram; result: {shape: edge-group {branched: true}; a -> b}`, "place messages inside a named branch"},
		{`shape: sequence-diagram; result: {shape: edge-group {branched: true}; ok: {shape: square}}`, "a branch cannot have a shape"},
		{`shape: sequence-diagram {mirrored: maybe}`, "shape.mirrored must be true or false"},
		{`shape: sequence-diagram; shape.numbered: {yes}`, "shape.numbered must be paired, inline, filled, tinted, true or false"},
		{`shape: sequence-diagram {numbered: yes}`, "shape.numbered must be paired, inline, filled, tinted, true or false"},
		{`shape: sequence-diagram; shape.mirror: true`, "unknown sequence diagram shape option \"mirror\" (available: numbered, mirrored)"},
		{`shape: sequence-diagram {numbering: true}`, "unknown sequence diagram shape option \"numbering\""},
		{`shape: sequence-diagram {a -> b}`, "cannot contain connections"},
		{`shape: rectangle {mirrored: true}`, "shape does not accept composite"},
		{`shape: sequence_diagram; shape.numbered: true`, `"shape" must be the last part of the key`},
		{`a -> b: {shape: sequence-diagram {numbered: true}}`, "connections and arrowheads cannot declare object shape options"},
		{`shape: sequence-diagram; a -> b: {target-arrowhead.shape: diamond {mirrored: true}}`, "connections and arrowheads cannot declare object shape options"},
		{`shape: sequence-diagram; a -> b: hi {label.near: border-left-top}`, "sequence message label.near"},
		{`shape: sequence-diagram; a.note.shape: page; a.note -> b`, "can only connect actors or spans"},
		{`shape: sequence-diagram; **.shape: oval; App -> Bank; Legend: {near: top-right; Red -> Blue}`, "can only connect actors or spans"},
		{`shape: sequence-diagram; a.event.shape: diamond; a.event -> b`, "can only connect actors or spans"},
		{`shape: sequence-diagram; a.again.shape: actor; a.again -> b`, "can only connect actors or spans"},
		{`shape: sequence-diagram; group.shape: edge-group; group -> b`, "can only connect actors or spans"},
		{`shape: sequence-diagram; group.shape: actor-group; group -> b`, "can only connect actors or spans"},
		{`shape: sequence-diagram; a.note: {shape: page; child}`, "cannot have children"},
		{`shape: sequence-diagram; inner.shape: sequence_diagram`, "actors in sequence diagrams cannot themselves be sequence diagrams"},
		{`a.shape: edge-group`, "edge-group must be inside"},
		{`shape: actor-group`, "actor-group must be inside"},
		{`a.shape: actor`, "shape actor must be a descendant"},
	} {
		t.Run(tt.source, func(t *testing.T) {
			_, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(tt.source), nil)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestSequenceV2ScopesAndBoards(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("root.d2", strings.NewReader(`...@actors
ordinary: {a -> b}
seq: {
  shape: sequence-diagram
  group: {shape: edge-group; a: {work -> _.b}; a -> b}
}
layers: {example: {shape: sequence-diagram; group: {shape: edge-group; x -> y}}}
`), &d2compiler.CompileOptions{FS: fstest.MapFS{
		"actors.d2": &fstest.MapFile{Data: []byte(`imported: {shape: sequence-diagram; group: {shape: edge-group; x -> y}}`)},
	}})
	require.NoError(t, err)
	require.NotNil(t, sequenceObject(t, g, "ordinary.a"))
	require.NotNil(t, sequenceObject(t, g, "ordinary.b"))
	require.NotNil(t, sequenceObject(t, g, "seq.a.work"))
	require.NotNil(t, sequenceObject(t, g, "seq.b"))
	require.NotNil(t, sequenceObject(t, g, "imported.x"))
	require.Len(t, g.Layers, 1)
	require.NotNil(t, sequenceObject(t, g.Layers[0], "x"))
	require.Empty(t, sequenceObject(t, g.Layers[0], "group").ChildrenArray)
}

func TestLegacyAndV2SequenceRules(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(`classes.legacy.shape: sequence_diagram
before: {
  class: legacy
  client; api
  request: {client -> api: Read}
  api.memo: Cache hit
}
after: {
  shape: sequence-diagram {numbered: true}
  request: {shape: edge-group; client -> api: Read}
  api.memo: Cache hit {shape: page}
}
layers.imported: {...@old}
`), &d2compiler.CompileOptions{
		FS: fstest.MapFS{"old.d2": {Data: []byte("shape: sequence_diagram\na; b\npart: {a -> b}")}},
	})
	require.NoError(t, err)
	require.Len(t, g.Edges, 2)
	for _, name := range []string{"before", "after"} {
		diagram := sequenceObject(t, g, name)
		modern := name == "after"
		require.True(t, diagram.IsSequenceDiagram())
		require.Equal(t, modern, diagram.IsSequenceDiagramV2())
		require.True(t, sequenceObject(t, g, name+".request").IsSequenceDiagramGroup())
		require.True(t, sequenceObject(t, g, name+".api.memo").IsSequenceDiagramNote())
		edge := g.Edges[0]
		if modern {
			edge = g.Edges[1]
			require.Equal(t, 1, edge.SequenceNumber)
			require.Equal(t, "after.request.(client -> api)[0]", edge.AbsID())
		} else {
			require.Nil(t, diagram.Sequence)
			require.Equal(t, 0, edge.SequenceNumber)
			require.Equal(t, "before.(client -> api)[0]", edge.AbsID())
		}
		require.Same(t, sequenceObject(t, g, name+".client"), edge.Src)
		require.Same(t, sequenceObject(t, g, name+".api"), edge.Dst)
	}
	require.Len(t, g.Layers, 1)
	board := g.Layers[0]
	require.True(t, board.Root.IsSequenceDiagram())
	require.False(t, board.Root.IsSequenceDiagramV2())
	require.True(t, sequenceObject(t, board, "part").IsSequenceDiagramGroup())
	require.Same(t, sequenceObject(t, board, "a"), board.Edges[0].Src)
}

func TestSequenceV2HoistedAttributeOrder(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`first: {shape: edge-group; a: Early {style.fill: red}; a -> b}
 a: Later {style.fill: blue}`,
		`a: Early {style.fill: red}
 first: {shape: edge-group; a: Later {style.fill: blue}; a -> b}`,
		`first: {shape: edge-group; a: Early {style.fill: red}; a -> b}
 a: Middle {style.fill: green}
 second: {shape: edge-group; a: Later {style.fill: blue}; a -> b}`,
	} {
		g := compileSequence(t, "shape: sequence-diagram\n"+source)
		a := sequenceObject(t, g, "a")
		require.Equal(t, "Later", a.Label.Value)
		require.Equal(t, "blue", a.Style.Fill.Value)
	}
}

func TestSequenceV2ClassShapes(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `classes: {
 diagram: {shape: sequence-diagram {mirrored: true}}
 numbered: {shape.numbered: true}
 messages: {shape: edge-group}
 participants: {shape: actor-group}
}
class: [diagram; numbered]
shape.mirrored: false
team: {class: participants; a}
handshake: {class: messages; team.a -> b}
`)
	require.True(t, g.Root.IsSequenceDiagramV2())
	require.Equal(t, &d2graph.SequenceOptions{Numbered: true, NumberStyle: "paired"}, g.Root.Sequence)
	require.True(t, sequenceObject(t, g, "handshake").IsSequenceDiagramGroup())
	require.True(t, sequenceObject(t, g, "team.a").IsSequenceDiagramActor())
	require.Same(t, sequenceObject(t, g, "team.a"), g.Edges[0].Src)
	require.Same(t, sequenceObject(t, g, "b"), g.Edges[0].Dst)
}

func TestSequenceV2HoistedActorMessages(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
first: {shape: edge-group; a: {work -> _.b: first}}
second: {shape: edge-group; a: {work -> _.b: second}}
`)
	require.Len(t, g.Edges, 2)
	require.Equal(t, "first", g.Edges[0].Label.Value)
	require.Equal(t, "second", g.Edges[1].Label.Value)
	require.Equal(t, 0, g.Edges[0].Index)
	require.Equal(t, 1, g.Edges[1].Index)
	require.True(t, g.Edges[0].ContainedBy(sequenceObject(t, g, "first")))
	require.True(t, g.Edges[1].ContainedBy(sequenceObject(t, g, "second")))
}

func TestSequenceV2ImportOrder(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("root.d2", strings.NewReader(`shape: sequence-diagram
shape.numbered: true
a -> b: Before
...@messages
c -> a: After
`), &d2compiler.CompileOptions{FS: fstest.MapFS{
		"messages.d2": &fstest.MapFile{Data: []byte(`b -> c: Imported
a.note: At import {shape: page}`)},
	}})
	require.NoError(t, err)
	labels := make(map[string]*d2graph.Edge)
	for _, edge := range g.Edges {
		labels[edge.Label.Value] = edge
	}
	require.Equal(t, 1, labels["Before"].SequenceNumber)
	require.Equal(t, 2, labels["Imported"].SequenceNumber)
	require.Equal(t, 3, labels["After"].SequenceNumber)
	require.Negative(t, slices.Compare(labels["Imported"].SequenceOrder, sequenceObject(t, g, "a.note").SequenceOrder))
	require.Negative(t, slices.Compare(sequenceObject(t, g, "a.note").SequenceOrder, labels["After"].SequenceOrder))
}

func TestSequenceV2DirectImportOrder(t *testing.T) {
	t.Parallel()
	const frame = `shape: edge-group
Client: Default
Client -> API: Upload
API -> Client: Timeout`
	files := fstest.MapFS{
		"template.d2": {Data: []byte(frame)},
		"library.d2":  {Data: []byte("attempt: {" + frame + "}")},
	}
	for _, imp := range []string{"@template", "@library.attempt"} {
		t.Run(imp, func(t *testing.T) {
			src := `shape: sequence-diagram
Client: Mobile
Observer
First: ` + imp + `
Client -> API: Check status
Second: ` + imp + `
Second.(API -> Client)[0].label: Stored`
			g, _, err := d2compiler.Compile("root.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: files})
			require.NoError(t, err)
			var ordered []string
			for i, item := range d2graph.SequenceTimeline(g.Edges, nil, nil, nil) {
				require.Equal(t, i+1, item.Edge.SequenceNumber)
				ordered = append(ordered, item.Edge.Label.Value)
			}
			require.Equal(t, []string{"Upload", "Timeout", "Check status", "Upload", "Stored"}, ordered)
			// The local declaration still fixes both the label and lane.
			client := sequenceObject(t, g, "Client")
			require.Equal(t, "Mobile", client.Label.Value)
			require.Negative(t, slices.Compare(client.SequenceOrder, sequenceObject(t, g, "Observer").SequenceOrder))
		})
	}
}

func TestSequenceV2NestedDirectImportOrder(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"outer.d2": {Data: []byte(`shape: edge-group
a -> b: Begin
inner: @nested
b -> a: End`)},
		"nested.d2": {Data: []byte(`shape: edge-group
a.note: At import {shape: page}
a -> b: Work`)},
	}
	g, _, err := d2compiler.Compile("root.d2", strings.NewReader("shape: sequence-diagram\nouter: @outer"), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	note := sequenceObject(t, g, "a.note")
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{note}, nil, nil)
	require.Len(t, rows, 4)
	require.Same(t, note, rows[1].Object)
	require.Equal(t, "Begin", rows[0].Edge.Label.Value)
	require.Equal(t, "Work", rows[2].Edge.Label.Value)
	require.Equal(t, "End", rows[3].Edge.Label.Value)
}

func TestSequenceV2ImportedAttributeOrder(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"shape: sequence-diagram\n...@early\na: Later {style.fill: blue}",
		"shape: sequence-diagram\na: Early {style.fill: red}\n...@late",
		"shape: sequence-diagram\n...@early\na: Middle {style.fill: green}\n...@late",
	} {
		g, _, err := d2compiler.Compile("root.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: fstest.MapFS{
			"early.d2": &fstest.MapFile{Data: []byte(`g: {shape: edge-group; a: Early {style.fill: red}; a -> b}`)},
			"late.d2":  &fstest.MapFile{Data: []byte(`h: {shape: edge-group; a: Later {style.fill: blue}; a -> b}`)},
		}})
		require.NoError(t, err)
		require.Equal(t, "Later", sequenceObject(t, g, "a").Label.Value)
		require.Equal(t, "blue", sequenceObject(t, g, "a").Style.Fill.Value)
	}
}

func TestSequenceV2SubstitutedAttributeOrder(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
vars: {later: Later}
a: Early
first: {shape: edge-group; a: ${later}; a -> b}
a: {style.fill: blue}
`)
	require.Equal(t, "Later", sequenceObject(t, g, "a").Label.Value)
	require.Equal(t, "blue", sequenceObject(t, g, "a").Style.Fill.Value)
}

func TestSequenceV2GroupNameEndpoint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, diagnostic string }{
		{`shape: sequence-diagram; g: {shape: edge-group; g -> b}`, "conflicts with an edge-group"},
		{`shape: sequence-diagram; g: {shape: edge-group; _.g -> b}`, "can only connect actors or spans"},
		{`shape: sequence-diagram; g: {shape: edge-group; b -> g}`, "conflicts with an edge-group"},
		{`shape: sequence-diagram; g: {shape: edge-group; nested: {shape: edge-group; g -> b}}`, "conflicts with an edge-group"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(tc.source), nil)
			require.ErrorContains(t, err, tc.diagnostic)
			require.NotContains(t, err.Error(), "\n")
		})
	}
	_, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(`shape: sequence-diagram
 g: {shape: edge-group; g: {shape: circle}; g -> b}`), nil)
	require.ErrorContains(t, err, "conflicts with an edge-group")
	g := compileSequence(t, `shape: sequence-diagram
messages: {shape: edge-group; a: {work -> _.a}}
`)
	require.Len(t, g.Edges, 1)
	require.Same(t, sequenceObject(t, g, "a.work"), g.Edges[0].Src)
	require.Same(t, sequenceObject(t, g, "a"), g.Edges[0].Dst)
}

func TestSequenceV2StructuredActorTimeline(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ shape, members string }{
		{"sql-table", "id: int"},
		{"class", "+name: string; +method()"},
	} {
		t.Run(tt.shape, func(t *testing.T) {
			g := compileSequence(t, `shape: sequence-diagram
 a: Actor {shape: `+tt.shape+`; `+tt.members+`}
 a -> b
 a.repeat: {shape: actor}
 a.note: Hello {shape: page}
 a.event: Retry {shape: diamond}
`)
			a := sequenceObject(t, g, "a")
			require.Len(t, a.ChildrenArray, 3)
			require.True(t, sequenceObject(t, g, "a.repeat").IsSequenceDiagramActorRepeat())
			require.True(t, sequenceObject(t, g, "a.note").IsSequenceDiagramNote())
			require.True(t, sequenceObject(t, g, "a.event").IsSequenceDiagramEvent())
			if tt.shape == "sql-table" {
				require.Len(t, a.SQLTable.Columns, 1)
				require.Equal(t, "id", a.SQLTable.Columns[0].Name.Label)
			} else {
				require.Len(t, a.Class.Fields, 1)
				require.Len(t, a.Class.Methods, 1)
			}
		})
	}
}

func TestSequenceV2BranchedGlob(t *testing.T) {
	g := compileSequence(t, `shape: sequence-diagram
*: {&shape: edge-group; &shape.branched: false; shape.branched: true}
decision: {shape: edge-group; yes: {a -> b: Done}}
branched: ordinary actor`)
	require.True(t, sequenceObject(t, g, "decision.yes").IsSequenceDiagramBranch())
	require.True(t, sequenceObject(t, g, "branched").IsSequenceDiagramActor())
	require.Equal(t, "a", g.Edges[0].Src.AbsID())
	require.Equal(t, "b", g.Edges[0].Dst.AbsID())
}

func TestSequenceV2SpreadActorPrecedence(t *testing.T) {
	t.Parallel()
	for _, root := range []struct{ declarations, label, fill string }{
		{"a: Local {style.fill: red}\n...${update}", "Grouped", "blue"},
		{"...${update}\na: Local {style.fill: red}", "Local", "red"},
	} {
		g := compileSequence(t, "shape: sequence-diagram\n"+`vars: {update: {g: {shape: edge-group; a: Grouped {style.fill: blue}; a -> b}}}
`+root.declarations)
		a := sequenceObject(t, g, "a")
		require.Equal(t, root.label, a.Label.Value)
		require.Equal(t, root.fill, a.Style.Fill.Value)
		require.Equal(t, root.label, a.Label.MapKey.Primary.Unbox().ScalarString())
	}
}

func TestSequenceV2MaterializedFrameMembership(t *testing.T) {
	t.Parallel()
	for _, frame := range []string{"@frame", "${frame}"} {
		t.Run(frame, func(t *testing.T) {
			const body = `shape: edge-group {branched: true}
ready: {a.note: Need input {shape: page}; a: {work -> _.b: Ask}}`
			src := "shape: sequence-diagram\nvars: {frame: {" + body + "}}\na\nop: " + frame
			g, _, err := d2compiler.Compile("root.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: fstest.MapFS{
				"frame.d2": &fstest.MapFile{Data: []byte(body)},
			}})
			require.NoError(t, err)
			branch := sequenceObject(t, g, "op.ready")
			require.True(t, sequenceObject(t, g, "a.note").ContainedBy(branch))
			require.Len(t, g.Edges, 1)
			require.True(t, g.Edges[0].ContainedBy(branch))
		})
	}
}

func TestNestedSequenceActorError(t *testing.T) {
	t.Parallel()
	src := "shape: sequence-diagram\nremote -> outer\ninner: {shape: sequence-diagram; group: {a -> b}}"
	_, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(src), nil)
	require.ErrorContains(t, err, "sequence.d2:3:1: actors in sequence diagrams cannot themselves be sequence diagrams: inner")
}

func TestSequenceV2InheritedBranchOptions(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `classes: {
  frame: {shape: edge-group}
  split: {shape.branched: true}
  colored: {style.fill: blue}
  ordinary: {shape.branched: false}
}
shape: sequence-diagram
branchedFrame: {class: [frame; colored; split]; yes: {a -> b}}
plainFrame: {class: [frame; split; ordinary]; c -> d}
`)
	require.True(t, sequenceObject(t, g, "branchedFrame.yes").IsSequenceDiagramBranch())
	require.False(t, sequenceObject(t, g, "plainFrame").Sequence.Branched)
	require.True(t, sequenceObject(t, g, "c").IsSequenceDiagramActor())
}

func TestCaptionFillNullInReusableStyles(t *testing.T) {
	ordinary := compileSequence(t, `vars: {label: {style.fill: null}}
app: {style.fill: red; ...${label}}`)
	require.Nil(t, sequenceObject(t, ordinary, "app").Style.Fill)

	// The same variable can clear an ordinary actor fill and an inherited
	// frame caption. Its name or its position in vars cannot choose which.
	g := compileSequence(t, `vars: {label: {style.fill: null}}
shape: sequence-diagram
classes: {tinted: {label.style.fill: green}}
a: {style.fill: red; ...${label}}
frame: {shape: edge-group; class: tinted; label: {...${label}}; a -> b}`)
	require.Nil(t, sequenceObject(t, g, "a").Style.Fill)
	require.Nil(t, sequenceObject(t, g, "frame").LabelFill)
}

func TestSequenceGroupedNulls(t *testing.T) {
	t.Parallel()
	const start = `shape: sequence-diagram {numbered: true}
a
frame: {shape: edge-group; a.n: Canceled {shape: page}; a.style.fill: red; a -> b: Old}
`
	for _, input := range []struct {
		edit string
		fs   fstest.MapFS
	}{
		{"a.n: null\na.style.fill: null", nil},
		{"clear: {shape: edge-group; a.n: null; a.style.fill: null}", nil},
		{"vars: {clean: {a.n: null; a.style.fill: null}}\n...${clean}", nil},
		{"...@clean", fstest.MapFS{"clean.d2": {Data: []byte("a.n: null\na.style.fill: null")}}},
	} {
		g, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(start+input.edit), &d2compiler.CompileOptions{FS: input.fs})
		require.NoError(t, err)
		_, found := g.Root.HasChild([]string{"a", "n"})
		require.False(t, found)
		require.Nil(t, sequenceObject(t, g, "a").Style.Fill)
		require.Len(t, g.Edges, 1)
	}

	g := compileSequence(t, start+`steps: {replace: {
  a: null
  restored: {shape: edge-group; a -> b: New}
  a.n: Restored {shape: page}
}}`)
	require.Equal(t, "Canceled", sequenceObject(t, g, "a.n").Label.Value)
	require.Equal(t, "Old", g.Edges[0].Label.Value)
	require.Equal(t, 1, g.Edges[0].SequenceNumber)
	step := g.Steps[0]
	require.Equal(t, "Restored", sequenceObject(t, step, "a.n").Label.Value)
	require.Nil(t, sequenceObject(t, step, "a").Style.Fill)
	require.Len(t, step.Edges, 1)
	require.Equal(t, "New", step.Edges[0].Label.Value)
	require.Equal(t, 1, step.Edges[0].SequenceNumber)
}

func TestSequenceDeletionInCachedNestedImports(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"clean.d2":  {Data: []byte("a.note: null")},
		"bundle.d2": {Data: []byte("...@clean")},
	}
	const input = `shape: sequence-diagram
before: {shape: edge-group; a.note: First {shape: page}; a -> b}
...@bundle
after: {shape: edge-group; a.note: Second {shape: page}; b -> a}
`
	for _, repeat := range []bool{false, true} {
		source := input
		if repeat {
			source += "...@bundle"
		}
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
		require.NoError(t, err)
		note, found := g.Root.HasChild([]string{"a", "note"})
		require.Equal(t, !repeat, found)
		if found {
			require.Equal(t, "Second", note.Label.Value)
		}
	}
}

func TestSequenceNestedFrameDeletionKeepsActor(t *testing.T) {
	t.Parallel()
	for _, decl := range []string{"shape: edge-group", "class: frame"} {
		src := "shape: sequence-diagram\nclasses: {frame: {shape: edge-group}}\n" +
			"a: Actor {shape: diamond}\ng: {shape: edge-group; a: {" + decl + "; x -> y}; a: null}\na -> b"
		g := compileSequence(t, src)
		require.Equal(t, "Actor", sequenceObject(t, g, "a").Label.Value)
		require.Equal(t, "diamond", sequenceObject(t, g, "a").Shape.Value)
		require.Len(t, g.Edges, 1)
	}
}

func TestSequenceSharedNoteImport(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"hold.d2": {Data: []byte(`shape: edge-group
shop.expiry: Hold {shape: page}
bank.expiry: {shape: page}
ledger.expiry: {class: receipt}`)},
	}
	g, _, err := d2compiler.Compile("root.d2", strings.NewReader(`shape: sequence-diagram
classes.receipt: {shape: page; label: Receipt}
shop; bank; ledger
hold: @hold
shop -> ledger: Save
shop.expiry.style.stroke: green`), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var restored d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &restored))
	require.False(t, sequenceObject(t, &restored, "shop.expiry").SequenceNoteContinuation)
	require.True(t, sequenceObject(t, &restored, "bank.expiry").SequenceNoteContinuation)
	require.False(t, sequenceObject(t, &restored, "ledger.expiry").SequenceNoteContinuation)
}

func TestSequenceRemovedMessageSpans(t *testing.T) {
	t.Parallel()
	const base = "shape: sequence-diagram\nQueue; Worker\n"
	const removed = "Queue -> Worker.job: Run\n(Queue -> Worker.job)[0]: null\n"
	for _, body := range []string{
		removed,
		strings.Replace(removed, "null", "suspend", 1),
		"Queue.send -> Worker.job.retry\n(Queue.send -> Worker.job.retry)[0]: null\n",
		"Queue -> Worker.create\n(Queue -> Worker.create)[0]: null\n",
		"Queue -> Worker.delete\n(Queue -> Worker.delete)[0]: suspend\n",
	} {
		g := compileSequence(t, base+body+"Queue -> Worker: Refresh")
		require.Len(t, g.Objects, 2, body)
		for _, actor := range g.Objects {
			require.Empty(t, actor.Children, body)
			require.Empty(t, actor.ChildrenArray, body)
		}
		require.Len(t, g.Edges, 1)
		require.Equal(t, 1, g.Edges[0].SequenceNumber)
	}
	for _, keep := range []string{
		"Worker.job",
		"Worker.job: Batch",
		"Worker.job.style.fill: red",
		"Worker.job.status: Running {shape: diamond}",
		"Worker.job -> Queue: Done",
		"Worker.job.retry -> Queue: Done",
		"work: {shape: edge-group; Queue -> Worker.job: Retry}",
	} {
		g := compileSequence(t, base+removed+keep)
		span := sequenceObject(t, g, "Worker.job")
		require.True(t, span.IsSequenceDiagramSpan(), keep)
		require.Contains(t, span.Parent.ChildrenArray, span)
	}

	g := compileSequence(t, base+`Queue -> Worker.job.retry
Queue -> Worker.job.finish
(Queue -> Worker.job.retry)[0]: null`)
	job := sequenceObject(t, g, "Worker.job")
	require.Len(t, job.ChildrenArray, 1)
	require.Same(t, sequenceObject(t, g, "Worker.job.finish"), job.ChildrenArray[0])
	require.Same(t, g.Edges[0].Dst, job.ChildrenArray[0])

	// An implicit activation left after deletion would fail lifetime validation.
	compileSequence(t, base+"Queue -> Worker.delete: Stop\n"+removed)
	g = compileSequence(t, base+`work: {shape: edge-group; Queue -> Worker.job: Run}
scenarios: {skip: {work.(Queue -> Worker.job)[0]: null}}
`)
	require.NotNil(t, sequenceObject(t, g, "Worker.job"))
	require.Empty(t, sequenceObject(t, g.Scenarios[0], "Worker").ChildrenArray)
	g = compileSequence(t, "other: {"+removed+"}\nseq: {"+base+removed+"}")
	require.NotNil(t, sequenceObject(t, g, "other.Worker.job"))
	require.Empty(t, sequenceObject(t, g, "seq.Worker").ChildrenArray)
}
