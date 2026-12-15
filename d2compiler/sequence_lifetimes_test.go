package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2parser"
)

func TestSequenceLifetimeEndpoints(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram {numbered: true}
team: {shape: actor-group; Worker}
begin: {
  shape: edge-group
  team.Worker.create <- Queue: Start
}
Queue -> team.Worker.job: Assign work
team.Worker.job -> Queue: Result
Queue -> team.Worker.delete: Stop
begin.(team.Worker.create <- Queue)[0].style.stroke: blue
`)
	require.Equal(t, "create", sequenceObject(t, g, "team.Worker.create").SequenceLifetimeEvent())
	require.Equal(t, "delete", sequenceObject(t, g, "team.Worker.delete").SequenceLifetimeEvent())
	require.Empty(t, sequenceObject(t, g, "team.Worker.job").SequenceLifetimeEvent())
	require.Len(t, g.Edges, 4)
	for i, e := range g.Edges {
		require.Equal(t, i+1, e.SequenceNumber)
	}

	for _, source := range []string{
		"a -> b.create\nb -> c",
		"a -> b\nb.delete <- a",
		"a -> b.create\nb -> b.delete",
		"a; b; c; d\na -> b.create {vertical-gap: 0}\nc -> d.create",
		"a -> b.create\nf: {shape: edge-group {branched: true}; yes: {a -> b}; no: {b -> a}}\na -> b.delete",
	} {
		compileSequence(t, "shape: sequence-diagram\n"+source)
	}
}

func TestSequenceBranchLifetimes(t *testing.T) {
	t.Parallel()
	const decision = "shape: sequence-diagram\ndecision: {shape: edge-group {branched: true}\n"
	for _, tc := range []struct{ name, branches string }{
		{"forward and self-delete", `found: {a -> b.create; a -> b.job; b.job -> a; b -> b.delete}
none: {a -> c}`},
		{"reverse in second branch", `skip: {a -> c}
run: {b.create <- a; b -> a; b.delete <- a}`},
		{"ordinary frames can differ", `run: {
  start: {shape: edge-group; a -> b.create}
  finish: {shape: edge-group; a -> b.delete}
}
skip: {a -> c}`},
		{"nested branch", `run: {
  inner: {shape: edge-group {branched: true}
    yes: {a -> b.create; a -> b.delete}
    no: {a -> c}
  }
}
skip: {a -> c}`},
		{"outer lifetime spans nested alternatives", `run: {
  a -> b.create
  inner: {shape: edge-group {branched: true}
    yes: {a -> b}
    no: {b -> a}
  }
  a -> b.delete
}
skip: {a -> c}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileSequence(t, decision+tc.branches+"\n}")
			for _, event := range []string{"create", "delete"} {
				require.Equal(t, event, sequenceObject(t, g, "b."+event).SequenceLifetimeEvent())
			}
		})
	}
}

func TestSequenceLifetimeDeclarationSpelling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, id, want string }{
		{`a -> b.create; (a -> b."create")[0].style.stroke: blue`, "b.create", "create"},
		{`b.delete <- a; (b.DELETE <- a)[0].style.stroke: blue`, "b.delete", "delete"},
		{`a -> b."create"; (a -> b.create)[0].style.stroke: blue`, "b.create", ""},
		{`a -> b."create"; (a -> b.create)[0]: null; a -> b.create`, "b.create", "create"},
		{`a -> b.Delete; (a -> b.Delete)[0]: null; a -> b.delete`, "b.Delete", "delete"},
		{`a -> b.create; c -> b."create"`, "b.create", ""},
	} {
		t.Run(tc.source, func(t *testing.T) {
			g := compileSequence(t, "shape: sequence-diagram\n"+tc.source)
			require.Equal(t, tc.want, sequenceObject(t, g, tc.id).SequenceLifetimeEvent())
		})
	}
}

func TestSequenceLifetimeOrdinaryNames(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`a -> b."create"`,
		"a -> b.'delete'",
		"a -> b.Create",
		"a -> b.DELETE",
		"a -> b.operation.create",
		"a -> b.delete.child",
		"a -> b.create\nb.create -> a",
		"b.create -> b.create",
		"b.delete -> a\na -> b.delete",
		"a -> b.create\nb.create: Open transaction",
		"b.delete.style.fill: blue\na -> b.delete",
		"a -- b.create",
		"a <-> b.delete",
		"a -> create",
		"a -> delete",
	} {
		t.Run(source, func(t *testing.T) {
			g := compileSequence(t, "shape: sequence-diagram\n"+source)
			for _, o := range g.Objects {
				require.Empty(t, o.SequenceLifetimeEvent(), o.AbsID())
			}
		})
	}
	for _, shape := range []string{"sequence_diagram", "rectangle"} {
		g := compileSequence(t, "shape: "+shape+"\na -> b.create\na -> b.delete")
		for _, o := range g.Objects {
			require.Empty(t, o.SequenceLifetimeEvent(), o.AbsID())
		}
	}
}

func TestSequenceLifetimeDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, want string
		line               int
	}{
		{"sender before creation", "b -> a\na -> b.create", "actor b is used before creation", 2},
		{"reverse before creation", "a <- b.work\nb.create <- a", "actor b is used before creation", 2},
		{"recipient after deletion", "b.delete <- a\na -> b.work", "actor b is used after deletion", 3},
		{"sender after deletion", "a -> b.delete\nb -> a", "actor b is used after deletion", 3},
		{"delete before create", "a -> b.delete\na -> b.create", "actor b is used before creation", 2},
		{"duplicate creation", "a -> b.create\nb.create <- c", "actor b can only be created once", 3},
		{"duplicate deletion", "a -> b.delete\nc -> b.delete", "actor b can only be deleted once", 3},
		{"self creation", "b -> b.create", "actor b cannot create itself", 2},
		{"early note", "b.n: Not yet {shape: page}\na -> b.create", "actor b is used before creation", 2},
		{"self-delete followed by a shared reply", "a; b; b -> b.delete {vertical-gap: 0}\na -> b", "actor b is used after deletion", 3},
		{"late repeat", "a -> b.delete\nb.again: {shape: actor}", "actor b is used after deletion", 3},
		{"conditional creation", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create; b -> a}\nno: {a -> c}}", "add b.delete in the same branch", 3},
		{"nested alternative", "f: {shape: edge-group {branched: true}\nyes: {inner: {shape: edge-group; a -> b.delete}}\nno: {a -> c}}", "place b.create and b.delete in the same branch", 3},
		{"invalid deletion leaves siblings alone", "f: {shape: edge-group {branched: true}\nyes: {a -> b.delete}\nno: {a -> b}}\nb -> queue", "place b.create and b.delete in the same branch", 3},
		{"different branches", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create}\nno: {b.delete <- a}}", "place b.create and b.delete in the same branch", 4},
		{"creation outside", "a -> b.create\nf: {shape: edge-group {branched: true}\nyes: {a -> b.delete}\nno: {a -> c}}", "place b.create and b.delete in the same branch", 4},
		{"deletion outside", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create}\nno: {a -> c}}\na -> b.delete", "place b.create and b.delete in the same branch", 5},
		{"nested boundary", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create\ninner: {shape: edge-group {branched: true}; ok: {a -> b.delete}; skip: {a -> c}}}\nno: {a -> c}}", "place b.create and b.delete in the same branch", 4},
		{"sibling before", "f: {shape: edge-group {branched: true}\nno: {b -> a}\nyes: {a -> b.create; a -> b.delete}}", "actor b is used before creation", 3},
		{"sibling after", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create; a -> b.delete}\nno: {a -> b.job}}", "actor b is used after deletion", 4},
		{"escaping note", "f: {shape: edge-group {branched: true}\nyes: {a -> b.create; a -> b.delete}\nno: {a -> c}}\nb.n: Too late {shape: page}", "actor b is used after deletion", 5},
		{"share header", "a; b; c\na -> b.create {vertical-gap: 0}\nb -> c", "overlap on a shared row", 4},
		{"share cross", "a; b; c\na -> b {vertical-gap: 0}\nb.delete <- c", "overlap on a shared row", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := d2compiler.Compile("lifetime.d2", strings.NewReader("shape: sequence-diagram\n"+tc.source), nil)
			var parseErr *d2parser.ParseError
			require.ErrorAs(t, err, &parseErr)
			require.Len(t, parseErr.Errors, 1)
			d := parseErr.Errors[0]
			require.Contains(t, d.Message, tc.want)
			require.Equal(t, tc.line, d.Range.Start.Line+1)
		})
	}
}
