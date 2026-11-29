package d2compiler

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func parseConnectionIconNumber(scalar d2ast.Scalar) (string, bool, error) {
	raw := scalar.ScalarString()
	if !d2target.IsConnectionIconNumber(raw) {
		if _, isNumLiteral := scalar.(*d2ast.Number); isNumLiteral {
			return "", false, fmt.Errorf("connection icon number must be a non-negative integer of at most %d digits, got %q", d2target.MaxConnectionIconNumberDigits, raw)
		}
		return "", false, nil
	}
	trimmed := strings.TrimLeft(raw, "0")
	if trimmed == "" {
		trimmed = "0"
	}
	return trimmed, true, nil
}

func (c *compiler) compileIcon(attrs *d2graph.Attributes, edge *d2graph.Edge, f *d2ir.Field, imageIconStyle *d2graph.Style) {
	hasPrimary := false
	isNull := false
	if f.Primary() != nil {
		if _, ok := f.Primary().Value.(*d2ast.Null); ok {
			isNull = true
			attrs.Icon = nil
			if edge != nil {
				edge.IconShape = nil
				edge.IconNumber = nil
				attrs.IconStyle = d2graph.Style{Animated: attrs.IconStyle.Animated}
			} else {
				attrs.IconStyle = d2graph.Style{}
				if imageIconStyle != nil {
					*imageIconStyle = d2graph.Style{}
				}
			}
		} else if edge != nil {
			if num, isNum, err := parseConnectionIconNumber(f.Primary().Value); err != nil {
				c.errorf(f.Primary().Value, "%s", err)
				return
			} else if isNum {
				attrs.Icon = nil
				edge.IconShape = nil
				edge.IconNumber = &d2graph.Scalar{Value: num, MapKey: f.LastPrimaryKey()}
				hasPrimary = true
				goto compileMap
			}
			icon, err := url.Parse(f.Primary().Value.ScalarString())
			if err != nil {
				c.errorf(f.Primary().Value, "bad icon url %#v: %s", f.Primary().Value.ScalarString(), err)
				return
			}
			attrs.Icon = icon
			hasPrimary = true
			edge.IconShape = nil
			edge.IconNumber = nil
		} else {
			icon, err := url.Parse(f.Primary().Value.ScalarString())
			if err != nil {
				c.errorf(f.Primary().Value, "bad icon url %#v: %s", f.Primary().Value.ScalarString(), err)
				return
			}
			attrs.Icon = icon
			hasPrimary = true
		}
	}
compileMap:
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
				c.errorf(fieldErrorNode(child), "icon.shape is only supported on connections")
				continue
			}
			if child.Primary() != nil && child.Composite == nil {
				if _, ok := child.Primary().Value.(*d2ast.Null); ok {
					edge.IconShape = nil
					continue
				}
			}
			if hasPrimary {
				kind := "an image URL"
				if edge.IconNumber != nil {
					kind = "a number"
				}
				c.errorf(fieldErrorNode(child), "connection icon cannot specify both %s and a shape", kind)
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
			attrs.Icon = nil
			edge.IconNumber = nil
			edge.IconShape = &d2graph.Scalar{Value: shape, MapKey: child.LastPrimaryKey()}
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
				edge.IconStyle.Animated = &d2graph.Scalar{Value: value, MapKey: style.LastPrimaryKey()}
			}
		default:
			c.errorf(fieldErrorNode(child), "unexpected field %s in icon", child.Name.ScalarString())
		}
	}
}
