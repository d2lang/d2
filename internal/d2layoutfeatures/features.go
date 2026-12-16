// Package d2layoutfeatures checks graph features against D2's built-in layouts.
package d2layoutfeatures

import (
	"errors"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2graph"
)

// RemovedDagreMessage explains how to migrate an explicitly selected layout.
const RemovedDagreMessage = "dagre is deprecated, use tala instead"

// RemovedELKMessage explains how to migrate an explicitly selected layout.
const RemovedELKMessage = "elk is deprecated, use tala instead"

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
