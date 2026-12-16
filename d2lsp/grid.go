package d2lsp

import (
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/gridmap"
)

// Completion runs on incomplete source. Resolve the authored layout and
// its same-file defaults without compiling an unfinished declaration.
type layoutScope struct {
	root      *d2ast.Map
	owners    [][]*d2ast.StringBox
	boardRoot bool
}

func layoutAt(root *d2ast.Map, owner []*d2ast.StringBox) layoutScope {
	board := boardPrefixOf(owner)
	s := layoutScope{root: root, owners: [][]*d2ast.StringBox{owner}, boardRoot: len(board) == len(owner)}
	if !s.boardRoot {
		// *.layout and container.*.layout supply defaults for direct children.
		wildcard := append(slices.Clip(owner[:len(owner)-1]), d2ast.MakeKeyPath([]string{"*"}).Path...)
		s.owners = append(s.owners, wildcard)
	}
	classKey := d2ast.MakeKeyPath([]string{"class"}).Path
	for _, path := range s.owners {
		classes := declaredKey(root, append(slices.Clip(path), classKey...))
		if classes == nil {
			continue
		}
		for _, name := range slices.Backward(classNamesFromKey(classes)) {
			classPath := d2ast.MakeKeyPath([]string{"classes", name}).Path
			s.owners = append(s.owners, append(slices.Clip(board), classPath...))
		}
		break
	}
	return s
}

func (s layoutScope) value(names ...string) d2ast.Scalar {
	for _, owner := range s.owners {
		for _, name := range names {
			key := d2ast.MakeKeyPath(strings.Split(name, "."))
			value := declaredScalar(s.root, append(slices.Clip(owner), key.Path...))
			if value == nil {
				continue
			}
			if _, cleared := value.(*d2ast.Null); cleared {
				return nil
			}
			return value
		}
	}
	return nil
}

func (s completionScope) gridCell(owner []*d2ast.StringBox) bool {
	if len(owner) <= len(boardPrefixOf(owner)) {
		return false
	}
	parent := layoutAt(s.root, owner[:len(owner)-1])
	if layout := parent.value("layout"); layout != nil {
		if !strings.EqualFold(layout.ScalarString(), d2target.LayoutGrid) {
			return false
		}
	} else if parent.value("grid-map") == nil && parent.value("grid-rows") == nil && parent.value("grid-columns") == nil {
		return false
	}
	// Ports and fixed-position shapes do not occupy a track.
	cell := layoutAt(s.root, owner)
	if shape := cell.value("shape"); shape != nil && d2target.CanonicalShape(shape.ScalarString()) == d2target.ShapePort {
		return false
	}
	near := cell.value("near")
	return near == nil || !d2ast.IsNearConstant(near.ScalarString())
}

// A map fixes both axes and the placement order. Track sizing can be
// combined with either placement mode. A board has no frame to pad.
func (s layoutScope) gridOptions() func(string) bool {
	mapped := s.value("layout.map", "grid-map") != nil
	placed := s.value("layout.rows", "grid-rows") != nil || s.value("layout.columns", "grid-columns") != nil || s.value("layout.flow") != nil
	return func(name string) bool {
		switch name {
		case "padding":
			return !s.boardRoot
		case "map":
			return !mapped && !placed
		case "rows", "columns", "flow":
			return !mapped
		default:
			return true
		}
	}
}

func (s layoutScope) trackCount(name string) int {
	if block, ok := s.value("layout.map", "grid-map").(*d2ast.BlockString); ok {
		if m, err := gridmap.Parse(block); err == nil {
			if name == "widths" {
				return m.Columns
			}
			return m.Rows
		}
	}
	axis := "columns"
	if name == "heights" {
		axis = "rows"
	}
	if value := s.value("layout."+axis, "grid-"+axis); value != nil {
		n, _ := strconv.Atoi(value.ScalarString())
		return n
	}
	return 0
}

func gridTrackCompletions(count int) []CompletionItem {
	items := []CompletionItem{
		{Label: "auto", Kind: KeywordCompletion, InsertText: "auto", Detail: "Fit content and split extra space among flexible tracks (default)"},
		{Label: "equal", Kind: KeywordCompletion, InsertText: "equal", Detail: "Make all tracks the same size"},
		{Label: "fit", Kind: KeywordCompletion, InsertText: "fit", Detail: "Center the tracks at their natural sizes"},
	}
	// Keep previews short even if the requested count is very large.
	if count == 0 || count >= 2 && count <= 32 {
		shares := "1 2" + strings.Repeat(" 1", max(0, count-2))
		mixed := "fit 2" + strings.Repeat(" 1", max(0, count-2))
		if count == 0 {
			mixed = "fit 2 1"
		}
		items = append(items,
			CompletionItem{Label: shares, Kind: KeywordCompletion, InsertText: shares, Detail: "Divide the space into proportional shares"},
			CompletionItem{Label: mixed, Kind: KeywordCompletion, InsertText: mixed, Detail: "Fit the first track and divide remaining space into shares"})
	}
	return items
}
