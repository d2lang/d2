package d2key

import "github.com/d2lang/d2/d2ast"

// MissingEdgeIndex identifies an edit written as a declaration. Grouping
// alone is valid, for example box.(a -> b): label declares a scoped edge.
func MissingEdgeIndex(k *d2ast.Key) (d2ast.Node, string) {
	if len(k.Edges) == 0 || (k.EdgeIndex != nil && (k.EdgeIndex.Int != nil || k.EdgeIndex.Glob)) {
		return nil, ""
	}
	if k.EdgeKey != nil {
		return k.EdgeKey, "connection properties require an index such as (a -> b)[0] or (a -> b)[*]. To declare a new connection, use a -> b: {style.stroke: red}"
	}
	// A scalar followed by a map moves from Value to Primary.
	const actionMessage = "null, suspend and unsuspend require a connection index such as (a -> b)[0] or (a -> b)[*]. Quote the value to use it as a label"
	if k.Primary.Null != nil || k.Primary.Suspension != nil {
		return k.Primary.Unbox(), actionMessage
	}
	if k.Value.Null != nil || k.Value.Suspension != nil {
		return k.Value.Unbox(), actionMessage
	}
	return nil, ""
}
