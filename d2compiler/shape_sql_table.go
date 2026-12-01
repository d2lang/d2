package d2compiler

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func (c *compiler) compileSQLTableShapeOptions(obj *d2graph.Object, entries []shapeOptionEntry) {
	var key *d2ir.Field
	var keyImplicit bool
	for _, entry := range entries {
		shape := entry.field
		options := shape.Map()
		if len(options.Edges) > 0 {
			c.errorf(options.Edges[0].LastRef().AST(), "sql-table shape options cannot contain connections")
			continue
		}
		for _, option := range options.Fields {
			if c.stopped() {
				return
			}
			if option.Name.IsUnquoted() && strings.EqualFold(option.Name.ScalarString(), "primary-key") {
				key = option
				keyImplicit = isImplicitShapeOption(entry, option)
			} else if isImplicitShapeOption(entry, option) {
				continue
			} else {
				c.errorf(fieldErrorNode(option), "unknown sql-table shape option %q", option.Name.ScalarString())
			}
		}
	}
	if key == nil {
		return
	}

	array, ok := key.Composite.(*d2ir.Array)
	if !ok || key.Primary() != nil || len(array.Values) == 1 {
		c.errorf(fieldErrorNode(key), "shape.primary-key must be an empty array or an array of at least two column names")
		return
	}
	if len(array.Values) == 0 {
		// An explicit empty list overrides an inherited primary key.
		return
	}

	columns := make(map[string]int, len(obj.SQLTable.Columns))
	for index, column := range obj.SQLTable.Columns {
		if c.stopped() {
			return
		}
		if column.HasConstraint(d2target.SQLConstraintPrimaryKey) {
			if keyImplicit {
				return
			}
			c.errorf(fieldErrorNode(key), "shape.primary-key cannot be used with a primary-key constraint on column %q", column.Name.Label)
			return
		}
		columns[strings.ToLower(column.Name.Label)] = index
	}

	seen := make(map[int]bool, len(array.Values))
	primaryKey := make([]int, 0, len(array.Values))
	for _, value := range array.Values {
		if c.stopped() {
			return
		}
		scalar, ok := value.(*d2ir.Scalar)
		if !ok || scalar.Value == nil {
			c.errorf(value.AST(), "shape.primary-key entries must be column names")
			return
		}
		if _, isNull := scalar.Value.(*d2ast.Null); isNull {
			c.errorf(scalar.Value, "shape.primary-key entries must be column names")
			return
		}
		name := scalar.Value.ScalarString()
		index, found := columns[strings.ToLower(name)]
		if !found {
			c.errorf(scalar.Value, "column %q in shape.primary-key does not exist", name)
			return
		}
		if seen[index] {
			c.errorf(scalar.Value, "column %q appears more than once in shape.primary-key", name)
			return
		}
		seen[index] = true
		primaryKey = append(primaryKey, index)
	}
	obj.SQLTable.PrimaryKey = primaryKey
}
