package d2compiler

import (
	"strconv"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/gridmap"
	"github.com/d2lang/util-go/go2"
)

const mixedGridPlacement = "grid-map cannot be combined with grid-rows or grid-columns. The map determines both dimensions."

// A local map supplies both axes. It supersedes default counts and
// flow while preserving inherited spacing. Equal-priority placements
// still conflict, regardless of which spelling was compiled first.
func (c *compiler) mapConflictsWithCounts(obj *d2graph.Object, f *d2ir.Field) bool {
	priority := gridSource(false, f.Primary().FromGlob())
	return obj.GridRows != nil && priority >= c.gridDefaults[obj.GridRows] ||
		obj.GridColumns != nil && priority >= c.gridDefaults[obj.GridColumns]
}

func (c *compiler) compileGridMap(obj *d2graph.Object, f *d2ir.Field) {
	if obj.GridMap == nil && c.mapConflictsWithCounts(obj, f) {
		c.errorf(fieldErrorNode(f), mixedGridPlacement)
		return
	}

	var block *d2ast.BlockString
	if f.Primary() != nil {
		block, _ = f.Primary().Value.(*d2ast.BlockString)
	}
	if block == nil || f.Composite != nil {
		c.errorf(fieldErrorNode(f), "grid-map expects a block of cell names between | delimiters")
		return
	}
	// A spread or glob can reuse the same large, sparse block many times.
	m, seen := c.gridMaps[block]
	if !seen {
		var err error
		m, err = gridmap.Parse(block)
		if c.gridMaps == nil {
			c.gridMaps = make(map[*d2ast.BlockString]*gridmap.Map)
		}
		c.gridMaps[block] = m
		if err != nil {
			c.errorf(block, "%s", err)
			return
		}
	}
	if m == nil {
		return
	}

	// Normal grid detection, nesting, and serialization still see a fixed
	// grid. The map determines placement independently of declaration order.
	key := f.PrimarySourceKey()
	obj.GridRows = &d2graph.Scalar{Value: strconv.Itoa(m.Rows), MapKey: key}
	obj.GridColumns = &d2graph.Scalar{Value: strconv.Itoa(m.Columns), MapKey: key}
	obj.GridRowsFirst = go2.Pointer(true)
	if f.Primary().FromGlob() {
		if c.gridDefaults == nil {
			c.gridDefaults = make(map[*d2graph.Scalar]gridPriority)
		}
		c.gridDefaults[obj.GridRows] = gridGlob
		c.gridDefaults[obj.GridColumns] = gridGlob
	}
	obj.GridMap = make(map[string]d2graph.GridArea, len(m.Areas))
	for _, a := range m.Areas {
		obj.GridMap[gridmap.Fold(a.Name.ScalarString())] = d2graph.GridArea{
			Row: a.Row, Column: a.Column, Rows: a.Rows, Columns: a.Columns,
		}
	}
}

// Validate after compiling edges and overrides, since either can change the
// set of direct children. Only direct grid cells need positions in the map.
func (c *compiler) validateGridMap(obj *d2graph.Object) {
	key := obj.GridRows.MapKey
	if obj.IsSequenceDiagram() || obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass {
		c.errorf(key, "grid-map cannot be used with shape %q", obj.Shape.Value)
		return
	}
	placed := 0
	for _, child := range obj.ChildrenArray {
		if c.stopped() {
			return
		}
		_, mapped := obj.GridMap[gridmap.Fold(child.IDVal)]
		if child.IsConstantNear() || child.Port != nil {
			if mapped {
				c.errorf(key, "grid-map cannot position %s because it is a port or has a fixed near position", child.ID)
				return
			}
			continue
		}
		if !mapped {
			if len(child.References) > 0 && child.References[0].MapKey != nil {
				key = child.References[0].MapKey
			}
			c.errorf(key, "grid-map has no position for %s. Add it to the map or move it outside this grid.", child.ID)
			return
		}
		placed++
	}
	if placed != len(obj.GridMap) {
		c.errorf(key, "grid-map names a missing cell. Remove its name from the map or restore the object.")
	}
}
