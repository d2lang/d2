package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
)

func TestSequenceInheritSharedNote(t *testing.T) {
	t.Parallel()
	const src = `shape: sequence-diagram
Client; Gateway; Bank; Ledger
Client -> Bank: Reserve
Gateway.hold: Expires at noon {shape: page; style: {fill: "#FFF3C1"; font-color: "#453717"}}
Bank.hold: {shape: page}
Ledger.hold: {shape: page}
Bank -> Ledger: Release
scenarios: {
  direct: {Gateway: suspend}
  short: {Gateway: null; Bank: null}
  edit: {Gateway: suspend; Bank.hold.style.stroke: blue}
  rename: {Gateway: suspend; Bank.hold: Next week}
  omit: {Gateway: suspend; Bank.hold: null; Ledger.hold: null}
  reset: {Gateway: suspend; Bank.hold: null; Ledger.hold: null; Bank.hold: {shape: page}}
  intact: {Gateway: suspend; Gateway: unsuspend}
}`
	g := compileSequence(t, src)
	owner := sequenceObject(t, g, "Gateway.hold")
	check := func(board *d2graph.Graph, path string) *d2graph.Object {
		t.Helper()
		page := sequenceObject(t, board, path)
		require.False(t, page.SequenceNoteContinuation)
		require.Equal(t, owner.Label, page.Label)
		require.Equal(t, owner.Style.Fill, page.Style.Fill)
		require.Equal(t, owner.Style.FontColor, page.Style.FontColor)
		require.NotSame(t, owner.Style.Fill, page.Style.Fill)
		return page
	}
	page := check(g.Scenarios[0], "Bank.hold")
	require.Equal(t, sequenceObject(t, g, "Bank.hold").SequenceOrder, page.SequenceOrder)
	require.True(t, sequenceObject(t, g.Scenarios[0], "Ledger.hold").SequenceNoteContinuation)
	check(g.Scenarios[1], "Ledger.hold")
	require.Equal(t, "blue", check(g.Scenarios[2], "Bank.hold").Style.Stroke.Value)
	renamed := sequenceObject(t, g.Scenarios[3], "Bank.hold")
	require.Equal(t, "Next week", renamed.Label.Value)
	require.Equal(t, owner.Style.Fill, renamed.Style.Fill)
	require.True(t, sequenceObject(t, g.Scenarios[3], "Ledger.hold").SequenceNoteContinuation)
	for _, path := range []string{"Bank.hold", "Ledger.hold"} {
		_, ok := g.Scenarios[4].Root.HasChild(strings.Split(path, "."))
		require.False(t, ok)
		require.True(t, sequenceObject(t, g, path).SequenceNoteContinuation)
		require.True(t, sequenceObject(t, g.Scenarios[6], path).SequenceNoteContinuation)
	}
	require.Equal(t, "hold", sequenceObject(t, g.Scenarios[5], "Bank.hold").Label.Value)
}

func TestSequenceSharedNoteSteps(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
a; b; c; d
frame: {
  shape: edge-group
  a.n: Independent {shape: page}
  b.n: Original {shape: page; style.fill: green}
  c.n: {shape: page}
  d.n: {shape: page}
}
steps:{
  first: {b: suspend; c.n.style.fill: blue}
  second: {c: suspend}
  third: {b: unsuspend}
}`)
	first := sequenceObject(t, g.Steps[0], "c.n")
	require.Equal(t, "Original", first.Label.Value)
	require.False(t, first.SequenceNoteContinuation)
	require.Equal(t, "blue", first.Style.Fill.Value)
	require.True(t, sequenceObject(t, g.Steps[0], "d.n").SequenceNoteContinuation)
	second := sequenceObject(t, g.Steps[1], "d.n")
	require.Equal(t, "Original", second.Label.Value)
	require.Equal(t, "blue", second.Style.Fill.Value)
	require.True(t, sequenceObject(t, g.Steps[2], "d.n").SequenceNoteContinuation)
	require.Equal(t, "green", sequenceObject(t, g.Steps[2], "b.n").Style.Fill.Value)
	for _, s := range g.Steps {
		require.Equal(t, "Independent", sequenceObject(t, s, "a.n").Label.Value)
	}
}

func TestSequenceSharedNoteFrameInstances(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"note.d2": {Data: []byte(`shape: edge-group
a.n: Original {shape: page}
b.n: {shape: page}
c.n: {shape: page}`)}}
	g := compileSequenceImports(t, `shape: sequence-diagram
a; b; c
one: @note
two: @note
two.a.n: Updated
scenarios: {test: {a: suspend}}`, files)
	for i, id := range []string{"one", "two"} {
		page := sequenceObject(t, g.Scenarios[0], id+".b.n")
		require.Equal(t, []string{"Original", "Updated"}[i], page.Label.Value)
		require.False(t, page.SequenceNoteContinuation)
		require.True(t, sequenceObject(t, g.Scenarios[0], id+".c.n").SequenceNoteContinuation)
	}
}

func TestSequenceRemoveOnlyCreate(t *testing.T) {
	t.Parallel()
	const base = "shape: sequence-diagram {mirrored: true}\nClient -> API: Upload\n"
	for _, arrow := range []string{"API -> Worker.create", "Worker.create <- API"} {
		for _, action := range []string{"suspend", "null"} {
			g := compileSequence(t, base+arrow+": Start\n("+arrow+")[0]: "+action+"\nAPI -> Client: Saved")
			require.Len(t, g.Objects, 2)
			require.Len(t, g.Root.Children, 2)
			require.Len(t, g.Root.ChildrenArray, 2)
			require.Len(t, g.Edges, 2)
			require.Equal(t, 2, g.Edges[1].SequenceNumber)
			require.NotContains(t, g.Root.Children, "worker")
		}
	}
	for _, keep := range []string{"Worker", "Worker.style.fill: blue", "Worker -> API", "Worker.job -> API", "API -> Worker.job", "Worker.task: Busy {shape: page}"} {
		g := compileSequence(t, base+"API -> Worker.create\n(API -> Worker.create)[0]: null\n"+keep)
		require.NotContains(t, sequenceObject(t, g, "Worker").Children, "create")
	}
	for _, ordinary := range []string{`API -> Worker."create"`, "API -> Worker.Create", "API -> Worker.delete", "API -> Worker.job", "API -> Worker", "Worker.create -> API", "API -- Worker.create", "API <-> Worker.create"} {
		g := compileSequence(t, base+ordinary+"\n("+ordinary+")[0]: suspend")
		require.Empty(t, sequenceObject(t, g, "Worker").Children, ordinary)
	}
}

func TestSequenceRemoveOnlyCreateBoards(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
phase: {shape: edge-group; API -> Worker.create: Start}
scenarios: {
  off: {phase.(API -> Worker.create)[0]: suspend}
  other: {phase.(API -> Worker.create)[0]: null; Worker -> API}
  on: {phase.(API -> Worker.create)[0]: suspend; phase.(API -> Worker.create)[0]: unsuspend}
}`)
	require.Equal(t, "create", sequenceObject(t, g, "Worker.create").SequenceLifetimeEvent())
	require.NotContains(t, g.Scenarios[0].Root.Children, "worker")
	require.Empty(t, sequenceObject(t, g.Scenarios[1], "Worker").Children)
	require.Equal(t, "create", sequenceObject(t, g.Scenarios[2], "Worker.create").SequenceLifetimeEvent())
}
