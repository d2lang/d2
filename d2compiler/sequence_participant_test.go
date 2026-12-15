package d2compiler_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
)

func TestSequenceSuspendParticipant(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
App; Disk; Cloud
App -> Cloud: Connect
write: Save {
  shape: edge-group
  App -> Disk: Write
  App -> Cloud: Backup
  Cloud -> App: Synced
}
Disk -> App: Saved
scenarios: {
  offline: {Cloud: suspend}
  online: {Cloud: suspend; Cloud: unsuspend}
  local: {write.Cloud: suspend}
}`)
	for _, board := range []*d2graph.Graph{g, g.Scenarios[1]} {
		require.Len(t, board.Edges, 5)
		sequenceObject(t, board, "Cloud")
	}
	offline := g.Scenarios[0]
	_, ok := offline.Root.HasChild([]string{"Cloud"})
	require.False(t, ok)
	require.Len(t, offline.Edges, 2)
	for i, label := range []string{"Write", "Saved"} {
		require.Equal(t, label, offline.Edges[i].Label.Value)
		require.Equal(t, i+1, offline.Edges[i].SequenceNumber)
	}
	local := g.Scenarios[2]
	require.Len(t, local.Edges, 3)
	sequenceObject(t, local, "Cloud")
}

func TestSequenceSuspendNestedParticipant(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"job.d2": {Data: []byte(`shape: edge-group
App -> Service.Cloud.op: Backup
Service.Cloud.op -> App: Done
App -> Service.Disk: Save`)}}
	g := compileSequenceImports(t, `classes: {
  seq: {shape: sequence-diagram}
  team: {shape: actor-group}
}
class: seq
Service: {class: team; Cloud; Disk}
save: {shape: edge-group {branched: true}
  yes: {job: @job}
  no: {Service.Cloud -> App: Skip; App -> Service.Disk: Write}
}
steps: {
  local: {Service.Cloud: suspend}
  all: {Service.Cloud: unsuspend}
}`, files)
	require.Len(t, g.Edges, 5)
	require.Len(t, g.Steps[1].Edges, 5)
	local := g.Steps[0]
	require.Len(t, local.Edges, 2)
	require.Equal(t, "Save", local.Edges[0].Label.Value)
	require.Equal(t, "Write", local.Edges[1].Label.Value)
	_, ok := local.Root.HasChild([]string{"Service", "Cloud"})
	require.False(t, ok)
}

func TestSequenceSuspendFrameOnlyActor(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
f: {shape: edge-group; a -> b; a -> c}
scenarios: {offline: {b: suspend}}`)
	require.Len(t, g.Scenarios[0].Edges, 1)
	require.Equal(t, "c", g.Scenarios[0].Edges[0].Dst.AbsID())
}

func TestSequenceRecursiveReplyStyles(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
App; API
(** -> App)[*].style.stroke-dash: 4
App -> API.work: Request
API.work -> App: Cached
refresh: Refresh {
  shape: edge-group
  App -> API.fetch: Retry
  API.fetch -> App: Updated
  App <- API.fetch: New {style.stroke-dash: 8}
  API.next -> App: Next
  (API.next -> App)[0].style.stroke-dash: null
}
`)
	require.Len(t, g.Edges, 6)
	for _, e := range g.Edges {
		switch e.Label.Value {
		case "Request", "Retry", "Next":
			require.Nil(t, e.Style.StrokeDash)
		case "New":
			require.Equal(t, "8", e.Style.StrokeDash.Value)
		default:
			require.NotNil(t, e.Style.StrokeDash, e.Label.Value)
			require.Equal(t, "4", e.Style.StrokeDash.Value)
		}
	}
}

func TestSequenceRecursiveReplyPaths(t *testing.T) {
	t.Parallel()
	g := compileSequenceImports(t, `shape: sequence-diagram
App
Provider: {shape: actor-group; API}
(Provider.** -> App)[*].style.stroke: green
(App <- **.send)[*].style.stroke-dash: 3
outcome: {
  shape: edge-group {branched: true}
  ok: {fetch: @fetch}
  retry: {App <- Provider.API.reply.send: Retry}
  fail: {App <- API.reply: Failed}
}
scenarios: {next: {Provider.API.reply.send -> App: End}}`,
		fstest.MapFS{"fetch.d2": {Data: []byte(`shape: edge-group
Provider.API.reply.send -> App: Ready
Provider.API -> App: ID
App -> Provider.API: OK`)}})
	for _, board := range []*d2graph.Graph{g, g.Scenarios[0]} {
		for _, e := range board.Edges {
			switch e.Label.Value {
			case "Failed", "OK":
				require.Nil(t, e.Style.Stroke, e.Label.Value)
				require.Nil(t, e.Style.StrokeDash, e.Label.Value)
			case "ID":
				require.NotNil(t, e.Style.Stroke, e.Label.Value)
				require.Equal(t, "green", e.Style.Stroke.Value)
				require.Nil(t, e.Style.StrokeDash)
			default:
				require.NotNil(t, e.Style.Stroke, e.Label.Value)
				require.Equal(t, "green", e.Style.Stroke.Value)
				require.NotNil(t, e.Style.StrokeDash, e.Label.Value)
				require.Equal(t, "3", e.Style.StrokeDash.Value)
			}
		}
	}
}

func TestSequenceRecursiveReplyScope(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
root: {
 shape: edge-group
 (** -> App)[*].style.stroke: orange
 Seller.run -> App: First
}
sibling: {
 shape: edge-group
 Seller.run -> App: Second
}
Seller.run -> App: Third`)
	for _, e := range g.Edges {
		if e.Label.Value == "First" {
			require.NotNil(t, e.Style.Stroke)
			require.Equal(t, "orange", e.Style.Stroke.Value)
		} else {
			require.Nil(t, e.Style.Stroke)
		}
	}
}

func TestSequenceSuspendParticipantScopes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ label, source string }{
		{"parent reference", `choice: {shape: edge-group {branched: true}
  yes: {_.Cloud.op -> App: Backup}
  no: {Disk -> App: Saved}
}
Cloud: suspend`},
		{"branch with participant name", `choice: {shape: edge-group {branched: true}
  Cloud: {Disk -> App: Saved}
  no: {Cloud -> App: Backup}
}
Cloud: suspend`},
		{"branch deletion", `choice: {shape: edge-group {branched: true}
  Cloud: {Disk -> App: Write}
  no: {Cloud -> App: Saved}
}
choice.Cloud: null`},
		{"activation on shaped actor", `a: {shape: rectangle}
f: {shape: edge-group; a.x -> App: Backup; a -> App: Saved}
a.x: suspend`},
		{"group declared in frame", `g: {shape: edge-group
  service: {shape: actor-group; Cloud; Disk}
  service.Cloud -> App: Backup
  service.Disk -> App: Saved
}
service.Cloud: suspend`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			g := compileSequence(t, "shape: sequence-diagram\n"+tc.source)
			require.Len(t, g.Edges, 1)
			require.Equal(t, "Saved", g.Edges[0].Label.Value)
		})
	}
}

func TestSequenceRecursiveParticipantPaths(t *testing.T) {
	t.Parallel()
	for path, want := range map[string][]string{
		"**.API":     {"direct"},
		"API.**.job": {"activation", "nested"},
		"API.**":     {"activation", "nested"},
		"API.***":    {"activation", "nested"},
		"***.API":    nil,
	} {
		g := compileSequence(t, `shape: sequence-diagram
(`+path+` -> App)[*].style.stroke: green
f: {shape: edge-group
  API -> App: direct
  API.job -> App: activation
  API.outer.job -> App: nested
}`)
		var got []string
		for _, e := range g.Edges {
			if e.Style.Stroke != nil {
				got = append(got, e.Label.Value)
			}
		}
		require.Equal(t, want, got, path)
	}
}

func TestSequenceRecursiveActivationFilter(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
(**.load -> API.**)[*]: {&label: Save; style.stroke: green}
f: {shape: edge-group
 API.job.load -> API.job.store: Save
 API.job.load -> API.job.store: Retry
 API.job -> API.job.store: Save
}`)
	require.Len(t, g.Edges, 3)
	require.NotNil(t, g.Edges[0].Style.Stroke)
	require.Equal(t, "green", g.Edges[0].Style.Stroke.Value)
	require.Nil(t, g.Edges[1].Style.Stroke)
	require.Nil(t, g.Edges[2].Style.Stroke)
}

func TestSequenceRemoveParentRelativeFrame(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Shop; Bank
f: {
  shape: edge-group
  _.Bank.log: Check {shape: page}
  _.Shop -> _.Bank: Pay
}
Bank -> Shop: Done
scenarios: {
  hidden: {f: suspend}
  removed: {f: null}
  restored: {f: suspend; f: unsuspend}
  replaced: {f: null; f: {shape: edge-group; Shop -> Bank: Retry}}
}`)
	for _, board := range []*d2graph.Graph{g, g.Scenarios[2]} {
		require.Len(t, board.Edges, 2)
		require.Same(t, sequenceObject(t, board, "f"), board.Edges[0].GetGroup())
		sequenceObject(t, board, "Bank.log")
	}
	for _, board := range g.Scenarios[:2] {
		require.Len(t, board.Edges, 1)
		require.Equal(t, "Done", board.Edges[0].Label.Value)
		require.Equal(t, 1, board.Edges[0].SequenceNumber)
		require.Len(t, board.Objects, 2)
	}
	replaced := g.Scenarios[3]
	require.Len(t, replaced.Edges, 2)
	rows := d2graph.SequenceTimeline(replaced.Edges, nil, nil, nil)
	require.Equal(t, "Retry", rows[1].Edge.Label.Value)
	require.Len(t, replaced.Objects, 3)
}

func TestSequenceRemoveParentRelativeBranch(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"null", "suspend"} {
		g := compileSequence(t, `shape: sequence-diagram
Shop; Bank
f: {
  shape: edge-group {branched:true; numbered:true}
  yes: {_.Shop -> Bank: First; _._.Bank -> _._.Shop: Second}
  no: {Bank -> Shop: Retry}
}
f.yes: `+action)
		require.Len(t, g.Edges, 1)
		require.Equal(t, "Retry", g.Edges[0].Label.Value)
		require.Equal(t, "1a", g.Edges[0].SequenceOrdinal())
		require.Same(t, sequenceObject(t, g, "f.no"), g.Edges[0].GetGroup())
	}
}

func TestSequenceParentReferencesInImportedFrames(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"sub.d2": {Data: []byte(`shape: edge-group
inner: {shape: edge-group; _.B.log: Check {shape: page}; _.A -> _.B: First}
B -> A: Done`)},
		"result.d2": {Data: []byte(`shape: edge-group {branched:true}
yes: {_.A -> B: First}
no: {B -> A: Retry}`)},
	}
	g := compileSequenceImports(t, `shape: sequence-diagram
one: @sub
two: @sub
one.inner: suspend
f: @result
f.yes: null`, files)
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{sequenceObject(t, g, "two.B.log")}, nil, nil)
	require.Len(t, rows, 5)
	for i, id := range []string{"one", "two.inner", "two.inner", "two", "f.no"} {
		require.Same(t, sequenceObject(t, g, id), rows[i].Frame)
	}
}

func TestSequenceParentReferencesInTemplate(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
vars: {item: {shape: edge-group; inner: {shape: edge-group; _.A -> _.B: First}; B -> A: Last}}
one: ${item}
two: ${item}
one.inner: suspend`)
	rows := d2graph.SequenceTimeline(g.Edges, nil, nil, nil)
	require.Len(t, rows, 3)
	for i, id := range []string{"one", "two.inner", "two"} {
		require.Same(t, sequenceObject(t, g, id), rows[i].Frame)
	}
}

func TestSequenceReferencesEscapingVariables(t *testing.T) {
	t.Parallel()
	const prefix = `shape: sequence-diagram
vars: {act: {shape: edge-group
  _._.a.note: First {shape: page}
  _._.a -> _._.b: Start
}}
`
	for _, use := range []string{
		"",
		`g: {shape: edge-group; f: ${act}}`,
		`g: {shape: edge-group; ...${act}}`,
		`g: {shape: edge-group; f: ${act}}; g.f: suspend`,
		`vars.act: suspend; g: ${act}`,
		`vars.act: null`,
	} {
		t.Run(use, func(t *testing.T) {
			source := prefix + use
			files := fstest.MapFS{"seq.d2": {Data: []byte(source)}}
			for _, g := range []*d2graph.Graph{compileSequence(t, source), compileSequenceImports(t, "...@seq", files)} {
				note := sequenceObject(t, g, "a.note")
				rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{note}, nil, nil)
				require.Len(t, rows, 2)
				require.Same(t, note, rows[0].Object)
				require.Nil(t, rows[0].Frame)
				require.Equal(t, "Start", rows[1].Edge.Label.Value)
				require.Nil(t, rows[1].Frame)
			}
		})
	}
}
