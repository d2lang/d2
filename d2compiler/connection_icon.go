package d2compiler

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

// A connection's icon URL and icon.shape are alternative sources for a
// single icon. They can arrive through separate class and object maps.
func (c *compiler) acceptIconSource(edge *d2graph.Edge, value *d2ir.Scalar) bool {
	if edge == nil {
		return true
	}
	rank := c.rank(value)
	if rank < c.edgeIconRanks[edge] {
		return false
	}
	if c.edgeIconRanks == nil {
		c.edgeIconRanks = make(map[*d2graph.Edge]propertyRank)
	}
	c.edgeIconRanks[edge] = rank
	return true
}

// isNumberedIcon reports whether an icon value is a short number such as 1,
// which stands for a generated badge showing that number.
func isNumberedIcon(value string) bool {
	if value == "" || len(value) > 3 {
		return false
	}
	return strings.Trim(value, "0123456789") == ""
}

func numberedIconDataURI(number string) string {
	fontSize := 16
	if len(number) == 2 {
		fontSize = 13
	} else if len(number) > 2 {
		fontSize = 10
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 32 32"><circle cx="16" cy="16" r="15" fill="#0A0F25"/><text x="16" y="16" font-family="sans-serif" font-size="%d" font-weight="bold" fill="#FFFFFF" text-anchor="middle" dominant-baseline="central">%s</text></svg>`, fontSize, number)
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

func (c *compiler) compileIcon(attrs *d2graph.Attributes, edge *d2graph.Edge, f *d2ir.Field, imageIconStyle *d2graph.Style) {
	hasPrimary := false
	isNull := false
	if f.Primary() != nil && c.acceptIconSource(edge, f.Primary()) {
		if _, ok := f.Primary().Value.(*d2ast.Null); ok {
			isNull = true
			attrs.Icon = nil
			if edge != nil {
				edge.IconShape = nil
				attrs.IconStyle = d2graph.Style{Animated: attrs.IconStyle.Animated}
			} else {
				attrs.IconStyle = d2graph.Style{}
				if imageIconStyle != nil {
					*imageIconStyle = d2graph.Style{}
				}
			}
		} else {
			iconValue := f.Primary().Value.ScalarString()
				if edge != nil && isNumberedIcon(iconValue) {
					iconValue = numberedIconDataURI(iconValue)
				}
				icon, err := url.Parse(iconValue)
			if err != nil {
				c.errorf(f.Primary().Value, "bad icon url %#v: %s", f.Primary().Value.ScalarString(), err)
				return
			}
			attrs.Icon = icon
			hasPrimary = true
			if edge != nil {
				edge.IconShape = nil
			}
		}
	}
	m := f.Map()
	if m == nil {
		if f.Primary() == nil || f.Composite != nil {
			c.errorf(fieldErrorNode(f), "icon requires an image URL or a map of icon properties")
		}
		return
	}
	if len(m.Edges) > 0 {
		c.errorf(fieldErrorNode(f), "unexpected edges in icon map")
	}
	for _, child := range m.Fields {
		if c.stopped() {
			return
		}
		switch d2ast.Keyword(child.Name) {
		case "near":
			c.compileNear(attrs, "icon", child)
		case "shape":
			if edge == nil {
				if !c.isImplicitField(child) {
					c.errorf(fieldErrorNode(child), "icon.shape is only supported on connections")
					continue
				}
				if child.Primary() != nil && child.Composite == nil {
					if _, ok := child.Primary().Value.(*d2ast.Null); ok {
						continue
					}
					if slices.Contains(d2target.ConnectionIconShapes, strings.ToLower(child.Primary().Value.ScalarString())) {
						continue
					}
				}
				c.errorf(fieldErrorNode(child), "connection icon.shape must be one of %s", strings.Join(d2target.ConnectionIconShapes, ", "))
				continue
			}
			if !c.acceptIconSource(edge, child.Primary()) {
				continue
			}
			if child.Primary() != nil && child.Composite == nil {
				if _, ok := child.Primary().Value.(*d2ast.Null); ok {
					edge.IconShape = nil
					continue
				}
			}
			if hasPrimary && !f.PrimaryImplicit() && !child.Implicit() {
				c.errorf(fieldErrorNode(child), "connection icon cannot specify both an image URL and a shape")
				continue
			}
			var shape string
			if child.Primary() != nil && child.Composite == nil {
				shape = strings.ToLower(child.Primary().Value.ScalarString())
			}
			if !slices.Contains(d2target.ConnectionIconShapes, shape) {
				c.errorf(fieldErrorNode(child), "connection icon.shape must be one of %s", strings.Join(d2target.ConnectionIconShapes, ", "))
				continue
			}
			if hasPrimary && !f.PrimaryImplicit() && child.Implicit() {
				// Explicit image URL takes precedence over an implicit icon.shape.
				continue
			}
			attrs.Icon = nil
			edge.IconShape = &d2graph.Scalar{Value: shape, MapKey: child.PrimarySourceKey()}
			c.markImplicitScalar(edge.IconShape, c.isImplicitPrimary(child))
		case "style":
			if child.Map() == nil || len(child.Map().Fields) == 0 {
				c.errorf(fieldErrorNode(child), "icon.style requires a map of styles")
				continue
			}
			var styleTargets []*d2graph.Style
			switch {
			case isNull:
				// An explicit null clears the icon and ignores leftover styles from
				// its map (e.g. inside vars.d2-legend) while still validating them.
				styleTargets = []*d2graph.Style{{}}
			case edge == nil && imageIconStyle != nil:
				// Ordinary icon styles belong to the field with the URL. Image
				// shapes can source their artwork independently via shape.src,
				// and their shape may be set by a later class or the object itself.
				if hasPrimary {
					styleTargets = []*d2graph.Style{&attrs.IconStyle, imageIconStyle}
				} else {
					styleTargets = []*d2graph.Style{imageIconStyle}
				}
			case hasPrimary:
				styleTargets = []*d2graph.Style{&attrs.IconStyle}
			default:
				styleTargets = []*d2graph.Style{{}}
			}
			for _, style := range child.Map().Fields {
				if c.stopped() {
					return
				}
				if edge == nil && d2ast.Keyword(style.Name) == "animated" && c.isImplicitPrimary(style) && style.Primary() != nil && style.Composite == nil {
					value := style.Primary().Value.ScalarString()
					if !strings.EqualFold(value, "true") && !strings.EqualFold(value, "false") {
						if _, err := d2graph.ParseConnectionIconAnimation(value); err == nil {
							// Connection icon cadences (e.g. 2/s, 200ms) do not apply to shape icons.
							continue
						}
					}
				}
				if edge == nil || d2ast.Keyword(style.Name) != "animated" {
					c.compileStyleFieldTargets(style, styleTargets...)
					continue
				}
				if style.Primary() == nil || style.Composite != nil {
					c.errorf(fieldErrorNode(style), "connection icon.style.animated requires a single value")
					continue
				}
				value := style.Primary().Value.ScalarString()
				if _, err := d2graph.ParseConnectionIconAnimation(value); err != nil {
					c.errorf(style.Primary().Value, "%s", err)
					continue
				}
				edge.IconStyle.Animated = &d2graph.Scalar{Value: value, MapKey: style.PrimarySourceKey()}
				c.markImplicitScalar(edge.IconStyle.Animated, c.isImplicitPrimary(style))
			}
		default:
			c.errorf(fieldErrorNode(child), "unexpected field %s in icon", child.Name.ScalarString())
		}
	}
}
