// Package d2layoutfeatures defines diagnostics for built-in layout selection.
package d2layoutfeatures

import (
	"fmt"
	"strings"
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
