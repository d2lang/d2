package d2oracle

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/gridmap"
)

func gridCellFit(obj *d2graph.Object, key string) bool {
	s := obj.GridSizing
	return s != nil && (key == "width" && s.FitWidth || key == "height" && s.FitHeight)
}

// A list can determine a grid dimension. Its key is retained for diagnostics,
// but editing the count must leave the sizing policy intact.
func gridTrackList(dimension *d2graph.Scalar) bool {
	if dimension == nil || dimension.MapKey == nil || dimension.MapKey.Key == nil {
		return false
	}
	name := dimension.MapKey.Key.Last().ScalarString()
	return strings.EqualFold(name, "widths") || strings.EqualFold(name, "heights")
}

func mappedGridCell(obj *d2graph.Object) bool {
	if obj.Parent == nil || obj.Parent.GridMap == nil {
		return false
	}
	_, mapped := obj.Parent.GridMap[gridmap.Fold(obj.IDVal)]
	return mapped // Ports and fixed-position objects have no slots.
}

// A grid map declares its cells using synthetic references. Ordinary key
// edits update labels and connections, but the declaration lives in the block.
func editGridCell(baseAST *d2ast.Map, obj *d2graph.Object, replacement d2ast.String) error {
	owner := obj.Parent
	area := owner.GridMap[gridmap.Fold(obj.IDVal)]
	key := owner.GridRows.MapKey
	if !isWriteableASTKey(baseAST, key) || key.Value.BlockString == nil || strings.Contains(key.Value.BlockString.Value, "${") {
		return fmt.Errorf("cannot edit a cell in a shared or computed grid map: %w", OutsideScopeError{})
	}
	block := key.Value.BlockString
	token := "_"
	if replacement != nil {
		name := replacement.ScalarString()
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "|\r\n") || strings.Contains(name, "${") {
			return fmt.Errorf("invalid grid cell name %q", name)
		}
		token = d2format.Format(replacement)
		if _, err := gridmap.CellName(token, block.Range); err != nil || token == "_" {
			token = d2format.Format(d2ast.FlatDoubleQuotedString(name))
		}
	} else if len(owner.GridMap) == 1 {
		// An all-hole map is invalid. Clear the placement while retaining
		// the grid's other options and masking any inherited map.
		key.Value = d2ast.MakeValueBox(&d2ast.Null{})
		return nil
	}

	// The compiler already resolved equivalent spellings and validated the
	// rectangle. Replace its slots without re-parsing every ID in the grid.
	lines := strings.Split(block.Value, "\n")
	row := 0
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		row++
		if row <= area.Row || row > area.Row+area.Rows {
			continue
		}
		var out strings.Builder
		for col := 0; line != ""; col++ {
			raw, rest, err := gridmap.NextCell(line)
			if err != nil {
				return err
			}
			if col != 0 {
				out.WriteByte(' ')
			}
			if col >= area.Column && col < area.Column+area.Columns {
				raw = token
			}
			out.WriteString(raw)
			line = strings.TrimLeftFunc(rest, unicode.IsSpace)
		}
		lines[i] = out.String()
	}
	block.Value = strings.Join(lines, "\n")
	return nil
}

// writeableReferences drops references that have no key in the source, such as
// those that a grid map makes to its cells. It keeps connections.
func writeableReferences(obj *d2graph.Object, baseAST *d2ast.Map) (refs []d2graph.Reference) {
	for _, ref := range obj.References {
		if isWriteableASTKey(baseAST, ref.MapKey) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// GetWriteableRefs only returns declarations. A local map also declares
// each endpoint, so its local connections are safe to edit alongside it.
func canEditReferences(obj *d2graph.Object, baseAST *d2ast.Map) bool {
	if !mappedGridCell(obj) {
		return len(GetWriteableRefs(obj, baseAST)) == len(obj.References)
	}
	for _, ref := range obj.References {
		if ref.ScopeAST != baseAST || ref.Key.Range.Path != baseAST.Range.Path {
			return false
		}
	}
	return true
}

// freeGridCells writes a key for each cell that only the map of the grid names,
// so that it can leave the grid like the others, and clears the map. It returns
// g if the grid has no map of its own.
func freeGridCells(g *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, grid *d2graph.Object) (*d2graph.Graph, error) {
	if grid.GridMap == nil || !isWriteableASTKey(baseAST, grid.GridRows.MapKey) || len(boardPath) > 0 && !canEditReferences(grid, baseAST) {
		return g, nil
	}
	i := slices.IndexFunc(grid.References, func(ref d2graph.Reference) bool {
		return len(ref.MapKey.Edges) == 0 && isWriteableASTKey(baseAST, ref.MapKey)
	})
	if i < 0 {
		return g, nil
	}
	ref := grid.References[i]
	scope, path, cursor := ref.Scope, ref.Key.Path[:ref.KeyPathIndex+1], d2ast.MapNode(ref.MapKey)
	if len(path) == len(ref.Key.Path) && ref.MapKey.Value.Map != nil {
		scope, path, cursor = ref.MapKey.Value.Map, nil, nil
	}
	for _, cell := range grid.ChildrenArray {
		if mappedGridCell(cell) && len(writeableReferences(cell, baseAST)) == 0 {
			key := &d2ast.Key{Key: cloneKey(&d2ast.KeyPath{Path: path}), Range: d2ast.MakeRange(",1:0:0-1:0:0")}
			key.Key.Path = append(key.Key.Path, d2ast.MakeValueBox(d2ast.RawString(cell.IDVal, true)).StringBox())
			scope.InsertAfter(cursor, key)
			cursor = key
		}
	}
	grid.GridRows.MapKey.Value = d2ast.MakeValueBox(&d2ast.Null{})
	if len(boardPath) > 0 && !ReplaceBoardNode(g.AST, baseAST, boardPath) {
		return nil, fmt.Errorf("board %v AST not found", boardPath)
	}
	return recompile(g)
}
