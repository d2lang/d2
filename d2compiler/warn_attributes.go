package d2compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func (c *compiler) warnConnectionAttributes(edge *d2graph.Edge) {
	if !edge.SrcArrow {
		c.warnUnmarkedEnd("source", edge.SrcArrowhead)
	}
	if !edge.DstArrow {
		c.warnUnmarkedEnd("target", edge.DstArrowhead)
	}

	if c.directLiteralSetting(edge.WidthAttr) != nil && !edge.IsLostSequenceMessage() {
		width, _ := strconv.Atoi(edge.WidthAttr.Value)
		if width != 0 {
			c.warnAt("inapplicable-edge-attribute", edge.WidthAttr.MapKey.Range, connectionWidthWarning(edge, width))
		}
	}
	if c.directLiteralSetting(&edge.Shape) != nil && edge.Shape.Value != string(d2target.NoArrowhead) {
		help := "Use shape on an endpoint object to change the object's outline."
		_, marker := d2target.Arrowheads[edge.Shape.Value]
		icon := slices.Contains(d2target.ConnectionIconShapes, edge.Shape.Value)
		switch {
		case marker && icon:
			help = "Set shape on a marked arrowhead or use icon.shape for a connection icon."
		case marker:
			help = "Set shape on a marked source-arrowhead or target-arrowhead."
		case icon:
			help = "Use icon.shape for a connection icon."
		}
		c.warnAt("inapplicable-edge-attribute", edge.Shape.MapKey.Range, "D2 ignores shape on the connection body. "+help)
	}
	for _, prop := range []struct {
		name string
		s    *d2graph.Scalar
		help string
	}{
		{"style.shadow", edge.Style.Shadow, "Set it on a shape to draw a shadow."},
		{"style.multiple", edge.Style.Multiple, "Set it on a shape to draw stacked copies."},
		{"style.fill-pattern", edge.Style.FillPattern, "Set it on a shape to draw a fill pattern."},
		{"style.fill-pattern.color", edge.Style.FillPatternColor, "Set it on a shape with a dots or lines fill pattern."},
	} {
		if c.directLiteralSetting(prop.s) == nil {
			continue
		}
		value := strings.ToLower(prop.s.Value)
		set, err := strconv.ParseBool(value)
		if value != "none" && value != "" && (err != nil || set) {
			c.warnAt("inapplicable-edge-attribute", prop.s.MapKey.Range, fmt.Sprintf("Connections do not display %s. %s", prop.name, prop.help))
		}
	}
}

func (c *compiler) warnUnmarkedEnd(end string, attrs *d2graph.Attributes) {
	if attrs == nil || attrs.Shape.Value == string(d2target.NoArrowhead) {
		return
	}
	if c.directLiteralSetting(&attrs.Shape) != nil {
		c.warnAt("arrowhead-on-unmarked-end", attrs.Shape.MapKey.Range, fmt.Sprintf("The %s end has no arrowhead to draw shape %q. Add an arrow at this end or style a marked end.", end, attrs.Shape.Value))
	}
	if c.directLiteralSetting(attrs.Style.Filled) != nil {
		if filled, _ := strconv.ParseBool(attrs.Style.Filled.Value); filled {
			c.warnAt("arrowhead-on-unmarked-end", attrs.Style.Filled.MapKey.Range, fmt.Sprintf("The %s end has no arrowhead to fill. Add an arrow at this end or style a marked end.", end))
		}
	}
}

// A cross with positive width normally stops before the receiving actor.
// A lifetime boundary must receive the message to start or end its lane.
func connectionWidthWarning(edge *d2graph.Edge, width int) string {
	from, to := edge.SequenceEndpoints()
	if event := to.SequenceLifetimeEvent(); event != "" && width > 0 {
		head, key := edge.DstArrowhead, "target-arrowhead"
		if edge.SrcArrow {
			head, key = edge.SrcArrowhead, "source-arrowhead"
		}
		if head != nil && head.Shape.Value == string(d2target.CrossArrowhead) {
			actor := to.Parent.AbsID()
			help := fmt.Sprintf("Target %s to show a lost message, or remove width and %s.shape to show delivery.", actor, key)
			if from.SequenceDiagramActor() == to.Parent {
				help = fmt.Sprintf("A self-call cannot be lost. Remove width and %s.shape to show delivery.", key)
			}
			effect := "ends"
			if event == "create" {
				effect = "starts"
			}
			return fmt.Sprintf("D2 ignores width because %s.%s %s the lifeline. %s", actor, event, effect, help)
		}
	}
	if width > 0 && width <= 15 {
		return fmt.Sprintf("D2 ignores width on a connection. Use style.stroke-width: %d to change line thickness.", width)
	}
	return "D2 ignores width on a connection. Set style.stroke-width to a value from 0 to 15 to change line thickness."
}
