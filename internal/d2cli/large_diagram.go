package d2cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/d2lang/d2/internal/compilepolicy"
)

// These errors can also arrive as source diagnostics, with only the message
// and a location. Other limits, such as edge fanout, are unaffected by the flag.
func isDiagramExpansionLimit(msg string) bool {
	return strings.Contains(msg, "variable substitution expansion exceeds limit of ") ||
		strings.Contains(msg, "variable traversal exceeds limit of ") ||
		strings.Contains(msg, "board inheritance expansion exceeds limit of ") ||
		strings.Contains(msg, "board AST expansion exceeds limit of ")
}

func withLargeDiagramHint(ctx context.Context, err error) error {
	if isServeMode(ctx) || compilepolicy.LargeDiagram(ctx) || !isDiagramExpansionLimit(err.Error()) {
		return err
	}
	return fmt.Errorf("%w\nFor a trusted local diagram, try --large-diagram. This can increase memory use.", err)
}
