package d2compiler

import (
	"net/url"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func hasImageSource(icon *url.URL) bool {
	if icon == nil {
		return false
	}
	if icon.Scheme != "" || icon.Opaque != "" || icon.Host != "" || icon.RawQuery != "" || icon.Fragment != "" || icon.ForceQuery {
		return true
	}
	return strings.TrimSpace(icon.Path) != ""
}

func (c *compiler) validateImageSource(obj *d2graph.Object, m *d2ir.Map) {
	if obj.Shape.Value != d2target.ShapeImage || hasImageSource(obj.Icon) {
		return
	}
	// Point to the object declaration even when a class supplied the shape.
	var location d2ast.Node
	if icon := m.GetField(d2ast.FlatUnquotedString("icon")); icon != nil && icon.Primary() != nil {
		location = fieldErrorNode(icon)
	} else if shape := m.GetField(d2ast.FlatUnquotedString("shape")); shape != nil {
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

func (c *compiler) compileImageShapeOptions(obj *d2graph.Object, entries []shapeOptionEntry) {
	var source *url.URL
	for _, entry := range entries {
		shape := entry.field
		options := shape.Map()
		if edges := options.Edges; len(edges) != 0 {
			c.errorf(edges[0].LastRef().AST(), "image shape options cannot contain connections")
			continue
		}
		if options.HasClearedField("src") {
			source = nil
		}
		if options.HasClearedField("fit") {
			obj.ImageFit = ""
		}
		if options.HasClearedField("position") {
			obj.ImagePosition = ""
		}
		for _, option := range options.Fields {
			if c.stopped() {
				return
			}
			name := strings.ToLower(option.Name.ScalarString())
			if !option.Name.IsUnquoted() || (name != "src" && name != "fit" && name != "position") {
				if isImplicitShapeOption(entry, option) {
					continue
				}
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
				if _, ok := scalar.(*d2ast.Null); ok {
					source = nil
					continue
				}
				parsed, err := url.Parse(value)
				if err != nil {
					c.errorf(scalar, "bad image shape.src URL %q: %s", value, err)
				} else if strings.TrimSpace(value) == "" {
					c.errorf(scalar, "image shape.src requires an image URL or file path")
				} else {
					source = parsed
				}
			case "fit":
				if _, ok := scalar.(*d2ast.Null); ok {
					obj.ImageFit = ""
					continue
				}
				fit := d2target.ImageFit(strings.ToLower(value))
				if fit == "" || !fit.Valid() {
					c.errorf(scalar, "image shape.fit must be contain, cover, fill, none, or scale-down")
				} else {
					obj.ImageFit = fit
				}
			case "position":
				if _, ok := scalar.(*d2ast.Null); ok {
					obj.ImagePosition = ""
					continue
				}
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
