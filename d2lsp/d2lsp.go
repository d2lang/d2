// d2lsp contains functions useful for IDE clients
package d2lsp

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/d2key"
	"github.com/d2lang/d2/internal/memfs"
)

func GetRefRanges(path string, fs map[string]string, boardPath []string, key string) (ranges []d2ast.Range, importRanges []d2ast.Range, _ error) {
	m, err := getBoardMap(path, fs, boardPath)
	if err != nil {
		return nil, nil, err
	}

	mk, err := d2parser.ParseMapKey(key)
	if err != nil {
		return nil, nil, err
	}
	arrayQuery := mk.HasEndpointArray()
	mk, err = d2key.QueryKey(mk, d2ir.DefaultMaxEdgeExpansion)
	if err != nil {
		return nil, nil, err
	}
	if mk.Key == nil && len(mk.Edges) == 0 {
		return nil, nil, fmt.Errorf(`"%s" is invalid`, key)
	}

	board := m
	var f *d2ir.Field
	if mk.Key != nil {
		for _, p := range mk.Key.Path {
			if m == nil {
				return nil, nil, nil
			}
			f = m.GetField(p.Unbox())
			if f == nil {
				return nil, nil, nil
			}
			m = f.Map()
		}
	}

	uses := board.IndexEndpointReferences()
	seen := make(map[d2ast.Range]bool)
	appendRange := func(dst *[]d2ast.Range, node d2ast.Node, shared bool) {
		r := node.GetRange()
		if arrayQuery || shared {
			// Several pairs can share a single spelling or import site.
			if seen[r] {
				return
			}
			seen[r] = true
		}
		*dst = append(*dst, r)
	}

	if len(mk.Edges) > 0 {
		if m == nil {
			return nil, nil, nil
		}
		eids := d2ir.NewEdgeIDs(mk)
		var edges []*d2ir.Edge
		for _, eid := range eids {
			edges = append(edges, m.GetEdges(eid, nil, nil)...)
		}
		if len(edges) == 0 {
			return nil, nil, nil
		}
		for _, edge := range edges {
			for _, ref := range edge.References {
				appendRange(&ranges, ref.AST(), ref.Context().ArrayKey != nil || len(uses[edge]) > 0)
			}
			for _, use := range uses[edge] {
				appendRange(&ranges, use, true)
			}
			if edge.ImportAST() != nil {
				appendRange(&importRanges, edge.ImportAST(), false)
			}
		}
	} else {
		for _, ref := range f.References {
			appendRange(&ranges, ref.AST(), ref.Context().ArrayKey != nil || len(uses[f]) > 0)
		}
		for _, use := range uses[f] {
			appendRange(&ranges, use, true)
		}
		if f.ImportAST() != nil {
			appendRange(&importRanges, f.ImportAST(), false)
		}
	}
	return ranges, importRanges, nil
}

func getBoardMap(path string, fs map[string]string, boardPath []string) (*d2ir.Map, error) {
	if _, ok := fs[path]; !ok {
		return nil, fmt.Errorf(`"%s" not found`, path)
	}
	r := strings.NewReader(fs[path])
	ast, err := d2parser.Parse(path, r, nil)
	if err != nil {
		return nil, err
	}

	mfs, err := memfs.New(fs)
	if err != nil {
		return nil, err
	}

	m, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{
		FS: mfs,
	})
	if err != nil {
		return nil, err
	}

	m = m.FindBoardRoot(boardPath)
	if m == nil {
		return nil, fmt.Errorf(`board "%v" not found`, boardPath)
	}
	return m, nil
}

func GetBoardAtPosition(text string, pos d2ast.Position) ([]string, error) {
	r := strings.NewReader(text)
	pos.Byte = -1
	ast, err := d2parser.Parse("", r, nil)
	// The partial AST can still identify the board in an unfinished diagram.
	return getBoardPathAtPosition(ast, nil, "", pos), err
}

// Keep a pending board kind until its name appears. They can be in the same
// dotted key or in separate maps. Only complete kind/name pairs form a path.
func getBoardPathAtPosition(m *d2ast.Map, path []string, kind string, pos d2ast.Position) []string {
	if m == nil {
		return path
	}
	for _, n := range m.Nodes {
		mk := n.MapKey
		if mk == nil || mk.Key == nil || len(mk.Key.Path) == 0 || len(mk.Edges) != 0 || mk.Value.Map == nil {
			continue
		}
		r := mk.Value.Map.Range
		if pos.Before(r.Start) || !pos.Before(r.End) {
			continue
		}
		for _, part := range mk.Key.Path {
			if kind == "" {
				kind = d2ast.Keyword(part.Unbox())
				if _, ok := d2ast.BoardKeywords[kind]; !ok {
					// Board keywords inside an ordinary shape are shape names.
					return path
				}
			} else {
				path = append(path, kind, part.ScalarString())
				kind = ""
			}
		}
		return getBoardPathAtPosition(mk.Value.Map, path, kind, pos)
	}
	return path
}
