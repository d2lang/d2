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
	root       *d2ast.Map
	owners     [][]*d2ast.StringBox
	boardRoot  bool
	inClass    bool
	classCount int
}

func layoutAt(root *d2ast.Map, owner []*d2ast.StringBox) layoutScope {
	board := boardPrefixOf(owner)
	s := layoutScope{root: root, owners: [][]*d2ast.StringBox{owner}, boardRoot: len(board) == len(owner)}
	if len(owner) == len(board)+2 && d2ast.Keyword(owner[len(board)].Unbox()) == "classes" {
		s.inClass = true
		return s
	}
	// Class values override wildcard defaults, even if a wildcard
	// supplied the class itself. Later classes win over earlier ones.
	classKey := d2ast.RawStringBox("class", true)
	classes, _ := declaredKey(root, append(slices.Clip(owner), classKey))
	var wildcard []*d2ast.StringBox
	if !s.boardRoot {
		wildcard = append(slices.Clip(owner[:len(owner)-1]), d2ast.RawStringBox("*", true))
		if classes == nil {
			classes, _ = declaredKey(root, append(slices.Clip(wildcard), classKey))
		}
	}
	if classes != nil {
		names := classNamesFromKey(classes)
		s.classCount = len(names)
		prefix := append(slices.Clip(board), d2ast.RawStringBox("classes", true))
		for i := len(names) - 1; i >= 0; i-- {
			s.owners = append(s.owners, append(slices.Clip(prefix), d2ast.RawStringBox(names[i], true)))
		}
	}
	if wildcard != nil {
		s.owners = append(s.owners, wildcard)
	}
	return s
}

func (s *layoutScope) value(name string) d2ast.Scalar {
	value, _ := s.lookup(name)
	return value
}

// Report whether an option was set on the object itself. Only a local
// placement prevents a new map from overriding the defaults.
func (s *layoutScope) lookup(name string) (d2ast.Scalar, bool) {
	key := d2ast.MakeKeyPath(strings.Split(name, ".")).Path
	var flat *d2ast.StringBox
	if len(key) == 2 && name != "layout.flow" {
		flat = d2ast.RawStringBox("grid-"+key[1].ScalarString(), true)
	}
	var skipGlob, skipClasses bool
	for i, owner := range s.owners {
		// The local owner comes first, then the applied classes, then *.
		if i <= s.classCount && skipClasses || i > s.classCount && skipGlob {
			continue
		}
		k, found := declaredKey(s.root, append(slices.Clip(owner), key...))
		if k == nil && found {
			// Wildcards apply directly to the object. Classes are merged
			// separately, in order, before applying the object's fields.
			if i == 0 {
				skipGlob = true
			} else {
				skipClasses = true
			}
		}
		if k == nil && flat != nil {
			k, _ = declaredKey(s.root, append(slices.Clip(owner), flat))
		}
		if k != nil {
			value := keyScalar(k)
			if _, cleared := value.(*d2ast.Null); cleared {
				return nil, false
			}
			return value, i == 0
		}
	}
	return nil, false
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

// A grid map declares children and fixes both axes and the flow.
func (s *layoutScope) gridPlacement() (mapped, canMap bool) {
	block, local := s.lookup("layout.map")
	if s.inClass || local {
		return block != nil, false
	}
	for _, option := range []string{"layout.rows", "layout.columns", "layout.flow"} {
		if _, local := s.lookup(option); local {
			return block != nil, false
		}
	}
	return block != nil, true
}

func (s *layoutScope) trackCount(name string) int {
	if block, ok := s.value("layout.map").(*d2ast.BlockString); ok {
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
	if value := s.value("layout." + axis); value != nil {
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
