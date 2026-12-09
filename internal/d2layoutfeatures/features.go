// Package d2layoutfeatures checks graph features against D2's built-in layouts.
package d2layoutfeatures

import (
	"errors"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2graph"
)

// RemovedDagreMessage explains how to migrate an explicitly selected layout.
const RemovedDagreMessage = `layout engine "dagre" has been removed. Use "tala" (the default) or "elk"`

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
			return fmt.Errorf(`Object "%s" has attribute "top" and/or "left" set, but layout engine "%s" does not support locked positions. See https://d2lang.com/tour/layouts/#layout-specific-functionality for more.`, obj.AbsID(), name)
		}
		if obj.NearKey != nil {
			_, isKey := obj.NearTarget()
			if isKey {
				return fmt.Errorf(`Object "%s" has "near" set to another object, but layout engine "%s" only supports constant values for "near". See https://d2lang.com/tour/layouts/#layout-specific-functionality for more.`, obj.AbsID(), name)
			}
		}
	}
	return nil
}
