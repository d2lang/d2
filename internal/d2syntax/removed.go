// Package d2syntax describes source forms retired at the 1.0 cutover.
// The graph and IR compilers share diagnostics for declarations and filters.
package d2syntax

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
)

func Reject(errors *d2parser.ParseError, token d2ast.Node, code, message string) {
	e := d2parser.Errorf(token, "%s", message).(d2ast.Error)
	e.Code = code
	AddError(errors, e)
}

// AddError reports an authored token once, even when it was imported repeatedly,
// inherited by several boards or matched by more than one glob.
func AddError(errors *d2parser.ParseError, e d2ast.Error) {
	if errors.ErrorsLookup == nil {
		errors.ErrorsLookup = make(map[d2ast.Error]struct{})
	}
	// A shared setting can have different effective neighbors at each
	// use site. Keep one hint per source location and removal code.
	key := e
	if key.Code != "" {
		key.Message = ""
	}
	if _, exists := errors.ErrorsLookup[key]; exists {
		return
	}
	errors.ErrorsLookup[key] = struct{}{}
	errors.Errors = append(errors.Errors, e)
}

// SourceShapes lists shapes that a source generator or editor can propose.
// The target catalog also contains old layouts for serialized diagrams.
func SourceShapes() []string {
	return slices.DeleteFunc(d2target.AllShapes(), func(name string) bool {
		_, layout := d2target.DeprecatedLayoutShape(name)
		return layout || name == d2target.ShapeSequenceDiagram
	})
}

func CheckShape(errors *d2parser.ParseError, value d2ast.Scalar, filter bool) bool {
	name := value.ScalarString()
	if strings.EqualFold(name, d2target.ShapeSequenceDiagram) {
		msg := `D2 1.0 removed "shape: sequence_diagram". Use "layout: sequence", mark message groups with "shape: edge-group" and notes with "shape: page". Check actor order and activations.`
		if filter {
			msg = `D2 1.0 removed the sequence_diagram shape. Review the filter and use "&layout: sequence" to match sequence layouts.`
		}
		Reject(errors, value, "removed-sequence-diagram", msg)
	} else if mode, ok := d2target.DeprecatedLayoutShape(name); ok {
		key := "layout"
		if filter {
			key = "&layout"
		}
		Reject(errors, value, "removed-layout-shape", fmt.Sprintf(`D2 1.0 removed shape %q. Use "%s: %s" and move its options to layout.`, name, key, mode))
	} else if canonical, ok := d2target.DeprecatedShapeName(name); ok {
		Reject(errors, value, "removed-shape-name", fmt.Sprintf(`D2 1.0 removed shape %q. Use %q instead.`, name, canonical))
	} else {
		return false
	}
	return true
}

func CheckConstraint(errors *d2parser.ParseError, value d2ast.Scalar) bool {
	name := value.ScalarString()
	if canonical, ok := d2target.DeprecatedSQLConstraint(name); ok {
		Reject(errors, value, "removed-constraint-name", fmt.Sprintf(`D2 1.0 removed constraint %q. Use %q instead.`, name, canonical))
		return true
	}
	return false
}
