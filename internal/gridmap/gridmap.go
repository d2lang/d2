// Package gridmap parses explicit layouts shared by the compiler and formatter.
package gridmap

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

const (
	MaxDimension = 10_000
	MaxCells     = 1_000_000
)

// Map lists the nonempty areas in order of first occurrence.
type Map struct {
	Rows, Columns int
	Areas         []Area
}

// Area occupies a rectangle starting at a zero-based row and column.
type Area struct {
	Name          d2ast.String
	Row, Column   int
	Rows, Columns int
}

// Parse interprets an untagged layout.map block. The block parser removes
// indentation, so use its range and report logical cell positions in errors.
func Parse(block *d2ast.BlockString) (*Map, error) {
	return parse(block, nil)
}

// collect receives the original spellings, including quotes, only when
// formatting. Compilation needs no dense cell matrix, even for sparse grids.
func parse(block *d2ast.BlockString, collect func(column int, raw string)) (*Map, error) {
	if block == nil {
		return nil, fmt.Errorf("layout.map requires an untagged block")
	}
	fail := func(format string, args ...any) (*Map, error) {
		return nil, fmt.Errorf("layout.map "+format, args...)
	}
	if block.Tag != "" && !(block.ImplicitTag && block.Tag == "md") {
		return fail("requires an untagged block, found tag %q", block.Tag)
	}

	m := &Map{}
	byName := make(map[string]int)
	// Spans repeat spellings. Cache up to one row's worth to avoid parsing
	// the same quoted key and allocating a new AST node for every slot.
	bySpelling := make(map[string]int)
	var counts []int
	for line := range strings.SplitSeq(block.Value, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m.Rows == MaxDimension {
			return fail("exceeds the maximum of %d rows", MaxDimension)
		}
		if (m.Rows+1)*m.Columns > MaxCells {
			return fail("exceeds the limit of %d cells", MaxCells)
		}
		columns := 0
		for line != "" {
			if columns == MaxDimension {
				return fail("row %d exceeds the maximum of %d columns", m.Rows+1, MaxDimension)
			}
			raw, rest, err := NextCell(line)
			if err != nil {
				return fail("row %d, column %d: %v", m.Rows+1, columns+1, err)
			}
			line = strings.TrimLeftFunc(rest, unicode.IsSpace)
			column := columns
			columns++
			if collect != nil {
				collect(column, raw)
			}
			if raw == "_" {
				continue
			}
			i, ok := bySpelling[raw]
			if !ok {
				name, err := CellName(raw, block.Range)
				if err != nil {
					return fail("row %d, column %d: %v", m.Rows+1, columns, err)
				}
				id := Fold(name.ScalarString())
				i, ok = byName[id]
				if !ok {
					i = len(m.Areas)
					byName[id] = i
					m.Areas = append(m.Areas, Area{Name: name, Row: m.Rows, Column: column})
					counts = append(counts, 0)
				}
				if len(bySpelling) < MaxDimension {
					bySpelling[raw] = i
				}
			}
			a := &m.Areas[i]
			left := min(a.Column, column)
			a.Columns = max(a.Column+a.Columns, column+1) - left
			a.Column = left
			a.Rows = m.Rows + 1 - a.Row
			counts[i]++
		}
		if m.Rows == 0 {
			m.Columns = columns
		} else if m.Columns != columns {
			return fail("row %d has a different length (expected %d, got %d)", m.Rows+1, m.Columns, columns)
		}
		m.Rows++
	}
	if len(m.Areas) == 0 {
		return fail("must contain at least one named cell")
	}
	// Each occurrence owns exactly one slot. The occupied count equals the
	// bounding rectangle's area if and only if the rectangle has no holes.
	for i, a := range m.Areas {
		if a.Rows*a.Columns != counts[i] {
			return fail("area %q must form a single rectangle (row %d, column %d)", a.Name.ScalarString(), a.Row+1, a.Column+1)
		}
	}
	return m, nil
}

// NextCell splits the first cell from a nonempty string starting at a cell.
func NextCell(s string) (raw, rest string, err error) {
	quote := s[0]
	if quote != '"' && quote != '\'' {
		if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
			return s[:i], s[i:], nil
		}
		return s, "", nil
	}
	for i := 1; i < len(s); i++ {
		if quote == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] != quote {
			continue
		}
		if quote == '\'' && i+1 < len(s) && s[i+1] == quote {
			i++
			continue
		}
		rest = s[i+1:]
		if r, _ := utf8.DecodeRuneInString(rest); rest != "" && !unicode.IsSpace(r) {
			return "", "", fmt.Errorf("expected whitespace after quoted name")
		}
		return s[:i+1], rest, nil
	}
	return "", "", fmt.Errorf("unterminated quoted name")
}

// CellName decodes a nonempty cell token from NextCell, excluding the empty slot _.
func CellName(raw string, at d2ast.Range) (d2ast.String, error) {
	if raw[0] == '"' || raw[0] == '\'' {
		key, err := d2parser.ParseKey(raw)
		if err != nil {
			return nil, err
		}
		name := key.Path[0].Unbox()
		if strings.TrimSpace(name.ScalarString()) == "" {
			return nil, fmt.Errorf("cell name cannot be empty")
		}
		switch n := name.(type) {
		case *d2ast.SingleQuotedString:
			n.Range = at
		case *d2ast.DoubleQuotedString:
			n.Range = at
		}
		return name, nil
	}

	if d2ast.IsReservedKeyword(raw) {
		return nil, fmt.Errorf("reserved name %q must be quoted", raw)
	}
	for _, r := range raw {
		if !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_' || r == '-') {
			return nil, fmt.Errorf("expected a simple cell name or _ for an empty cell, got %q", raw)
		}
	}
	if strings.Contains(raw, "--") || raw == "-" {
		return nil, fmt.Errorf("expected a simple cell name or _ for an empty cell, got %q", raw)
	}
	if len(raw) > 518 {
		return nil, fmt.Errorf("key length %d exceeds maximum allowed length of 518", len(raw))
	}
	name := d2ast.FlatUnquotedString(raw)
	name.Range = at
	return name, nil
}

// Fold gives names equal under strings.EqualFold the same grid lookup key.
// Prefer lowercase for compatibility with the graph's ordinary object keys.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		next := unicode.SimpleFold(r)
		if next == r {
			return r
		}
		least := r
		for ; next != r; next = unicode.SimpleFold(next) {
			least = min(least, next)
		}
		return unicode.ToLower(least)
	}, s)
}
