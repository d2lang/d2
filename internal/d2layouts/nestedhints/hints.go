// Package nestedhints carries read-only layout hints from LayoutNested to
// core layout engines that support them. Engines that ignore the context value
// behave unchanged.
package nestedhints

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// EndpointAnchor identifies the placeholder host in the parent graph and, when
// the original endpoint is an already-laid-out child inside an extracted nested
// diagram, its child AbsID and bounding box relative to the host's top-left.
type EndpointAnchor struct {
	HostAbsID  string
	ChildAbsID string
	RelBox     *geo.Box
}

// ProxyEdge describes an extracted cross-diagram edge projected onto its
// visible placeholder hosts in the parent graph.
type ProxyEdge struct {
	Src         EndpointAnchor
	Dst         EndpointAnchor
	SrcArrow    bool
	DstArrow    bool
	Label       string
	LabelWidth  int
	LabelHeight int
	IsInvisible bool
}

// LayoutHints describes extracted nested diagram hosts and cross-diagram edges
// for a single parent graph invocation.
type LayoutHints struct {
	Graph      *d2graph.Graph
	RigidHosts map[string]struct{}
	Edges      []ProxyEdge
	// OnlyDetachedNears means the entire board is present apart from isolated
	// constant-near decorations. D2 places them outside the final body bounds.
	OnlyDetachedNears bool
}

type contextKey struct{}

// WithLayoutHints attaches hints for hints.Graph to ctx.
func WithLayoutHints(ctx context.Context, hints *LayoutHints) context.Context {
	if hints == nil || hints.Graph == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, hints)
}

// LayoutHintsFromContext returns the hints attached to ctx when they belong to
// graph g, preventing hints from leaking into recursive nested layout calls.
func LayoutHintsFromContext(ctx context.Context, g *d2graph.Graph) *LayoutHints {
	if ctx == nil || g == nil {
		return nil
	}
	hints, _ := ctx.Value(contextKey{}).(*LayoutHints)
	if hints == nil || hints.Graph != g {
		return nil
	}
	return hints
}

// Grid cells and constant-near panels use temporary graphs. Their
// synthetic roots can carry the extracted panel's layout keyword.
// Keep the enclosing request local to this board.
type hierarchyKey struct{}

// WithHierarchy records the enclosing board's explicit ranking choice.
func WithHierarchy(ctx context.Context, forced bool) context.Context {
	return context.WithValue(ctx, hierarchyKey{}, forced)
}

// InHierarchy reports the inherited choice before applying a local override.
func InHierarchy(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	forced, _ := ctx.Value(hierarchyKey{}).(bool)
	return forced
}

// WantsHierarchy keeps the parent's choice on synthetic roots and
// through grids and sequences. A local auto or orthogonal layout starts a
// new scope. Each independent board starts with a fresh context.
func WantsHierarchy(ctx context.Context, root *d2graph.Object) bool {
	return root != nil && (root.IsHierarchical() || InHierarchy(ctx) && (root.Layout == nil || root.IsGridDiagram() || root.IsSequenceDiagram()))
}
