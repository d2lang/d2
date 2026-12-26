// Package d2layoutfeatures checks graph features against D2's built-in layouts.
package d2layoutfeatures

import (
	"errors"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/boardpath"
)

// RemovedDagreMessage explains how to migrate an explicitly selected layout.
const RemovedDagreMessage = "dagre is deprecated, use tala instead"

// RemovedELKMessage explains how to migrate an explicitly selected layout.
const RemovedELKMessage = "elk is deprecated, use tala instead"

// UnknownLayoutError lets bindings report the requested name without exposing
// Go-specific advice or parsing a quoted name out of the diagnostic.
type UnknownLayoutError struct {
	Name string
}

func (e *UnknownLayoutError) Error() string {
	return fmt.Sprintf("unknown layout engine %q; use tala, or supply CompileOptions.LayoutResolver", e.Name)
}

// RemovedMessage returns the migration message for a retired built-in layout
// engine, or "" when name is not one.
func RemovedMessage(name string) string {
	switch strings.ToLower(name) {
	case "dagre":
		return RemovedDagreMessage
	case "elk":
		return RemovedELKMessage
	}
	return ""
}

// Check rejects diagram attributes unsupported by the named built-in layout.
// TALA is the only built-in layout and supports every attribute.
func Check(name string, _ *d2graph.Graph) error {
	if msg := RemovedMessage(name); msg != "" {
		return errors.New(msg)
	}
	if !strings.EqualFold(name, "tala") {
		return fmt.Errorf("unknown built-in layout engine %q", name)
	}
	return nil
}

// CheckAll validates a board and its authored descendants for a multi-board export.
func CheckAll(name string, g *d2graph.Graph) error {
	return CheckTarget(name, g, nil, false)
}

// CheckTarget follows the same board names and namespace precedence as the
// renderer. Constraints on an unrelated board must not block a targeted export.
func CheckTarget(name string, g *d2graph.Graph, path []string, single bool) error {
	if strings.EqualFold(name, "tala") {
		return nil
	}
	if len(path) > 0 {
		g, _ = boardpath.Resolve(g, path, func(b *d2graph.Graph) (string, []*d2graph.Graph, []*d2graph.Graph, []*d2graph.Graph) {
			return b.Name, b.Layers, b.Scenarios, b.Steps
		})
		if g == nil {
			return fmt.Errorf("render target %q not found", strings.Join(path, "."))
		}
	}
	if err := Check(name, g); err != nil || single {
		return err
	}
	for _, children := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps} {
		for _, child := range children {
			if err := CheckAll(name, child); err != nil {
				return fmt.Errorf("board %q: %w", child.Name, err)
			}
		}
	}
	return nil
}
