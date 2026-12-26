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

// UnknownLayoutError lets bindings report the requested name without exposing
// Go-specific advice or parsing a quoted name out of the diagnostic.
type UnknownLayoutError struct {
	Name string
}

func (e *UnknownLayoutError) Error() string {
	return fmt.Sprintf("unknown layout engine %q; use tala or elk, or supply CompileOptions.LayoutResolver", e.Name)
}

// Check rejects diagram attributes unsupported by the named built-in layout.
func Check(name string, g *d2graph.Graph) error {
	name = strings.ToLower(name)
	switch name {
	case "tala":
		return nil
	case "dagre":
		return errors.New(RemovedDagreMessage)
	case "elk":
	default:
		return fmt.Errorf("unknown built-in layout engine %q", name)
	}

	for _, obj := range g.Objects {
		if obj.Top != nil || obj.Left != nil {
			return fmt.Errorf(`Object "%s" has attribute "top" and/or "left" set, but layout engine "%s" does not support locked positions. Use TALA instead (--layout=tala).`, obj.AbsID(), name)
		}
		if obj.NearKey != nil {
			_, isKey := obj.NearTarget()
			if isKey {
				return fmt.Errorf(`Object "%s" has "near" set to another object, but layout engine "%s" only supports constant values for "near". Use TALA instead (--layout=tala).`, obj.AbsID(), name)
			}
		}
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
