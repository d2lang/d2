package d2target

import "strings"

// ShapeOption describes one scalar setting in an object's shape map. These
// options are local to their shape and do not reserve ordinary object names.
type ShapeOption struct {
	Name   string
	Detail string
	Values *ShapeOptionValues
}

// ShapeOptionValues describes the accepted literals and the value used by
// filters when an option is omitted.
type ShapeOptionValues struct {
	Type    string
	Allowed []string
	Default string
}

var boolShapeOption = ShapeOptionValues{Type: "boolean", Allowed: []string{"true", "false"}, Default: "false"}
var defaultTrueBoolShapeOption = ShapeOptionValues{Type: "boolean", Allowed: []string{"true", "false"}, Default: "true"}
var sequenceNumberOption = ShapeOptionValues{
	Type:    "message numbering",
	Allowed: []string{SequenceNumberPaired, SequenceNumberInline, SequenceNumberFilled, SequenceNumberTinted, "true", "false"},
	Default: SequenceNumberPaired,
}

// CanonicalSequenceNumbering resolves the boolean shorthand for the default
// style. Keep false as a distinct value for shape option filters.
func CanonicalSequenceNumbering(value string) string {
	if value == "true" {
		return sequenceNumberOption.Default
	}
	return value
}

var shapeOptionSchemas = map[string][]ShapeOption{
	ShapePort: {
		{Name: "side", Detail: "Attach the port to this side of its owner", Values: &ShapeOptionValues{
			Type: "port side", Allowed: []string{"auto", "left", "right", "top", "bottom"}, Default: "auto",
		}},
		{Name: "marker", Detail: "Draw a marker where connections meet the port", Values: &ShapeOptionValues{
			Type: "port marker", Allowed: []string{"square", "tab", "none"}, Default: "square",
		}},
	},
	ShapeSequenceDiagramV2: {
		{Name: "numbered", Detail: "Number sequence messages (default paired)", Values: &sequenceNumberOption},
		{Name: "mirrored", Detail: "Repeat actors at the bottom of the sequence", Values: &boolShapeOption},
	},
	ShapeSequenceDiagramEdgeGroup: {
		{Name: "branched", Detail: "Divide an edge-group into named branches", Values: &boolShapeOption},
		{Name: "numbered", Detail: "Number alternatives from the same step in a branched edge-group", Values: &boolShapeOption},
	},
	ShapeCycle: {
		{Name: "center", Detail: "Place this direct child at the center of the cycle", Values: &ShapeOptionValues{Type: "child ID"}},
		{Name: "start", Detail: "Position the first clockwise child, or let TALA choose", Values: &ShapeOptionValues{
			Type: "cycle start", Allowed: []string{"auto", "top", "right", "bottom", "left"}, Default: "auto",
		}},
	},
	ShapeHierarchy: {
		{Name: "orthogonal", Detail: "Route hierarchy connections orthogonally", Values: &defaultTrueBoolShapeOption},
	},
}

// CanHavePorts reports whether a shape supports named ports on its boundary.
// The compiler separately checks the enclosing scope (board, sequence, etc.).
func CanHavePorts(shape string) bool {
	switch CanonicalShape(shape) {
	case "", ShapeRectangle, ShapeSquare, ShapeDiamond, ShapeHierarchy, ShapeCycle:
		return true
	}
	return false
}

// ShapeOptions returns the registered scalar options in completion order.
// Rich image and SQL table options have their own parsers.
func ShapeOptions(shape string) []ShapeOption {
	return shapeOptionSchemas[CanonicalShape(shape)]
}

func FindShapeOption(shape, name string) *ShapeOption {
	options := ShapeOptions(shape)
	for i := range options {
		if strings.EqualFold(options[i].Name, name) {
			return &options[i]
		}
	}
	return nil
}

// UnqualifiedShapeOptionValues lets editors complete an option while the
// author is still typing the shape. Ambiguous value types require a shape.
func UnqualifiedShapeOptionValues(name string) *ShapeOptionValues {
	// Both numbered options accept booleans. Only a known diagram
	// should offer the additional numbering styles.
	if strings.EqualFold(name, "numbered") {
		return &boolShapeOption
	}
	var values *ShapeOptionValues
	for _, options := range shapeOptionSchemas {
		for _, option := range options {
			if !strings.EqualFold(option.Name, name) {
				continue
			}
			if values != nil && values != option.Values {
				return nil
			}
			values = option.Values
		}
	}
	return values
}
