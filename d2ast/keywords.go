package d2ast

import (
	"strings"

	"github.com/d2lang/d2/lib/label"
)

// All reserved keywords. See init below.
var ReservedKeywords map[string]struct{}

// Keyword returns the canonical name of an unquoted reserved key, or the empty
// string for an ordinary name. ScalarString retains the original spelling.
func Keyword(s String) string {
	if s != nil && s.IsUnquoted() {
		key := strings.ToLower(s.ScalarString())
		if _, ok := ReservedKeywords[key]; ok {
			return key
		}
	}
	return ""
}

// Non Style/Holder keywords.
var SimpleReservedKeywords = map[string]struct{}{
	"layout":               {},
	"label":                {},
	"shape":                {},
	"icon":                 {},
	"constraint":           {},
	"tooltip":              {},
	"annotation":           {},
	"link":                 {},
	"near":                 {},
	"width":                {},
	"height":               {},
	"direction":            {},
	"elk-layer-constraint": {},
	"top":                  {},
	"left":                 {},
	"grid-map":             {},
	"grid-rows":            {},
	"grid-columns":         {},
	"grid-gap":             {},
	"vertical-gap":         {},
	"horizontal-gap":       {},
	"class":                {},
	"vars":                 {},
}

// ReservedKeywordHolders are reserved keywords that are meaningless on its own and must hold composites
var ReservedKeywordHolders = map[string]struct{}{
	"style": {},
}

// CompositeReservedKeywords are reserved keywords that can hold composites
var CompositeReservedKeywords = map[string]struct{}{
	"layout":           {},
	"shape":            {},
	"source-arrowhead": {},
	"target-arrowhead": {},
	"classes":          {},
	"constraint":       {},
	"label":            {},
	"icon":             {},
	"tooltip":          {},
	"annotation":       {},
	"fill-pattern":     {},
}

// StyleKeywords are reserved keywords which cannot exist outside of the "style" keyword
var StyleKeywords = map[string]struct{}{
	"opacity":       {},
	"stroke":        {},
	"fill":          {},
	"fill-pattern":  {},
	"stroke-width":  {},
	"stroke-dash":   {},
	"border-radius": {},
	"animated":      {},

	// Only for text
	"font":           {},
	"font-size":      {},
	"font-color":     {},
	"bold":           {},
	"italic":         {},
	"underline":      {},
	"text-transform": {},

	// Only for shapes
	"shadow":        {},
	"multiple":      {},
	"double-border": {},

	// Only for squares
	"3d": {},

	// Only for edges
	"filled": {},
}

// TODO maybe autofmt should allow other values, and transform them to conform
// e.g. left-center becomes center-left
var NearConstantsArray = []string{
	"top-left",
	"top-center",
	"top-right",

	"center-left",
	"center-right",

	"bottom-left",
	"bottom-center",
	"bottom-right",
}
var NearConstants map[string]struct{}

// LabelPositionsArray are the values that labels and icons can set `near` to
var LabelPositionsArray = []string{
	"top-left",
	"top-center",
	"top-right",

	"center-left",
	"center-center",
	"center-right",

	"bottom-left",
	"bottom-center",
	"bottom-right",

	"outside-top-left",
	"outside-top-center",
	"outside-top-right",

	"outside-left-top",
	"outside-left-center",
	"outside-left-bottom",

	"outside-right-top",
	"outside-right-center",
	"outside-right-bottom",

	"outside-bottom-left",
	"outside-bottom-center",
	"outside-bottom-right",

	"border-top-left",
	"border-top-center",
	"border-top-right",

	"border-left-top",
	"border-left-center",
	"border-left-bottom",

	"border-right-top",
	"border-right-center",
	"border-right-bottom",

	"border-bottom-left",
	"border-bottom-center",
	"border-bottom-right",
}
var LabelPositions map[string]struct{}

var TooltipPositionsArray = []string{
	"top-left",
	"top-center",
	"top-right",

	"center-left",
	"center-right",

	"bottom-left",
	"bottom-center",
	"bottom-right",
}
var TooltipPositions map[string]struct{}

// AnnotationShapesArray are the marks an annotation can draw over its target.
// A trace follows a connection's route and a lasso loops round shapes. A
// cross, a highlight and an arrow can mark either. The rest mark a shape.
var AnnotationShapesArray = []string{
	"circle",
	"box",
	"underline",
	"brace",
	"cross",
	"trace",
	"highlight",
	"arrow",
	"lasso",
}
var AnnotationShapes map[string]struct{}

// AnnotationPositionsArray are the sides of its target an annotation's text
// can be placed on.
var AnnotationPositionsArray = []string{
	"top-center",
	"center-left",
	"center-right",
	"bottom-center",
}
var AnnotationPositions map[string]struct{}

var LabelPositionsMapping = map[string]label.Position{
	"top-left":   label.InsideTopLeft,
	"top-center": label.InsideTopCenter,
	"top-right":  label.InsideTopRight,

	"center-left":   label.InsideMiddleLeft,
	"center-center": label.InsideMiddleCenter,
	"center-right":  label.InsideMiddleRight,

	"bottom-left":   label.InsideBottomLeft,
	"bottom-center": label.InsideBottomCenter,
	"bottom-right":  label.InsideBottomRight,

	"outside-top-left":   label.OutsideTopLeft,
	"outside-top-center": label.OutsideTopCenter,
	"outside-top-right":  label.OutsideTopRight,

	"outside-left-top":    label.OutsideLeftTop,
	"outside-left-center": label.OutsideLeftMiddle,
	"outside-left-bottom": label.OutsideLeftBottom,

	"outside-right-top":    label.OutsideRightTop,
	"outside-right-center": label.OutsideRightMiddle,
	"outside-right-bottom": label.OutsideRightBottom,

	"outside-bottom-left":   label.OutsideBottomLeft,
	"outside-bottom-center": label.OutsideBottomCenter,
	"outside-bottom-right":  label.OutsideBottomRight,

	"border-top-left":   label.BorderTopLeft,
	"border-top-center": label.BorderTopCenter,
	"border-top-right":  label.BorderTopRight,

	"border-left-top":    label.BorderLeftTop,
	"border-left-center": label.BorderLeftMiddle,
	"border-left-bottom": label.BorderLeftBottom,

	"border-right-top":    label.BorderRightTop,
	"border-right-center": label.BorderRightMiddle,
	"border-right-bottom": label.BorderRightBottom,

	"border-bottom-left":   label.BorderBottomLeft,
	"border-bottom-center": label.BorderBottomCenter,
	"border-bottom-right":  label.BorderBottomRight,
}

var FillPatterns = []string{
	"none",
	"dots",
	"lines",
	"grain",
	"paper",
}

var TextTransforms = []string{"none", "uppercase", "lowercase", "capitalize"}

// BoardKeywords contains the keywords that declare boards at a board root.
// These names identify ordinary shapes inside a container.
var BoardKeywords = map[string]struct{}{
	"layers":    {},
	"scenarios": {},
	"steps":     {},
}

func init() {
	ReservedKeywords = make(map[string]struct{})
	for k, v := range SimpleReservedKeywords {
		ReservedKeywords[k] = v
	}
	for k, v := range StyleKeywords {
		ReservedKeywords[k] = v
	}
	for k, v := range ReservedKeywordHolders {
		CompositeReservedKeywords[k] = v
	}
	for k, v := range BoardKeywords {
		CompositeReservedKeywords[k] = v
	}
	for k, v := range CompositeReservedKeywords {
		ReservedKeywords[k] = v
	}

	NearConstants = make(map[string]struct{}, len(NearConstantsArray))
	for _, k := range NearConstantsArray {
		NearConstants[k] = struct{}{}
	}

	LabelPositions = make(map[string]struct{}, len(LabelPositionsArray))
	for _, k := range LabelPositionsArray {
		LabelPositions[k] = struct{}{}
	}

	TooltipPositions = make(map[string]struct{}, len(TooltipPositionsArray))
	for _, k := range TooltipPositionsArray {
		TooltipPositions[k] = struct{}{}
	}

	AnnotationShapes = make(map[string]struct{}, len(AnnotationShapesArray))
	for _, k := range AnnotationShapesArray {
		AnnotationShapes[k] = struct{}{}
	}

	AnnotationPositions = make(map[string]struct{}, len(AnnotationPositionsArray))
	for _, k := range AnnotationPositionsArray {
		AnnotationPositions[k] = struct{}{}
	}
}

// IsReservedKeyword reports whether k (case-insensitive) is a reserved D2 keyword.
func IsReservedKeyword(k string) bool {
	_, ok := ReservedKeywords[strings.ToLower(k)]
	return ok
}

// IsStyleKeyword reports whether k (case-insensitive) is a valid style sub-keyword.
func IsStyleKeyword(k string) bool {
	_, ok := StyleKeywords[strings.ToLower(k)]
	return ok
}

// IsNearConstant reports whether v (case-insensitive) is a named near-constant anchor.
func IsNearConstant(v string) bool {
	_, ok := NearConstants[strings.ToLower(v)]
	return ok
}

// IsLabelPosition reports whether v (case-insensitive) is a valid label/icon near position.
func IsLabelPosition(v string) bool {
	_, ok := LabelPositions[strings.ToLower(v)]
	return ok
}
