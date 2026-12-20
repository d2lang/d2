package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2parser"
)

func TestSequenceTimelineDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, want string
		line               int
	}{
		{"unfinished color", "vars.d2-config.theme-overrides: {N1}", "needs a color", 2},
		{"nested color", "vars.d2-config.dark-theme-overrides: {API.link: root}", "needs a color", 2},
		{"reopened frame", "g: {shape: edge-group; a -> b}\na -> c\ng.(a -> b)[0].label: changed\ng: {\n b -> a\n}", "edge-group g must be consecutive", 5},
		{"reopened branch", "g: {shape: edge-group {branched: true}; x: {a -> b}; y: {b -> a}}\ng.x: {a -> c}", "branch g.x must be consecutive", 3},
		{"overlapping messages", "a; b; c; d\nb -> c: first {vertical-gap: 0}\nd -> a: crossing", "overlap on a shared row", 4},
		{"overlap with an earlier row member", "a; b; c; d\na -> b: one {vertical-gap: 0}\nc -> d: two {vertical-gap: 0}\na -> b: three", "overlap on a shared row", 5},
		{"note under a message", "a; b; c\na -> c: crossed {vertical-gap: 0}\nb.n: Inside {shape: page}", "overlap on a shared row", 4},
		{"extension under a message", "a; b; c\nb -> c {vertical-gap: 0}\na.n: Hold {shape: page}\nb.n: {shape: page}", "overlap on a shared row", 5},
		{"message after shared page", "a; b; c\na.n: Hold {shape: page; vertical-gap: 0}\nb.n: {shape: page}\nb -> c", "overlap on a shared row", 5},
		{"extension before creation", "a; b\na.n: Hold {shape: page}\nb.n: {shape: page}\na -> b.create", "actor b is used before creation", 4},
		{"event at a message endpoint", "a; b\na.p: Ping {shape: diamond; vertical-gap: 0}\na -> b", "overlap on a shared row", 4},
		{"local wait at a message endpoint", "a; b\nb -- b: Idle {vertical-gap: 0}\na -> b", "overlap on a shared row", 4},
		{"local wait keeps earlier row members", "a; b; c\na -> b {vertical-gap: 0}\nc -- c: Idle {vertical-gap: 0}\na -> b", "overlap on a shared row", 5},
		{"duplicate events", "a.x: X {shape: page; vertical-gap: 0}\na.y: Y {shape: actor}", "overlap on a shared row", 3},
		{"checkpoint after shared message", "a; b; c\nb -> c: first {vertical-gap: 0}\nphase: {shape: sequence-diagram-checkpoint}", "overlap on a shared row", 4},
		{"shared checkpoint before note", "a; b\nphase: {shape: sequence-diagram-checkpoint; vertical-gap: 0}\nb.n: {shape: page}", "overlap on a shared row", 4},
		{"checkpoint under participant", "a.phase: {shape: sequence-diagram-checkpoint}", "checkpoint must be inside a sequence-diagram, frame, or branch", 2},
		{"marker in place of named branch", "f: {shape: edge-group {branched: true}; phase: {shape: sequence-diagram-checkpoint}}", "a branch cannot have a shape", 2},
		{"checkpoint conflicts with framed actor", "phase: {shape: sequence-diagram-checkpoint}\nf: {shape: edge-group; phase: Phase}", "conflicts with a checkpoint", 3},
		{"checkpoint with near", "phase: {shape: sequence-diagram-checkpoint; near: top-right}", "checkpoint is positioned by its declaration", 2},
		{"checkpoint children", "phase: {shape: sequence-diagram-checkpoint; child}", "checkpoint cannot have children", 2},
		{"message to checkpoint", "phase: {shape: sequence-diagram-checkpoint}\na -> phase", "messages can only connect actors or spans", 3},
		{"frame width", "a; b\nf: {shape: edge-group; width: 300; a -> b}", "edge-group width is determined by its participants", 3},
		{"horizontal time", "direction: right\na -> b", "direction must be down", 2},
		{"negative message height", "a -> b: Approve {height: -1}", "height must be a non-negative integer", 2},
		{"flat collision after turn", "a -> b {height: 24; vertical-gap: 0}\nb -> a {vertical-gap: 0}\na -> b", "overlap on a shared row", 4},
		{"wrong direction at flat turnaround", "a -> b {height: 24; vertical-gap: 0}\nb <- a", "overlap on a shared row", 3},
		{"different activation at flat turnaround", "a -> b.one {height: 24; vertical-gap: 0}\nb.two -> a", "overlap on a shared row", 3},
		{"missing arrival at flat turnaround", "a -> b {height: 24; vertical-gap: 0; target-arrowhead.shape: cross; width: 60}\nb -> a", "overlap on a shared row", 3},
		{"wait at flat turnaround", "a -> b {height: 24; vertical-gap: 0}\nb -- a", "overlap on a shared row", 3},
		{"same origin for a lost and delivered message", "a; b; c\na -> c {width: 40; target-arrowhead.shape: cross; vertical-gap: 0}\na -> b", "overlap on a shared row", 4},
		{"same origin for two lost messages", "a; b; c\na -> c {width: 40; target-arrowhead.shape: cross; vertical-gap: 0}\na -> b {width: 50; target-arrowhead.shape: cross}", "overlap on a shared row", 4},
		{"wire through lost origin", "a; b; c\na -> c {vertical-gap: 0}\nb -> c {width: 40; target-arrowhead.shape: cross}", "overlap on a shared row", 4},
		{"flat request at slant departure", "a -> b {vertical-gap: 0}\nb -> a {height: 40}", "overlap on a shared row", 3},
		{"wrong direction at slant arrival", "a -> b {height: 24; vertical-gap: 0}\nb <- a {height: 40}", "overlap on a shared row", 3},
		{"different activation at slant arrival", "a -> b.one {height: 24; vertical-gap: 0}\nb.two -> a {height: 40}", "overlap on a shared row", 3},
		{"missing arrival", "a -> b {height: 24; vertical-gap: 0; target-arrowhead.shape: cross; width: 60}\nb -> a {height: 40}", "overlap on a shared row", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := d2compiler.Compile("review.d2", strings.NewReader("shape: sequence-diagram\n"+tc.source), nil)
			var parseErr *d2parser.ParseError
			require.ErrorAs(t, err, &parseErr)
			require.Len(t, parseErr.Errors, 1)
			d := parseErr.Errors[0]
			require.Contains(t, d.Message, tc.want)
			require.Equal(t, "review.d2", d.Range.Path)
			require.Equal(t, tc.line, d.Range.Start.Line+1)
		})
	}
	for _, src := range []string{
		"a; b; c\na -> c {width: 90; target-arrowhead.shape: cross; vertical-gap: 0}\nb -> c",
		"a; b; c\nb -> c {vertical-gap: 0}\nc <- a {width: 90; source-arrowhead.shape: cross}",
		"a -> b: Ask {height: 24; vertical-gap: 0}\nb -> a: Reply",
		"a -> b {height: 24; vertical-gap: 0}\nb -> a {height: 40; vertical-gap: 0}\na -> b",
		"b <- a {height: 24; vertical-gap: 0}\na <- b",
		"a -> b.run {height: 24; vertical-gap: 0}\nb.run -> a",
		"a; b; c; d\na -> b {vertical-gap: 0}; c -> d",
		"a; b; c\na -> b {vertical-gap: 0}; b -> c",
		"a; b; c\na -- a: Idle {vertical-gap: 0}; b -> c",
		"a; b; c; d\na -> b {vertical-gap: 0}; c -> d {height: 64; vertical-gap: 0}; a -> b",
		"f: {shape: edge-group; a -> b {vertical-gap: 0}}; b -> a",
		"f: {shape: edge-group; a -> b}; f: {b -> a}; a -> c; f.(a -> b)[0].label: update",
		"f: {shape: edge-group {branched: true}; yes: {a -> b {vertical-gap: 0}}; no: {a -> b}}",
	} {
		compileSequence(t, "shape: sequence-diagram\n"+src)
	}
}

func TestCheckpointPermissions(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{"shape: sequence-diagram-checkpoint", "checkpoint must be inside a sequence-diagram"},
		{"step: {shape: sequence-diagram-checkpoint}", "checkpoint must be inside a sequence-diagram"},
		{"s: {shape: sequence-diagram; step: {shape: sequence-diagram-checkpoint}}\noutside -> s.step", "external sequence connections must attach to a participant header"},
		{"s: {shape: sequence-diagram; step: {shape: sequence-diagram-checkpoint}}\nother: {shape: sequence-diagram; a}\ns.step -> other.a", "external sequence connections must attach to a participant header"},
		{"s: {shape: sequence-diagram; step: {shape: sequence-diagram-checkpoint}}\noutside.near: s.step", "near keys cannot be set to an object within sequence diagrams"},
	} {
		_, _, err := d2compiler.Compile("review.d2", strings.NewReader(tc.source), nil)
		require.ErrorContains(t, err, tc.diagnostic)
	}
}

func TestSequenceUnlabeledTimelineItemWithChildren(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"page", "actor", "diamond"} {
		_, _, err := d2compiler.Compile("source.d2", strings.NewReader("shape: sequence-diagram\na.n.shape: "+shape+"\na.n.x"), nil)
		require.ErrorContains(t, err, "source.d2:2:1: sequence diagram notes, events, and repeated actors cannot have children")
	}
}

func TestSequenceLegacyLabelMaps(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"x: {label: hello; label.style.fill: red}",
		"x.label.style.font-color: red",
		"a -> b: {label.style.fill: null}",
		"seq: {shape: sequence-diagram; a -> b}\na.label.style.fill: red",
	} {
		compileSequence(t, source)
	}
}

func TestOrdinaryEdgeShapeMaps(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"a -> b: {shape: circle {x: y}}",
		"a -> b: {source-arrowhead.shape: diamond {x: y}}",
		"a -> b: {target-arrowhead.shape: diamond {mirrored: true}}",
	} {
		_, _, err := d2compiler.Compile("source.d2", strings.NewReader(source), nil)
		require.ErrorContains(t, err, "reserved field shape does not accept composite")
	}
}

func TestOrdinaryDottedShapeOptionPosition(t *testing.T) {
	_, _, err := d2compiler.Compile("old.d2", strings.NewReader("x.shape.foo: bar"), nil)
	require.EqualError(t, err, `old.d2:1:3: "shape" must be the last part of the key`)
}

func TestSequenceStructuredParticipantInFrame(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"class", "sql-table"} {
		actor := "db: {shape: " + shape + "; id: int}"
		for _, src := range []string{
			actor + "\nf: {shape: edge-group; app -> db.id; db.id -> app}",
			"f: {shape: edge-group; app -> db.id; db.id -> app}\n" + actor,
			"f: {shape: edge-group; app -> db.id; db.id -> app; " + actor + "}",
		} {
			g := compileSequence(t, "shape: sequence-diagram\n"+src)
			db := sequenceObject(t, g, "db")
			require.Empty(t, db.ChildrenArray)
			require.Same(t, db, g.Edges[0].Dst)
			require.Same(t, db, g.Edges[1].Src)
			if shape == "sql-table" {
				require.NotNil(t, g.Edges[0].DstTableColumnIndex)
				require.Equal(t, 0, *g.Edges[0].DstTableColumnIndex)
				require.NotNil(t, g.Edges[1].SrcTableColumnIndex)
				require.Equal(t, 0, *g.Edges[1].SrcTableColumnIndex)
			}
		}
	}
}

func TestSequenceParentRelativeMessagesInBranches(t *testing.T) {
	t.Parallel()
	const frame = "shape: edge-group {branched: true}\nyes: {_.a -> _.b: Yes}\nno: {b -> a: No}"
	for _, src := range []string{
		"alt: {" + frame + "}",
		"alt.shape: edge-group {branched: true}; alt.yes.(_.a -> _.b): Yes; alt.no.(b -> a): No",
		"alt: @frame",
		"vars: {frame: {" + frame + "}}\nalt: ${frame}",
	} {
		g, _, err := d2compiler.Compile("review.d2", strings.NewReader("shape: sequence-diagram\n"+src), &d2compiler.CompileOptions{FS: fstest.MapFS{
			"frame.d2": &fstest.MapFile{Data: []byte(frame)},
		}})
		require.NoError(t, err, src)
		require.Len(t, g.Edges, 2)
		require.Len(t, sequenceObject(t, g, "alt").ChildrenArray, 2)
		for _, e := range g.Edges {
			if e.Label.Value == "Yes" {
				require.Same(t, sequenceObject(t, g, "a"), e.Src)
				require.Same(t, sequenceObject(t, g, "b"), e.Dst)
				require.Same(t, sequenceObject(t, g, "alt.yes"), e.GetGroup())
			}
		}
	}
}

func TestSequenceCrossBoundaryDiagnostic(t *testing.T) {
	t.Parallel()
	const diagram = `seq: {shape: sequence-diagram; a.work; a.note.shape: page; a.event.shape: diamond; a.again.shape: actor; team.shape: actor-group; frame: {shape: edge-group {branched: true}; yes: {a -> b}}}`
	for _, endpoint := range []string{"a.work", "a.note", "a.event", "a.again", "team", "frame", "frame.yes"} {
		for _, edge := range []string{"seq." + endpoint + " -> outside", "outside -> seq." + endpoint} {
			_, _, err := d2compiler.Compile("example.d2", strings.NewReader(diagram+"\n"+edge), nil)
			require.EqualError(t, err, "example.d2:2:1: external sequence connections must attach to a participant header; seq."+endpoint+" is not a participant")
		}
	}
}
