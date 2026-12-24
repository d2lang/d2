// Package d2key tracks where reserved words denote attributes in D2 source.
package d2key

import "github.com/d2lang/d2/d2ast"

// Some map keys name user data even when they happen to spell a D2 keyword.
type Scope int

const (
	BoardFields Scope = iota // keys at the root of a diagram or board
	ShapeFields
	BoardNames
	ClassNames
	VariableFields // arbitrary variable names and data, including plugin configuration
)

func (scope Scope) Child(keyword string) Scope {
	switch scope {
	case VariableFields:
		return VariableFields
	case BoardNames:
		return BoardFields
	case ClassNames:
		return ShapeFields
	}
	switch keyword {
	case "vars":
		return VariableFields
	case "classes":
		return ClassNames
	case "layers", "scenarios", "steps":
		if scope == BoardFields {
			return BoardNames
		}
	}
	return ShapeFields
}

// Assignment follows dotted fields, including those of connections and arrays. The
// boolean reports whether the assigned value belongs to the link keyword.
func (scope Scope) Assignment(mk *d2ast.Key) (Scope, bool) {
	path := mk.Key
	if len(mk.Edges) != 0 || mk.HasKeyArray() {
		path = mk.EdgeKey
		if scope != VariableFields {
			scope = ShapeFields
		}
	}
	var link bool
	if path != nil {
		for _, segment := range path.Path {
			keyword := d2ast.Keyword(segment.Unbox())
			link = (scope == BoardFields || scope == ShapeFields) && keyword == "link"
			scope = scope.Child(keyword)
		}
	}
	return scope, link
}
