package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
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

func TestSequenceSharedNoteActions(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Gateway; Shop; Bank
Gateway.hold: Expires at noon {shape: page; link: https://example.org/confirm; tooltip: Pay now}
Shop.hold: {shape: page}
Bank.hold: {shape: page}
scenarios: {
  direct: {Gateway: suspend}
  edit: {Gateway: suspend; Shop.hold.link: https://example.org/retry; Shop.hold.tooltip: Try again}
  clear: {Gateway: suspend; Shop.hold: {link: null; tooltip: null}}
  clearOne: {Gateway: suspend; Shop.hold.tooltip: null}
  restore: {Gateway: suspend; Shop.hold.link: null; Shop.hold.link: https://example.org/retry}
}
steps: {
  first: {Gateway: suspend}
  second: {Shop.hold.link: null; Shop.hold.tooltip: Expired}
  last: {Shop: suspend}
  again: {Gateway: unsuspend}
}`)
	owner := sequenceObject(t, g, "Gateway.hold")
	require.Equal(t, "https://example.org/confirm", owner.Link.Value)
	require.Equal(t, "Pay now", owner.Tooltip.Value)
	for _, b := range []*d2graph.Graph{g.Scenarios[0], g.Steps[0]} {
		page := sequenceObject(t, b, "Shop.hold")
		require.Equal(t, owner.Link, page.Link)
		require.Equal(t, owner.Tooltip, page.Tooltip)
		require.NotSame(t, owner.Link, page.Link)
		require.NotSame(t, owner.Tooltip, page.Tooltip)
		next := sequenceObject(t, b, "Bank.hold")
		require.True(t, next.SequenceNoteContinuation)
		require.Nil(t, next.Link)
		require.Nil(t, next.Tooltip)
	}
	edit := sequenceObject(t, g.Scenarios[1], "Shop.hold")
	require.Equal(t, "https://example.org/retry", edit.Link.Value)
	require.Equal(t, "Try again", edit.Tooltip.Value)
	clear := sequenceObject(t, g.Scenarios[2], "Shop.hold")
	require.Nil(t, clear.Link)
	require.Nil(t, clear.Tooltip)
	clearOne := sequenceObject(t, g.Scenarios[3], "Shop.hold")
	require.Equal(t, owner.Link, clearOne.Link)
	require.Nil(t, clearOne.Tooltip)
	require.Equal(t, "https://example.org/retry", sequenceObject(t, g.Scenarios[4], "Shop.hold").Link.Value)
	remaining := sequenceObject(t, g.Steps[2], "Bank.hold")
	require.Nil(t, remaining.Link)
	require.Equal(t, "Expired", remaining.Tooltip.Value)
	require.True(t, sequenceObject(t, g.Steps[3], "Bank.hold").SequenceNoteContinuation)
	require.Equal(t, owner.Link, sequenceObject(t, g.Steps[3], "Gateway.hold").Link)
}

func TestSequenceSharedNoteLinkValidation(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"tooltip", "label"} {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(`shape: sequence-diagram
a; b
a.n: Deadline {shape: page; link: https://example.org}
b.n: {shape: page}
scenarios: {direct: {a: suspend; b.n.`+field+`: https://different.org}}`), nil)
		require.ErrorContains(t, err, "cannot be set to URL when link is also set", field)
	}
}

func TestSequenceSharedNoteTooltipBreaks(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
a; b
a.n: Deadline {shape: page; tooltip: "foo\nbar"}
b.n: {shape: page}
scenarios: {direct: {a: suspend; b.n.tooltip.near: top-left}}`)
	require.Equal(t, "foo\nbar", sequenceObject(t, g, "a.n").Tooltip.Value)
	note := sequenceObject(t, g.Scenarios[0], "b.n")
	require.Equal(t, "top-left", note.TooltipPosition.Value)
	require.Equal(t, "foo  \nbar", note.Tooltip.Value)
}

func TestSequenceSharedNoteBoardLink(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
a; b
a.n: Deadline {shape: page; link: root.scenarios.direct; tooltip.near: top-left}
b.n: {shape: page}
scenarios: {
  direct: {a: suspend}
  other: {a: null}
}`)
	owner := sequenceObject(t, g, "a.n")
	require.Equal(t, "root.scenarios.direct", owner.Link.Value)
	// Links targeting the current board are suppressed during resolution.
	require.Nil(t, sequenceObject(t, g.Scenarios[0], "b.n").Link)
	other := sequenceObject(t, g.Scenarios[1], "b.n")
	require.Equal(t, owner.Link, other.Link)
	require.Equal(t, "top-left", other.TooltipPosition.Value)
}

func TestSequenceSharedNoteRemovePage(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"null", "suspend"} {
		g := compileSequence(t, `shape: sequence-diagram
Client; Shop; Bank
Client -> Shop: Pay
Client.hold: Expires at noon {
  shape: page
  link: https://example.org/hold
  tooltip: Read terms
  style.fill: "#fff8cf"
}
Shop.hold: {shape: page}
Bank.hold: {shape: page}
Shop -> Bank: Reserve
scenarios: {
  hide: {Client.hold: `+action+`; Shop.hold.style.stroke: red}
  replace: {Client.hold: `+action+`; Shop.hold: null; Bank.hold: null; Shop.hold: {shape: page}}
}
steps: {
  first: {Client.hold: `+action+`}
  next: {Shop.hold: suspend}
}`)
		for _, board := range []*d2graph.Graph{g.Scenarios[0], g.Steps[0], g.Steps[1]} {
			sequenceObject(t, board, "Client")
			path := "Shop.hold"
			if board == g.Steps[1] {
				path = "Bank.hold"
			} else {
				require.True(t, sequenceObject(t, board, "Bank.hold").SequenceNoteContinuation)
			}
			page := sequenceObject(t, board, path)
			require.False(t, page.SequenceNoteContinuation)
			require.Equal(t, "Expires at noon", page.Label.Value)
			require.Equal(t, "#fff8cf", page.Style.Fill.Value)
			require.Equal(t, "https://example.org/hold", page.Link.Value)
			require.Equal(t, "Read terms", page.Tooltip.Value)
		}
		require.Equal(t, "red", sequenceObject(t, g.Scenarios[0], "Shop.hold").Style.Stroke.Value)
		fresh := sequenceObject(t, g.Scenarios[1], "Shop.hold")
		require.Equal(t, "hold", fresh.Label.Value)
		require.Nil(t, fresh.Link)
	}
}

func TestSequenceSharedNoteRestorePage(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Client; Shop; Bank
Client.hold: Noon {shape: page; style.fill: green}
Shop.hold: {shape: page}
Bank.hold: {shape: page}
steps: {
  hide: {Client.hold: suspend; Shop.hold.style.fill: blue}
  again: {Client.hold: unsuspend}
}`)
	require.Equal(t, "blue", sequenceObject(t, g.Steps[0], "Shop.hold").Style.Fill.Value)
	require.Equal(t, "green", sequenceObject(t, g.Steps[1], "Client.hold").Style.Fill.Value)
	for _, path := range []string{"Shop.hold", "Bank.hold"} {
		require.True(t, sequenceObject(t, g.Steps[1], path).SequenceNoteContinuation)
	}
}

func TestSequenceSharedNoteIcon(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Shop; Bank; Ledger
Shop.hold: Expires at noon {
	shape: page
	icon: ./warning.svg {near: center-left; style.border-radius: 3}
}
Bank.hold: {shape: page}
Ledger.hold: {shape: page}
scenarios: {
	direct: {Shop: suspend}
	omit: {Shop.hold: null; Bank.hold.icon: null}
	change: {Shop: suspend; Bank.hold.icon: ./info.svg}
}`)
	owner := sequenceObject(t, g, "Shop.hold")
	page := sequenceObject(t, g.Scenarios[0], "Bank.hold")
	require.NotNil(t, page.Icon)
	require.Equal(t, owner.Icon, page.Icon)
	require.NotSame(t, owner.Icon, page.Icon)
	require.Equal(t, "center-left", page.Attributes.IconPosition.Value)
	require.Equal(t, "3", page.IconStyle.BorderRadius.Value)
	require.True(t, sequenceObject(t, g.Scenarios[0], "Ledger.hold").SequenceNoteContinuation)
	require.Nil(t, sequenceObject(t, g.Scenarios[1], "Bank.hold").Icon)
	require.Equal(t, "./info.svg", sequenceObject(t, g.Scenarios[2], "Bank.hold").Icon.String())
}
