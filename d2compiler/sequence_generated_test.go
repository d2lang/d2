package d2compiler

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

// A programmatically authored AST has no line ranges to distinguish two
// different branches. Membership still follows the authored scope.
func TestSequenceBranchMembershipWithoutRanges(t *testing.T) {
	ast, err := d2parser.Parse("generated.d2", strings.NewReader(`shape: sequence-diagram
alt: {shape: edge-group {branched: true}; yes: {_.a -> _.b: Yes}; no: {_.a -> _.b: No}}`), nil)
	require.NoError(t, err)
	d2ast.Walk(ast, func(node d2ast.Node) bool {
		switch n := node.(type) {
		case *d2ast.Key:
			n.Range = d2ast.Range{}
		case *d2ast.Edge:
			n.Range = d2ast.Range{}
		case *d2ast.Map:
			n.Range = d2ast.Range{}
		}
		return true
	})
	ir, _, err := d2ir.Compile(ast, nil)
	require.NoError(t, err)
	g, err := compileIR(ast, ir)
	require.NoError(t, err)
	require.Len(t, g.Edges, 2)
	for _, e := range g.Edges {
		require.Equal(t, "alt."+strings.ToLower(e.Label.Value), e.GetGroup().AbsID())
	}
}
