package d2graph

import (
	"fmt"
	"math"
	"strconv"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/gridmap"
	"github.com/d2lang/d2/lib/shape"
)

const (
	DefaultGridGap = 40

	// MaxGridDimension bounds each axis of an explicitly dimensioned grid. In
	// addition to layout work, this limits the coordinate span contributed by
	// empty cells before output-specific resource limits run.
	MaxGridDimension = gridmap.MaxDimension
	// MaxGridCells bounds the capacity of an explicitly dimensioned grid. Grid
	// layout retains empty cells so that diagrams can add objects in later boards,
	// which makes rows*columns the relevant amount of user-controlled work even
	// when the current board contains few objects.
	MaxGridCells = gridmap.MaxCells
)

// GridCapacity returns rows*columns when both axes and their product are
// bounded. The division check keeps the multiplication from overflowing an int.
func GridCapacity(rows, columns int) (int, error) {
	if rows <= 0 || columns <= 0 {
		return 0, fmt.Errorf("grid dimensions must be positive, got %d by %d", rows, columns)
	}
	if rows > MaxGridDimension || columns > MaxGridDimension {
		return 0, fmt.Errorf("grid dimensions %d by %d exceed the maximum of %d rows or columns", rows, columns, MaxGridDimension)
	}
	if rows > MaxGridCells/columns {
		return 0, fmt.Errorf("grid dimensions %d by %d exceed the limit of %d cells", rows, columns, MaxGridCells)
	}
	return rows * columns, nil
}

// GridSizing keeps track policies on the frame and fit flags on its cells.
// A nested grid may have both. Ordinary objects need no sizing data.
type GridSizing struct {
	Widths    GridTracks `json:"widths,omitempty"`
	Heights   GridTracks `json:"heights,omitempty"`
	Padding   *int       `json:"padding,omitempty"`
	FitWidth  bool       `json:"fitWidth,omitempty"`
	FitHeight bool       `json:"fitHeight,omitempty"`
}

// GridTracks is empty for auto. A single value applies to the whole axis
// (0 for fit, 1 for equal). Longer lists give one entry per track, with
// 0 for a fitted track and positive integers for proportional shares.
type GridTracks []int

// GridArea is a rectangular region of a grid-map. Row and Column are
// zero-based. Rows and Columns include the starting cell.
type GridArea struct {
	Row     int `json:"row"`
	Column  int `json:"column"`
	Rows    int `json:"rows"`
	Columns int `json:"columns"`
}

func (obj *Object) IsGridDiagram() bool {
	return obj != nil &&
		(obj.GridRows != nil || obj.GridColumns != nil || obj.Layout != nil && obj.Layout.Value == d2target.LayoutGrid)
}

// GridPadding resolves the frame insets from the grid's effective gaps.
// Legacy grids use the container default on axes without a configured gap.
func (obj *Object) GridPadding(horizontalGap, verticalGap int) (int, int) {
	if s := obj.GridSizing; s != nil && s.Padding != nil {
		return *s.Padding, *s.Padding
	}
	if obj.Layout != nil && obj.Layout.Value == d2target.LayoutGrid {
		return horizontalGap, verticalGap
	}
	if obj.GridGap == nil && obj.HorizontalGap == nil {
		horizontalGap = shape.DefaultContainerPadding
	}
	if obj.GridGap == nil && obj.VerticalGap == nil {
		verticalGap = shape.DefaultContainerPadding
	}
	return horizontalGap, verticalGap
}

// GridDimensions fills in missing counts for a regular grid. Legacy
// single-axis grids leave one count unset for dynamic placement.
func (obj *Object) GridDimensions(rows, columns, count int) (int, int) {
	if obj.GridMap != nil || obj.Layout == nil || obj.Layout.Value != d2target.LayoutGrid {
		return rows, columns
	}
	count = max(1, count)
	if rows == 0 && columns == 0 {
		side := int(math.Ceil(math.Sqrt(float64(count))))
		if obj.GridRowsFirst != nil && !*obj.GridRowsFirst {
			rows = side
		} else {
			columns = side
		}
	}
	if rows == 0 {
		rows = 1 + (count-1)/columns
	} else if columns == 0 {
		columns = 1 + (count-1)/rows
	}
	return rows, columns
}

// markdownCellWidths budgets the frame once per grid, before the children
// have been measured. A fixed-width sibling can consume more or less than
// an equal share of the available space in automatic and fitted columns.
func (obj *Object) markdownCellWidths(cells map[*Object]int, width int) {
	gap := DefaultGridGap
	if obj.HorizontalGap != nil {
		gap, _ = strconv.Atoi(obj.HorizontalGap.Value)
	} else if obj.GridGap != nil {
		gap, _ = strconv.Atoi(obj.GridGap.Value)
	}
	padding, _ := obj.GridPadding(gap, 0)
	width -= 2 * padding
	var rows, cols int
	if obj.GridRows != nil {
		rows, _ = strconv.Atoi(obj.GridRows.Value)
	}
	if obj.GridColumns != nil {
		cols, _ = strconv.Atoi(obj.GridColumns.Value)
	}
	children := make([]*Object, 0, len(obj.ChildrenArray))
	hasFixed := false
	for _, c := range obj.ChildrenArray {
		if c.Port == nil && !c.IsConstantNear() {
			children = append(children, c)
			hasFixed = hasFixed || c.WidthAttr != nil && c.Language != "markdown"
		}
	}
	rows, cols = obj.GridDimensions(rows, cols, len(children))
	columnFlow := obj.GridMap == nil && obj.GridRowsFirst != nil && !*obj.GridRowsFirst && rows > 0
	if cols <= 0 || columnFlow {
		// Like grid layout, continue in new columns if the matrix is full.
		cols = max(cols, 1+(max(1, len(children))-1)/max(1, rows))
	} else if rows == 0 {
		// A legacy single-axis grid drops unused columns.
		cols = min(cols, max(1, len(children)))
	}
	space := float64(width) - float64(gap)*float64(cols-1)
	share := space / float64(cols)
	var policy GridTracks
	if s := obj.GridSizing; s != nil {
		if len(s.Widths) == 1 && s.Widths[0] == 1 {
			// Equal tracks cannot donate any surplus to their neighbors.
			hasFixed = false
		} else if len(s.Widths) == cols {
			policy = s.Widths
		}
	}
	if cols == 1 || cols > MaxGridDimension || obj.GridMap == nil && !hasFixed && policy == nil {
		for _, child := range children {
			cells[child] = int(share)
		}
		return
	}

	span := func(i int) (int, int) {
		if obj.GridMap != nil {
			a := obj.GridMap[gridmap.Fold(children[i].IDVal)]
			if a.Column >= 0 && a.Columns > 0 && a.Columns <= cols-a.Column {
				return a.Column, a.Columns
			}
		}
		if columnFlow {
			return i / rows, 1
		}
		return i % cols, 1
	}

	// Count each fixed column only once, even when it covers several rows.
	// Equal and proportional columns always follow their authored ratios.
	type column struct {
		minimum  float64
		flexible bool
	}
	tracks := make([]column, cols)
	if hasFixed {
		for i, child := range children {
			col, n := span(i)
			if n != 1 {
				continue
			}
			if child.WidthAttr == nil || child.Language == "markdown" {
				tracks[col].flexible = true
				continue
			}
			w, _ := strconv.Atoi(child.WidthAttr.Value)
			tracks[col].minimum = max(tracks[col].minimum, float64(w))
		}
	}

	free, proportional, units := cols, 0, 0.
	offsets := make([]float64, cols+1)
	for i, col := range tracks {
		if policy != nil && policy[i] > 0 {
			proportional++
			units += float64(policy[i])
		} else if col.minimum > 0 && (!col.flexible || col.minimum > share) {
			space -= col.minimum
			offsets[i+1] = col.minimum
			free--
		}
	}
	share = max(0, space) / float64(max(1, free))
	for i := range tracks {
		if policy != nil && policy[i] > 0 {
			offsets[i+1] = share * float64(proportional) * float64(policy[i]) / units
		} else if offsets[i+1] == 0 {
			offsets[i+1] = share
		}
		offsets[i+1] += offsets[i]
	}
	for i, child := range children {
		col, n := span(i)
		cells[child] = int(offsets[col+n] - offsets[col] + float64(gap)*float64(n-1))
	}
}

func (obj *Object) ClosestGridDiagram() *Object {
	if obj == nil {
		return nil
	}
	if obj.IsGridDiagram() {
		return obj
	}
	return obj.Parent.ClosestGridDiagram()
}

func (obj *Object) ClosestGridCell() *Object {
	if obj == nil {
		return nil
	}
	// grid cells can be a nested grid diagram
	if obj.Parent.IsGridDiagram() {
		return obj
	}
	return obj.Parent.ClosestGridCell()
}

// TopGridDiagram returns the least nested (outermost) grid diagram
func (obj *Object) TopGridDiagram() *Object {
	if obj == nil {
		return nil
	}
	var gd *Object
	if obj.IsGridDiagram() {
		gd = obj
	}
	curr := obj.Parent
	for curr != nil {
		if curr.IsGridDiagram() {
			gd = curr
		}
		curr = curr.Parent
	}
	return gd
}
