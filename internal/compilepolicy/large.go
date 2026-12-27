// Package compilepolicy carries the local CLI's per-invocation resource policy.
package compilepolicy

import "context"

type largeDiagramKey struct{}

// WithLargeDiagram opts a trusted local compilation into higher, finite
// expansion limits. Diagram source and server requests cannot select it.
func WithLargeDiagram(ctx context.Context) context.Context {
	return context.WithValue(ctx, largeDiagramKey{}, true)
}

func LargeDiagram(ctx context.Context) bool {
	large, _ := ctx.Value(largeDiagramKey{}).(bool)
	return large
}
