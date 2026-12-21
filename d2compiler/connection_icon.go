package d2compiler

import (
	"net/url"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

// A connection's icon URL and icon.shape/icon.label are alternative sources for
// a single icon. They can arrive through separate class and object maps.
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

func (c *compiler) compileIcon(attrs *d2graph.Attributes, edge *d2graph.Edge, f *d2ir.Field, imageIconStyle *d2graph.Style) {
	hasPrimary := false
	isNull := false
	if f.Primary() != nil && c.acceptIconSource(edge, f.Primary()) {
		if _, ok := f.Primary().Value.(*d2ast.Null); ok {
			isNull = true
			attrs.Icon = nil
			if edge != nil {
				edge.IconShape = nil
				edge.IconLabel = nil
				attrs.IconStyle = d2graph.Style{Animated: attrs.IconStyle.Animated}
			} else {
				attrs.IconStyle = d2graph.Style{}
				if imageIconStyle != nil {
					*imageIconStyle = d2graph.Style{}
				}
			}
		} else {
			icon, err := url.Parse(f.Primary().Value.ScalarString())
			if err != nil {
				c.errorf(f.Primary().Value, "bad icon url %#v: %s", f.Primary().Value.ScalarString(), err)
				return
			}
			attrs.Icon = icon
			hasPrimary = true
			if edge != nil {
				edge.IconShape = nil
				edge.IconLabel = nil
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
		case "label":
			if edge == nil {
				if !c.isImplicitField(child) {
					c.errorf(fieldErrorNode(child), "icon.label is only supported on connections")
					continue
				}
				if child.Primary() != nil && child.Composite == nil {
					if _, ok := child.Primary().Value.(*d2ast.Null); ok {
						continue
					}
					if err := d2target.ValidateConnectionIconLabel(child.Primary().Value.ScalarString()); err == nil {
						continue
					} else {
						c.errorf(child.Primary().Value, "%s", err)
						continue
					}
				}
				c.errorf(fieldErrorNode(child), "connection icon.label requires a single value")
				continue
			}
			if child.Primary() == nil || child.Composite != nil {
				c.errorf(fieldErrorNode(child), "connection icon.label requires a single value")
				continue
			}
			if !c.acceptIconSource(edge, child.Primary()) {
				continue
			}
			if _, ok := child.Primary().Value.(*d2ast.Null); ok {
				edge.IconLabel = nil
				continue
			}
			if hasPrimary && !f.PrimaryImplicit() && !child.Implicit() {
				c.errorf(fieldErrorNode(child), "connection icon cannot specify both an image URL and a label")
				continue
			}
			labelText := child.Primary().Value.ScalarString()
			if err := d2target.ValidateConnectionIconLabel(labelText); err != nil {
				c.errorf(child.Primary().Value, "%s", err)
				continue
			}
			if hasPrimary && !f.PrimaryImplicit() && child.Implicit() {
				// Explicit image URL takes precedence over an implicit icon.label.
				continue
			}
			attrs.Icon = nil
			edge.IconLabel = &d2graph.Scalar{Value: labelText, MapKey: child.PrimarySourceKey()}
			c.markImplicitScalar(edge.IconLabel, c.isImplicitPrimary(child))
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
				keyword := d2ast.Keyword(style.Name)
				if edge == nil && keyword == "animated" && c.isImplicitPrimary(style) && style.Primary() != nil && style.Composite == nil {
					value := style.Primary().Value.ScalarString()
					if !strings.EqualFold(value, "true") && !strings.EqualFold(value, "false") {
						if _, err := d2graph.ParseConnectionIconAnimation(value); err == nil {
							// Connection icon cadences (e.g. 2/s, 200ms) do not apply to shape icons.
							continue
						}
					}
				}
				if edge != nil && !isNull && (keyword == "fill" || keyword == "stroke" || keyword == "font-color") {
					c.compileStyleFieldTargets(style, &edge.IconStyle)
					continue
				}
				if edge == nil || keyword != "animated" {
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
