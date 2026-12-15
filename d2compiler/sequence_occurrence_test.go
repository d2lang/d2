package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func compileSequenceImports(t *testing.T, source string, files fstest.MapFS) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("root.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	return g
}

func TestSequenceImportedNoteOccurrences(t *testing.T) {
	t.Parallel()
	const attempt = `shape: edge-group
Shop -> Bank: Charge
Bank.log: Save attempt {shape: page}
Bank -> Shop: Timeout {style.stroke-dash: 3}`
	files := fstest.MapFS{
		"attempt.d2": {Data: []byte(attempt)},
		"library.d2": {Data: []byte("entry: {" + attempt + "}")},
	}
	for _, imp := range []string{"@attempt", "@library.entry", "{...@attempt}"} {
		t.Run(imp, func(t *testing.T) {
			g := compileSequenceImports(t, `shape: sequence-diagram
first: `+imp+`
Shop -- Bank: Backoff
retry: `+imp+`
retry.Bank.log.label: Save retry
retry.Bank.log.style.fill: red
retry.(Bank -> Shop)[0].label: Approved`, files)
			check := func(g *d2graph.Graph) {
				bank := sequenceObject(t, g, "Bank")
				first := sequenceObject(t, g, "first.Bank.log")
				retry := sequenceObject(t, g, "retry.Bank.log")
				require.Len(t, bank.ChildrenArray, 2)
				require.Same(t, bank, first.Parent)
				require.Same(t, bank, retry.Parent)
				require.Equal(t, "log", first.ID)
				require.Equal(t, "log", retry.ID)
				for _, key := range []string{`"first.Bank.log"`, "first.Bank.log"} {
					_, ok := bank.HasChild([]string{key})
					require.False(t, ok)
				}
				require.Equal(t, "first.Bank.log", first.AbsID())
				require.Equal(t, []string{"retry", "Bank", "log"}, retry.AbsIDArray())
				require.Equal(t, "Save attempt", first.Label.Value)
				require.Nil(t, first.Style.Fill)
				require.Equal(t, "Save retry", retry.Label.Value)
				require.Equal(t, "red", retry.Style.Fill.Value)
				_, ok := g.Root.HasChild([]string{"Bank", "log"})
				require.False(t, ok, "ambiguous lookup must not select either occurrence")
				rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{retry, first}, nil, nil)
				require.Len(t, rows, 7)
				require.Same(t, first, rows[1].Object)
				require.Same(t, sequenceObject(t, g, "first"), rows[1].Frame)
				require.Same(t, retry, rows[5].Object)
				require.Same(t, sequenceObject(t, g, "retry"), rows[5].Frame)
				require.Equal(t, "first.(Bank -> Shop)[0]", rows[2].Edge.AbsID())
				require.Equal(t, "Timeout", rows[2].Edge.Label.Value)
				require.Equal(t, "Backoff", rows[3].Edge.Label.Value)
				require.Equal(t, "retry.(Bank -> Shop)[0]", rows[6].Edge.AbsID())
				require.Equal(t, "Approved", rows[6].Edge.Label.Value)
			}
			check(g)
			data, err := d2graph.SerializeGraph(g)
			require.NoError(t, err)
			restored := d2graph.NewGraph()
			require.NoError(t, d2graph.DeserializeGraph(data, restored))
			check(restored)
		})
	}
}

func TestSequenceImportedNestedEvents(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"outer.d2": {Data: []byte("shape: edge-group; inner: @attempt")},
		"attempt.d2": {Data: []byte(`shape: edge-group
team.Bank.shape: cylinder
Shop -> team.Bank.job: Charge
Shop.trace: Save attempt {shape: page}
team.Bank.trace.shape: page
team.Bank.job.result.shape: diamond
team.Bank.job -> Shop: Done`)},
	}
	g := compileSequenceImports(t, `seq: {
  shape: sequence-diagram
  Shop
  team.shape: actor-group
  first: @outer
  retry: @outer
  retry.inner.team.Bank.job.result.label: Retry result
  team.Bank.job -> Shop: Confirm
}`, files)
	bank := sequenceObject(t, g, "seq.team.Bank")
	require.True(t, bank.IsSequenceDiagramActor())
	require.Equal(t, "cylinder", bank.Shape.Value)
	job := sequenceObject(t, g, "seq.team.Bank.job")
	require.Len(t, g.Edges, 5)
	for _, e := range g.Edges {
		require.True(t, e.Src == job || e.Dst == job)
	}
	for _, frame := range []string{"seq.first.inner", "seq.retry.inner"} {
		note := sequenceObject(t, g, frame+".Shop.trace")
		continuation := sequenceObject(t, g, frame+".team.Bank.trace")
		require.False(t, note.SequenceNoteContinuation)
		require.True(t, continuation.SequenceNoteContinuation)
		require.Equal(t, "trace", continuation.IDVal)
		event := sequenceObject(t, g, frame+".team.Bank.job.result")
		require.Same(t, job, event.Parent)
		require.True(t, event.IsSequenceDiagramEvent())
		require.Equal(t, frame+".team.Bank.job.result", event.AbsID())
	}
	require.Equal(t, "result", sequenceObject(t, g, "seq.first.inner.team.Bank.job.result").Label.Value)
	require.Equal(t, "Retry result", sequenceObject(t, g, "seq.retry.inner.team.Bank.job.result").Label.Value)
}

func TestSequenceImportedScopedDelete(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"attempt.d2": {Data: []byte("shape: edge-group; A.log: Imported {shape: page}; A -> B")}}
	g := compileSequenceImports(t, `shape: sequence-diagram
A.log: Original {shape: page}
A."first.A.log": Literal {shape: page}
first: @attempt
retry: @attempt
retry.A.log: null`, files)
	require.Equal(t, "Original", sequenceObject(t, g, "A.log").Label.Value)
	require.Equal(t, "Imported", sequenceObject(t, g, "first.A.log").Label.Value)
	literal, ok := g.Root.HasChild([]string{"A", `"first.A.log"`})
	require.True(t, ok)
	require.Equal(t, "Literal", literal.Label.Value)
	require.Len(t, sequenceObject(t, g, "A").ChildrenArray, 3)
	_, ok = g.Root.HasChild([]string{"retry", "A", "log"})
	require.False(t, ok)
}

func TestSequenceImportedQuotedItemsOnBoards(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"attempt.d2": {Data: []byte(`shape: edge-group
Bank."style": Initial {shape: page}
Bank."trace.id".shape: diamond
Bank -> Shop`)}}
	g := compileSequenceImports(t, `shape: sequence-diagram
first: @attempt
retry: @attempt
scenarios.success: {
  retry.Bank."style".label: Confirmed
  retry.Bank."trace.id": null
}`, files)
	require.Len(t, g.Scenarios, 1)
	for _, board := range []*d2graph.Graph{g, g.Scenarios[0]} {
		for _, frame := range []string{"first", "retry"} {
			o, ok := board.Root.HasChild([]string{frame, "Bank", `"style"`})
			require.True(t, ok)
			require.Equal(t, frame+`.Bank."style"`, o.AbsID())
			modified := board != g && frame == "retry"
			if modified {
				require.Equal(t, "Confirmed", o.Label.Value)
			} else {
				require.Equal(t, "Initial", o.Label.Value)
			}
			_, ok = board.Root.HasChild([]string{frame, "Bank", `"trace.id"`})
			require.Equal(t, !modified, ok)
		}
	}
}

func TestSequenceImportedRepeatedDelete(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"attempt.d2": {Data: []byte("shape: edge-group; Shop -> Bank: Charge; Bank.log: Initial {shape: page}; Bank -> Shop: Timeout")}}
	for _, edit := range []string{"retry.Bank.log: null", "retry.Bank.log: Readded {shape: page}"} {
		g := compileSequenceImports(t, `shape: sequence-diagram
Bank.log: Original {shape: page}
first: @attempt
retry: @attempt
retry.Bank.log: null
`+edit, files)
		original := sequenceObject(t, g, "Bank.log")
		first := sequenceObject(t, g, "first.Bank.log")
		require.Equal(t, "Original", original.Label.Value)
		require.Equal(t, "Initial", first.Label.Value)
		retry, ok := g.Root.HasChild([]string{"retry", "Bank", "log"})
		if strings.HasSuffix(edit, "null") {
			require.False(t, ok)
			continue
		}
		require.True(t, ok)
		require.Equal(t, "Readded", retry.Label.Value)
		rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{original, first, retry}, nil, nil)
		require.Same(t, original, rows[0].Object)
		require.Same(t, retry, rows[len(rows)-1].Object)
		require.Same(t, sequenceObject(t, g, "retry"), rows[len(rows)-1].Frame)
	}
}
