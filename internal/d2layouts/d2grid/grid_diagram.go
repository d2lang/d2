package d2grid

import (
	"fmt"
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type gridDiagram struct {
	fitted          bool
	hasInsetCells   bool // At least one cell can leave part of its slot unoccupied.
	linkedNames     bool // At least one of the names belongs to a cell with a link.
	titleGap        float64
	slots           []slotBounds
	frame           *gridFrame
	widths, heights d2graph.GridTracks
	// The natural amount of space assigned to proportional tracks, excluding
	// fitted tracks and gutters. Used to round the final boundaries only once.
	sharedWidth, sharedHeight float64
	sharedGaps                SharedTracks // Set only if a matching panel needs a larger gap.

	links   map[cellPair]parallelLinks
	objects []*d2graph.Object
	names   map[*d2graph.Object]label.Position // Automatic exterior labels, before routing.
	edges   []*d2graph.Edge
	mapped  *mappedGrid
	// Dynamic rows or columns have different numbers of cells. Keep their
	// membership to reserve room for routed self-loops.
	tracks  [][]*d2graph.Object
	rows    int
	columns int

	// if true, place objects left to right along rows
	// if false, place objects top to bottom along columns
	rowDirected bool

	width  float64
	height float64

	verticalGap   int
	horizontalGap int
}

func newGridDiagram(root *d2graph.Object) (*gridDiagram, error) {
	gd := gridDiagram{
		objects:       root.ChildrenArray,
		verticalGap:   DEFAULT_GAP,
		horizontalGap: DEFAULT_GAP,
	}

	if root.GridRows != nil {
		var err error
		gd.rows, err = strconv.Atoi(root.GridRows.Value)
		if err != nil || gd.rows <= 0 {
			return nil, fmt.Errorf("invalid grid-rows %q", root.GridRows.Value)
		}
		if gd.rows > d2graph.MaxGridDimension {
			return nil, fmt.Errorf("grid-rows %d exceeds the maximum of %d", gd.rows, d2graph.MaxGridDimension)
		}
	}
	if root.GridColumns != nil {
		var err error
		gd.columns, err = strconv.Atoi(root.GridColumns.Value)
		if err != nil || gd.columns <= 0 {
			return nil, fmt.Errorf("invalid grid-columns %q", root.GridColumns.Value)
		}
		if gd.columns > d2graph.MaxGridDimension {
			return nil, fmt.Errorf("grid-columns %d exceeds the maximum of %d", gd.columns, d2graph.MaxGridDimension)
		}
	}
	if len(gd.objects) > d2graph.MaxGridCells {
		return nil, fmt.Errorf("grid object count %d exceeds the limit of %d cells", len(gd.objects), d2graph.MaxGridCells)
	}

	// Explicit grids use a regular matrix even when only one axis is
	// given. Count actual cells here, after extracting ports and near shapes.
	// Legacy single-axis grids retain their dynamic track sizing.
	if root.GridMap == nil && root.Layout != nil && root.Layout.Value == d2target.LayoutGrid {
		n := max(len(gd.objects), 1)
		if gd.rows == 0 && gd.columns == 0 {
			side := int(math.Ceil(math.Sqrt(float64(n))))
			if root.GridRowsFirst != nil && !*root.GridRowsFirst {
				gd.rows = side
			} else {
				gd.columns = side
			}
		}
		if gd.rows == 0 {
			gd.rows = divideRoundUp(n, gd.columns)
		} else if gd.columns == 0 {
			gd.columns = divideRoundUp(n, gd.rows)
		}
	}

	if root.GridMap != nil {
		m, err := gd.readMap(root.GridMap)
		if err != nil {
			return nil, err
		}
		gd.mapped = m
	} else if gd.rows != 0 && gd.columns != 0 {
		capacity, err := d2graph.GridCapacity(gd.rows, gd.columns)
		if err != nil {
			return nil, err
		}
		// . row-directed  column-directed
		// .  ┌───────┐    ┌───────┐
		// .  │ a b c │    │ a d g │
		// .  │ d e f │    │ b e h │
		// .  │ g h i │    │ c f i │
		// .  └───────┘    └───────┘
		if root.GridRowsFirst != nil {
			gd.rowDirected = *root.GridRowsFirst
		} else if root.GridRows == nil || root.GridColumns == nil {
			gd.rowDirected = true
		} else {
			// Older graphs only have source positions (and serialized ones omit them).
			gd.rowDirected = root.GridRows.MapKey == nil || root.GridColumns.MapKey == nil || root.GridRows.MapKey.Range.Before(root.GridColumns.MapKey.Range)
		}

		// rows and columns specified, but we want to continue naturally if user enters more objects
		// e.g. 2 rows, 3 columns specified + g added:      │ with 3 columns, 2 rows:
		// . original  add row   add column                 │ original  add row   add column
		// . ┌───────┐ ┌───────┐ ┌─────────┐                │ ┌───────┐ ┌───────┐ ┌─────────┐
		// . │ a b c │ │ a b c │ │ a b c d │                │ │ a c e │ │ a d g │ │ a c e g │
		// . │ d e f │ │ d e f │ │ e f g   │                │ │ b d f │ │ b e   │ │ b d f   │
		// . └───────┘ │ g     │ └─────────┘                │ └───────┘ │ c f   │ └─────────┘
		// .           └───────┘ ▲                          │           └───────┘ ▲
		// .           ▲         └─existing objects modified│           ▲         └─existing columns preserved
		// .           └─existing rows preserved            │           └─existing objects modified
		if capacity < len(gd.objects) {
			if gd.rowDirected {
				gd.rows = divideRoundUp(len(gd.objects), gd.columns)
			} else {
				gd.columns = divideRoundUp(len(gd.objects), gd.rows)
			}
			if _, err := d2graph.GridCapacity(gd.rows, gd.columns); err != nil {
				return nil, fmt.Errorf("expanded grid: %w", err)
			}
		}
	} else if gd.columns == 0 {
		gd.rowDirected = true
		// we can only make N rows with N objects
		if len(gd.objects) < gd.rows {
			gd.rows = len(gd.objects)
		}
	} else {
		if len(gd.objects) < gd.columns {
			gd.columns = len(gd.objects)
		}
	}

	if s := root.GridSizing; s != nil {
		if (len(s.Widths) != 0 || len(s.Heights) != 0 || s.Padding != nil) &&
			(root.Layout == nil || root.Layout.Value != d2target.LayoutGrid) {
			return nil, fmt.Errorf("grid sizing requires layout: grid")
		}
		if s.Padding != nil && (*s.Padding < 0 || *s.Padding > maxGridExtent/2) {
			return nil, fmt.Errorf("invalid grid padding %d", *s.Padding)
		}
		if err := validateTracks("widths", s.Widths, gd.columns); err != nil {
			return nil, err
		}
		if err := validateTracks("heights", s.Heights, gd.rows); err != nil {
			return nil, err
		}
		gd.widths, gd.heights = s.Widths, s.Heights
	}

	// grid gap sets both, but can be overridden
	invalidGap := false
	readGap := func(v *d2graph.Scalar) int {
		n, err := strconv.Atoi(v.Value)
		invalidGap = invalidGap || err != nil || n < 0
		return n
	}
	if root.GridGap != nil {
		gd.verticalGap = readGap(root.GridGap)
		gd.horizontalGap = gd.verticalGap
	}
	if root.VerticalGap != nil {
		gd.verticalGap = readGap(root.VerticalGap)
	}
	if root.HorizontalGap != nil {
		gd.horizontalGap = readGap(root.HorizontalGap)
	}

	if gd.mapped != nil && invalidGap {
		return nil, fmt.Errorf("grid-map gaps must be nonnegative integers")
	}

	// Cell positions have the same lifetime. Give each its own point
	// without allocating a separate heap object for each grid cell.
	positions := make([]geo.Point, len(gd.objects))
	for i, o := range gd.objects {
		if o == nil || o.Box == nil {
			return nil, fmt.Errorf("grid cell has no bounds")
		}
		o.TopLeft = &positions[i]
	}

	return &gd, nil
}

func divideRoundUp(numerator, denominator int) int {
	quotient := numerator / denominator
	if numerator%denominator != 0 {
		quotient++
	}
	return quotient
}

func (gd *gridDiagram) shift(dx, dy float64) {
	for _, obj := range gd.objects {
		obj.MoveWithDescendants(dx, dy)
	}
	for _, e := range gd.edges {
		e.Move(dx, dy)
	}
}
