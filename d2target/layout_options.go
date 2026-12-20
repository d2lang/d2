package d2target

import "strings"

// Layout modes control child placement independently of the enclosing shape.
const (
	LayoutAuto         = "auto"
	LayoutHierarchical = "hierarchical"
	LayoutOrthogonal   = "orthogonal"
	LayoutGrid         = "grid"
	LayoutCycle        = "cycle"
	LayoutSequence     = "sequence"
)

var Layouts = []string{LayoutAuto, LayoutHierarchical, LayoutOrthogonal, LayoutGrid, LayoutCycle, LayoutSequence}

var cycleLayoutOptions = []ShapeOption{
	{Name: "center", Detail: "Place this direct child at the center of the cycle", Values: &ShapeOptionValues{Type: "child ID"}},
	{Name: "start", Detail: "Position the first clockwise child, or let TALA choose", Values: &ShapeOptionValues{
		Type: "cycle start", Allowed: []string{"auto", "top", "right", "bottom", "left"}, Default: "auto",
	}},
}

var gridInteger = ShapeOptionValues{Type: "integer"}
var gridTracks = ShapeOptionValues{Type: "grid tracks", Default: "auto"}
var gridLayoutOptions = []ShapeOption{
	{Name: "map", Detail: "Place cells by name, repeating names for spans and using _ for empty cells", Values: &ShapeOptionValues{Type: "block"}},
	{Name: "rows", Detail: "Number of rows", Values: &gridInteger},
	{Name: "columns", Detail: "Number of columns", Values: &gridInteger},
	{Name: "widths", Detail: "Size columns automatically, equally, to fit, or by shares such as fit 2 1", Values: &gridTracks},
	{Name: "heights", Detail: "Size rows automatically, equally, to fit, or by shares such as 1 2", Values: &gridTracks},
	{Name: "padding", Detail: "Minimum space inside a named grid frame, independent of the gaps", Values: &gridInteger},
	{Name: "gap", Detail: "Space between cells in both directions", Values: &gridInteger},
	{Name: "horizontal-gap", Detail: "Space between columns", Values: &gridInteger},
	{Name: "vertical-gap", Detail: "Space between rows", Values: &gridInteger},
	{Name: "flow", Detail: "Fill cells across rows or down columns", Values: &ShapeOptionValues{
		Type: "grid flow", Allowed: []string{"row", "column"}, Default: "row",
	}},
}

var sequenceLayoutOptions = append(ShapeOptions(ShapeSequenceDiagramV2),
	ShapeOption{Name: "gap", Detail: "Spacing between actors and timeline events", Values: &gridInteger},
	ShapeOption{Name: "horizontal-gap", Detail: "Spacing between actors", Values: &gridInteger},
	ShapeOption{Name: "vertical-gap", Detail: "Spacing between timeline events", Values: &gridInteger},
)

// DeprecatedLayoutShape identifies pre-1.0 shape names that select a layout.
func DeprecatedLayoutShape(shape string) (string, bool) {
	switch strings.ToLower(shape) {
	case ShapeHierarchy:
		return LayoutHierarchical, true
	case ShapeSequenceDiagramV2:
		return LayoutSequence, true
	}
	return "", false
}

// LayoutOptions lists the settings local to a layout mode.
func LayoutOptions(layout string) []ShapeOption {
	switch strings.ToLower(layout) {
	case LayoutCycle:
		return cycleLayoutOptions
	case LayoutGrid:
		return gridLayoutOptions
	case LayoutHierarchical:
		return ShapeOptions(ShapeHierarchy)
	case LayoutSequence:
		return sequenceLayoutOptions
	}
	return nil
}

// FindLayoutOption resolves a setting in the specified layout.
func FindLayoutOption(layout, name string) *ShapeOption {
	options := LayoutOptions(layout)
	for i := range options {
		if strings.EqualFold(options[i].Name, name) {
			return &options[i]
		}
	}
	return nil
}
