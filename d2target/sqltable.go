package d2target

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
)

const (
	NamePadding       = 10
	TypePadding       = 20
	ConstraintPadding = 20
	HeaderPadding     = 10

	// Setting table font size sets it for columns
	// The header needs to be a little larger for visual hierarchy
	HeaderFontAdd = 4
)

type SQLTable struct {
	Columns []SQLColumn `json:"columns"`
	// PrimaryKey lists the zero-based column indices in key order.
	PrimaryKey           []int `json:"primaryKey,omitempty"`
	PrimaryKeyLabelWidth int   `json:"primaryKeyLabelWidth,omitempty"`
}

type SQLPrimaryKeyLayout struct {
	first, count int
	labelWidth   int
	ordinals     map[int]int
}

// PrimaryKeyLayout shares a constraint cell when a key follows the row order
// and there are no individual constraints in those cells. Ordinals identify
// the row membership and key order in every other case.
func (t SQLTable) PrimaryKeyLayout() SQLPrimaryKeyLayout {
	if len(t.PrimaryKey) < 2 {
		return SQLPrimaryKeyLayout{}
	}
	first := t.PrimaryKey[0]
	shared := true
	for ordinal, row := range t.PrimaryKey {
		if row < 0 || row >= len(t.Columns) {
			return SQLPrimaryKeyLayout{}
		}
		if row != first+ordinal || len(t.Columns[row].Constraint) != 0 {
			shared = false
		}
	}
	if shared {
		return SQLPrimaryKeyLayout{first: first, count: len(t.PrimaryKey), labelWidth: t.PrimaryKeyLabelWidth}
	}
	ordinals := make(map[int]int, len(t.PrimaryKey))
	for ordinal, row := range t.PrimaryKey {
		ordinals[row] = ordinal + 1
	}
	return SQLPrimaryKeyLayout{ordinals: ordinals}
}

// Constraint returns the text and the number of consecutive rows occupied by
// its cell. The empty portion of a shared cell is represented by zero rows.
func (k SQLPrimaryKeyLayout) Constraint(index int, text string) (string, int) {
	if k.count != 0 && index >= k.first && index < k.first+k.count {
		if index == k.first {
			return "PK", k.count
		}
		return "", 0
	}
	if ordinal := k.ordinals[index]; ordinal != 0 {
		key := "PK·" + strconv.Itoa(ordinal)
		if text != "" {
			key += ", " + text
		}
		text = key
	}
	return text, 1
}

// DividerInset shortens only the dividers inside the shared constraint cell.
func (k SQLPrimaryKeyLayout) DividerInset(index, fontSize int) float64 {
	if index < k.first || index >= k.first+k.count-1 {
		return 0
	}
	width := k.labelWidth
	if width == 0 {
		// A target constructed directly can omit the measured width.
		width = 2 * fontSize
	}
	return float64(ConstraintPadding) + float64(width)
}

// AppendsRowsTo reports whether adding fields preserves existing row spacing
// and the horizontal alignment of the type column.
func (t *SQLTable) AppendsRowsTo(old *SQLTable, oldHeight, newHeight int) bool {
	if t == nil || old == nil || len(t.Columns) <= len(old.Columns) || oldHeight <= 0 {
		return false
	}
	if float64(oldHeight)/float64(len(old.Columns)+1) != float64(newHeight)/float64(len(t.Columns)+1) {
		return false
	}
	if !slices.Equal(old.PrimaryKey, t.PrimaryKey) || old.PrimaryKeyLabelWidth != t.PrimaryKeyLabelWidth {
		return false
	}
	if len(old.Columns) == 0 {
		return true
	}
	if !reflect.DeepEqual(old.Columns, t.Columns[:len(old.Columns)]) {
		return false
	}
	widest := 0
	for _, col := range old.Columns {
		widest = max(widest, col.Name.LabelWidth)
	}
	for _, col := range t.Columns[len(old.Columns):] {
		if col.Name.LabelWidth > widest {
			return false
		}
	}
	return true
}

// SQLRowReveal fixes row spacing at the authored height while the table's
// moving bottom edge uncovers each appended row.
type SQLRowReveal struct {
	FullHeight int `json:"fullHeight"`
}

func (s *Shape) SQLRowHeight() float64 {
	height := s.Height
	if s.RowReveal != nil {
		height = s.RowReveal.FullHeight
	}
	return float64(height) / float64(1+len(s.Columns))
}

// SQLRowVisibleHeight is the portion of a row below its stationary top edge.
// While the slot opens, its contents travel with the bottom of the table.
func (s *Shape) SQLRowVisibleHeight(top, height float64) float64 {
	if s.RowReveal == nil {
		return height
	}
	return max(0, min(height, float64(s.Pos.Y)+float64(s.Height)-top))
}

// SQLRowDivider keeps the separator and moving bottom border together.
func (s *Shape) SQLRowDivider(index int, y, radius float64) (bottom, inset float64, last bool) {
	last = index == len(s.Columns)-1
	if s.RowReveal != nil {
		edge := float64(s.Pos.Y) + float64(s.Height)
		if y >= edge {
			return edge, radius, true
		}
		// Keep the former bottom divider inside the rounded corners until
		// the moving border has cleared it.
		return y, max(0, radius-(edge-y)), last
	}
	if last {
		return y, radius, true
	}
	return y, 0, false
}

type SQLColumn struct {
	Name       Text     `json:"name"`
	Type       Text     `json:"type"`
	Constraint []string `json:"constraint"`
	Reference  string   `json:"reference"`
}

func (c SQLColumn) Texts(fontSize int) []*MText {
	return []*MText{
		{
			Text:     c.Name.Label,
			FontSize: fontSize,
			IsBold:   false,
			IsItalic: false,
			Shape:    ShapeSQLTable,
		},
		{
			Text:     c.Type.Label,
			FontSize: fontSize,
			IsBold:   false,
			IsItalic: false,
			Shape:    ShapeSQLTable,
		},
		{
			Text:     c.ConstraintAbbr(),
			FontSize: fontSize,
			IsBold:   false,
			IsItalic: false,
			Shape:    ShapeSQLTable,
		},
	}
}

// SQL column constraints that render as abbreviations. Other constraints
// render as written.
const (
	SQLConstraintPrimaryKey = "primary-key"
	SQLConstraintForeignKey = "foreign-key"
	SQLConstraintUnique     = "unique"
)

// deprecatedSQLConstraints maps the underscore spellings of constraints to
// their hyphenated names.
var deprecatedSQLConstraints = map[string]string{
	"primary_key": SQLConstraintPrimaryKey,
	"foreign_key": SQLConstraintForeignKey,
}

// CanonicalSQLConstraint returns the name D2 uses for the constraint spelled
// s, folding deprecated underscore spellings. Constraints are free text, so
// any other value, including other capitalizations, is returned as written.
func CanonicalSQLConstraint(s string) string {
	if canonical, ok := deprecatedSQLConstraints[s]; ok {
		return canonical
	}
	return s
}

// DeprecatedSQLConstraint reports the hyphenated name of a deprecated
// underscore spelling of a constraint, such as "primary-key" for
// "primary_key".
func DeprecatedSQLConstraint(s string) (canonical string, ok bool) {
	canonical, ok = deprecatedSQLConstraints[s]
	return canonical, ok
}

// HasConstraint reports whether the column has the constraint, accepting
// deprecated spellings in diagrams serialized by earlier versions.
func (c SQLColumn) HasConstraint(constraint string) bool {
	for _, have := range c.Constraint {
		if CanonicalSQLConstraint(have) == constraint {
			return true
		}
	}
	return false
}

func (c SQLColumn) ConstraintAbbr() string {
	constraints := make([]string, len(c.Constraint))

	for i, constraint := range c.Constraint {
		switch CanonicalSQLConstraint(constraint) {
		case SQLConstraintPrimaryKey:
			constraint = "PK"
		case SQLConstraintForeignKey:
			constraint = "FK"
		case SQLConstraintUnique:
			constraint = "UNQ"
		}

		constraints[i] = constraint
	}

	return strings.Join(constraints, ", ")
}
