package d2compiler

import (
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// Resolve lists only after overrides, maps and explicit counts have settled.
// A sizing keyword never influences placement. A list supplies a missing count.
func (c *compiler) compileGridSizing(obj *d2graph.Object, widths, heights, padding *d2ir.Field) {
	if widths == nil && heights == nil && padding == nil {
		return
	}
	s := &d2graph.GridSizing{}
	s.Widths = c.compileGridTracks(widths, "widths", "columns", &obj.GridColumns)
	s.Heights = c.compileGridTracks(heights, "heights", "rows", &obj.GridRows)
	if padding != nil {
		value := padding.Primary().Value
		if obj.Parent == nil {
			c.errorf(value, "layout.padding requires a named grid. Use --pad for space around the entire diagram")
		} else if n, err := strconv.ParseUint(value.ScalarString(), 10, 31); err != nil {
			c.errorf(value, "layout.padding must be a non-negative integer")
		} else {
			s.Padding = new(int(n))
		}
	}
	obj.GridSizing = s
	if c.authored != nil && (len(s.Widths) > 1 || len(s.Heights) > 1) {
		c.recordGridLists(obj, widths, heights)
	}
}

func (c *compiler) compileGridTracks(f *d2ir.Field, name, dimension string, count **d2graph.Scalar) d2graph.GridTracks {
	if f == nil {
		return nil
	}
	value := f.Primary().Value
	raw := strings.TrimSpace(value.ScalarString())
	switch {
	case strings.EqualFold(raw, "auto"):
		return nil
	case strings.EqualFold(raw, "equal"):
		return d2graph.GridTracks{1}
	case strings.EqualFold(raw, "fit"):
		return d2graph.GridTracks{0}
	}
	var shares d2graph.GridTracks
	var divisor int
	for word := range strings.FieldsSeq(raw) {
		if len(shares) == d2graph.MaxGridDimension {
			c.errorf(value, "layout.%s exceeds the maximum of %d %s", name, d2graph.MaxGridDimension, dimension)
			return nil
		}
		if strings.EqualFold(word, "fit") {
			shares = append(shares, 0)
			continue
		}
		n, err := strconv.ParseUint(word, 10, 31)
		if err != nil || n == 0 {
			c.errorf(value, "layout.%s entry %d must be a positive integer or fit, got %q", name, len(shares)+1, word)
			return nil
		}
		shares = append(shares, int(n))
		for a := int(n); a != 0; {
			divisor, a = a, divisor%a
		}
	}
	if len(shares) < 2 {
		c.errorf(value, "layout.%s expects auto, equal, fit or a space-separated list. Use %s for a single count", name, dimension)
		return nil
	}
	if divisor > 1 {
		for i := range shares {
			shares[i] /= divisor
		}
	}
	if *count == nil {
		*count = &d2graph.Scalar{Value: strconv.Itoa(len(shares)), MapKey: f.PrimarySourceKey()}
	} else if n, _ := strconv.Atoi((*count).Value); len(shares) != n {
		if n == 1 {
			dimension = strings.TrimSuffix(dimension, "s")
		}
		c.errorf(value, "layout.%s has %d entries for %d %s. Specify one entry per track", name, len(shares), n, dimension)
		return nil
	}
	return shares
}

// Check cells after their parent has received all grid declarations, including
// classes and counts written after the children.
func (c *compiler) compileCellDimension(obj *d2graph.Object, attr **d2graph.Scalar, name string) {
	v := *attr
	if v == nil {
		return
	}
	if v.Value != "fit" {
		if obj.Parent.IsGridDiagram() && strings.HasPrefix(v.Value, "-") {
			if n, _ := strconv.Atoi(v.Value); n < 0 {
				c.errorf(v.MapKey, "%s must be a non-negative integer: %#v", name, v.Value)
			}
		}
		return
	}
	// Fit is a placement instruction. Keep pixel attributes numeric so intrinsic
	// measurement (including icons, tables and nested layouts) is unchanged.
	*attr = nil
	if !obj.Parent.IsGridDiagram() || obj.Port != nil || obj.IsConstantNear() {
		if !c.isImplicitScalar(v) {
			c.errorf(v.MapKey, "%s: fit can only be used on a grid cell", name)
		}
		return
	}
	if obj.GridSizing == nil {
		obj.GridSizing = &d2graph.GridSizing{}
	}
	if name == "width" {
		obj.GridSizing.FitWidth = true
	} else {
		obj.GridSizing.FitHeight = true
	}
}

// Ordinary grids can continue along the flow axis. A list on that axis
// explicitly specifies every track, so adding a track would lose a constraint.
func (c *compiler) validateGridOverflow(obj *d2graph.Object, capacity int) {
	tracks, name := obj.GridSizing.Heights, "heights"
	if obj.GridRowsFirst != nil && !*obj.GridRowsFirst {
		tracks, name = obj.GridSizing.Widths, "widths"
	}
	if len(tracks) < 2 {
		return
	}
	for _, child := range obj.ChildrenArray {
		if child.Port != nil || child.IsConstantNear() {
			continue
		}
		capacity--
		if capacity < 0 {
			c.errorf(obj.Layout.MapKey, "grid has more cells than layout.%s allows. Add another entry or change the grid dimensions", name)
			return
		}
	}
}
