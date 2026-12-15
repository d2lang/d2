package d2target

import "strings"

// Layout modes control child placement independently of the enclosing shape.
const (
	LayoutAuto         = "auto"
	LayoutHierarchical = "hierarchical"
	LayoutOrthogonal   = "orthogonal"
	LayoutGrid         = "grid"
)

var Layouts = []string{LayoutAuto, LayoutHierarchical, LayoutOrthogonal, LayoutGrid}

var gridInteger = ShapeOptionValues{Type: "integer"}
var gridLayoutOptions = []ShapeOption{
	{Name: "map", Detail: "Place cells by name, repeating names for spans and using _ for empty cells", Values: &ShapeOptionValues{Type: "block"}},
	{Name: "rows", Detail: "Number of rows", Values: &gridInteger},
	{Name: "columns", Detail: "Number of columns", Values: &gridInteger},
	{Name: "gap", Detail: "Space between cells in both directions", Values: &gridInteger},
	{Name: "horizontal-gap", Detail: "Space between columns", Values: &gridInteger},
	{Name: "vertical-gap", Detail: "Space between rows", Values: &gridInteger},
	{Name: "flow", Detail: "Fill cells across rows or down columns", Values: &ShapeOptionValues{
		Type: "grid flow", Allowed: []string{"row", "column"}, Default: "row",
	}},
}

// LayoutOptions lists the settings local to a layout mode.
func LayoutOptions(layout string) []ShapeOption {
	switch strings.ToLower(layout) {
	case LayoutGrid:
		return gridLayoutOptions
	case LayoutHierarchical:
		return ShapeOptions(ShapeHierarchy)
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
