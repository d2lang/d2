package d2compiler

import (
	"net/url"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func (c *compiler) validateImageSource(obj *d2graph.Object, m *d2ir.Map) {
	if obj.Shape.Value != d2target.ShapeImage || obj.Icon != nil {
		return
	}
	// Point to the object declaration even when a class supplied the shape.
	var location d2ast.Node
	if shape := m.GetField(d2ast.FlatUnquotedString("shape")); shape != nil {
		location = fieldErrorNode(shape)
	} else if class := m.GetField(d2ast.FlatUnquotedString("class")); class != nil {
		location = fieldErrorNode(class)
	} else if obj.Shape.MapKey != nil {
		location = obj.Shape.MapKey
	}
	if location != nil {
		c.errorf(location, `image shape requires "shape.src" or "icon"`)
	}
}

func (c *compiler) compileImageShapeOptions(obj *d2graph.Object, fields []*d2ir.Field) {
	var source *url.URL
	for _, shape := range fields {
		if edges := shape.Map().Edges; len(edges) != 0 {
			c.errorf(edges[0].LastRef().AST(), "image shape options cannot contain connections")
			continue
		}
		for _, option := range shape.Map().Fields {
			if c.stopped() {
				return
			}
			name := strings.ToLower(option.Name.ScalarString())
			if !option.Name.IsUnquoted() || (name != "src" && name != "fit" && name != "position") {
				c.errorf(fieldErrorNode(option), "unknown image shape option %q", option.Name.ScalarString())
				continue
			}
			if option.Primary() == nil || option.Composite != nil {
				c.errorf(fieldErrorNode(option), "image shape.%s requires a single value", name)
				continue
			}
			scalar := option.Primary().Value
			value := scalar.ScalarString()
			switch name {
			case "src":
				parsed, err := url.Parse(value)
				if err != nil {
					c.errorf(scalar, "bad image shape.src URL %q: %s", value, err)
				} else if strings.TrimSpace(value) == "" {
					c.errorf(scalar, "image shape.src requires an image URL or file path")
				} else {
					source = parsed
				}
			case "fit":
				fit := d2target.ImageFit(strings.ToLower(value))
				if fit == "" || !fit.Valid() {
					c.errorf(scalar, "image shape.fit must be contain, cover, fill, none, or scale-down")
				} else {
					obj.ImageFit = fit
				}
			case "position":
				position := d2target.ImagePosition(strings.ToLower(value))
				if _, _, ok := position.Alignment(); position == "" || !ok {
					c.errorf(scalar, "image shape.position must be center or a top, center, or bottom anchor such as top-left")
				} else {
					obj.ImagePosition = position
				}
			}
		}
	}
	if source != nil {
		obj.Icon = source
	}
}
