package hierarchy

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

type repeatedFan struct {
	frame, hub *layoutgraph.Node
	spokes     []*layoutgraph.Edge
	link       *layoutgraph.Edge
	outward    bool
}

// A frame contains one fork or join. Each leaf except the hub has just
// one edge, and the only allowed external edge joins the hub to the root.
func readFan(g *layoutgraph.Graph, frame, root *layoutgraph.Node) (repeatedFan, bool) {
	f := repeatedFan{frame: frame}
	for _, n := range g.Containers[frame] {
		if n.IsContainer() {
			return f, false
		}
		if len(n.Edges) == 1 {
			f.spokes = append(f.spokes, n.Edges[0])
		} else if f.hub == nil && len(n.Edges) >= 2 {
			f.hub = n
		} else {
			return f, false
		}
	}
	if f.hub == nil || len(f.spokes) < 2 {
		return f, false
	}
	f.outward = f.spokes[0].From == f.hub
	for _, e := range f.spokes {
		if e.From != f.hub && e.To != f.hub || (e.From == f.hub) != f.outward {
			return f, false
		}
	}
	for _, e := range f.hub.Edges {
		if f.hub.Adjacent(e) == root {
			f.link = e
		}
	}
	if f.link != nil {
		return f, len(f.hub.Edges) == len(f.spokes)+1 && (f.link.From == root) == f.outward
	}
	return f, len(f.hub.Edges) == len(f.spokes)
}

type fanColumn struct {
	frame *layoutgraph.Node // optional wrapper around a stack of fans
	rows  []repeatedFan
}

// RepeatedFanCandidate composes equivalent groups on the same grid. Root
// siblings may be individual fans or equal stacks, optionally connected by
// one common parent. A partial match must leave the original drawing intact.
func RepeatedFanCandidate(ctx context.Context, g *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	if g.IsRootHierarchy || g.IsTweenSample || len(g.Directions) != 0 {
		return g, nil
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy || n.FixedTopLeft != nil || len(n.Nears) != 0 || n.IsInvisible || n.Icon != nil ||
			n.Is3D || n.IsMultiple || n.ShapeType() != shape.SQUARE_TYPE || n.DesiredWidth != nil || n.DesiredHeight != nil ||
			n.IsContainer() && len(n.Edges) != 0 {
			return g, nil
		}
	}
	for _, e := range g.Edges {
		if e.HasSourceArrow() || e.TargetArrowhead != layoutgraph.TriangleArrowhead || e.IsInvisible || e.IsCurve ||
			e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.From == e.To {
			return g, nil
		}
	}
	trial, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return g, err
	}
	if !arrangeRepeatedFans(trial) {
		return g, nil
	}
	return trial, nil
}

func arrangeRepeatedFans(trial *layoutgraph.Graph) bool {
	var root *layoutgraph.Node
	var columns []fanColumn
	for _, n := range trial.Containers[nil] {
		if n.IsContainer() {
			columns = append(columns, fanColumn{frame: n})
		} else if root == nil {
			root = n
		} else {
			return false
		}
	}
	if len(columns) < 2 || root != nil && len(root.Edges) != len(columns) {
		return false
	}
	var parentEdges []*layoutgraph.Edge
	var arity int
	var outward bool
	for i := range columns {
		col := &columns[i]
		frames := trial.Containers[col.frame]
		if len(frames) == 0 {
			return false
		}
		if !frames[0].IsContainer() {
			frames = []*layoutgraph.Node{col.frame}
			col.frame = nil
		}
		if i > 0 && ((col.frame == nil) != (columns[0].frame == nil) || len(frames) != len(columns[0].rows)) {
			return false
		}
		for _, frame := range frames {
			f, ok := readFan(trial, frame, root)
			if !ok {
				return false
			}
			if arity == 0 {
				arity, outward = len(f.spokes), f.outward
			}
			if len(f.spokes) != arity || outward != f.outward {
				return false
			}
			// Keep declaration order within ranks, moving only the linked
			// frame to the top so its connection avoids the other frames.
			if f.link != nil {
				if len(parentEdges) != i {
					return false
				}
				parentEdges = append(parentEdges, f.link)
				col.rows = slices.Insert(col.rows, 0, f)
			} else {
				col.rows = append(col.rows, f)
			}
		}
		if root != nil && len(parentEdges) != i+1 {
			return false
		}
	}
	for _, n := range trial.Nodes {
		if n.Label != nil {
			position := label.InsideMiddleCenter
			if n.IsContainer() {
				position = label.InsideTopLeft
			}
			// A second layout can see the first layout's computed position.
			// Never move an existing label to a different face.
			if n.Label.Position != label.Unset && n.Label.Position != position {
				return false
			}
			n.Label.Position = position
		}
	}
	return placeFanColumns(columns, root, parentEdges)
}

func placeFanColumns(columns []fanColumn, root *layoutgraph.Node, links []*layoutgraph.Edge) bool {
	const gap = 2 * layoutgraph.NodeGap
	// Use shared tracks sized to the largest occupant of each role.
	// Reserve the centerline beside each caption for parent connections.
	var armW, armH, hubW, hubH, cellW, cellTop, colW, colTop float64
	for _, col := range columns {
		if col.frame != nil && col.frame.Label != nil {
			colW = max(colW, 2*(col.frame.Label.Width+gap))
			colTop = max(colTop, col.frame.Label.Height)
		}
		for _, f := range col.rows {
			if f.frame.Label != nil {
				cellW = max(cellW, 2*(f.frame.Label.Width+gap))
				cellTop = max(cellTop, f.frame.Label.Height)
			}
			hubW = max(hubW, f.hub.Width)
			hubH = max(hubH, f.hub.Height)
			for _, e := range f.spokes {
				n := f.hub.Adjacent(e)
				armW = max(armW, n.Width)
				armH = max(armH, n.Height)
			}
		}
	}
	pitch := armW + gap
	span := float64(len(columns[0].rows[0].spokes)-1) * pitch
	cellW = max(cellW, max(hubW, span+armW)+2*gap)
	cellTop += layoutgraph.NodeGap
	cellH := cellTop + hubH + layoutgraph.ConnectedNodeGap + armH + gap
	colH := cellH
	if columns[0].frame != nil {
		colTop += layoutgraph.NodeGap
		colW = max(colW, cellW+2*gap)
		colH = colTop + float64(len(columns[0].rows))*(cellH+layoutgraph.NodeGap) + layoutgraph.NodeGap
	} else {
		colW = cellW
	}
	var y float64
	if root != nil {
		root.TopLeft = geo.NewPoint(math.Round((float64(len(columns))*(colW+gap)-gap-root.Width)/2), 0)
		y = root.Height + layoutgraph.ConnectedNodeGap
	}
	for i, col := range columns {
		x := float64(i) * (colW + gap)
		if col.frame != nil {
			col.frame.Box = geo.Box{TopLeft: geo.NewPoint(x, y), Width: colW, Height: colH}
		}
		cx := x + colW/2
		for j, f := range col.rows {
			top := y + colTop + float64(j)*(cellH+layoutgraph.NodeGap)
			f.frame.Box = geo.Box{TopLeft: geo.NewPoint(math.Round(cx-cellW/2), top), Width: cellW, Height: cellH}
			f.hub.TopLeft = geo.NewPoint(math.Round(cx-f.hub.Width/2), top+cellTop)
			for k, e := range f.spokes {
				n := f.hub.Adjacent(e)
				n.TopLeft = geo.NewPoint(math.Round(cx-span/2+float64(k)*pitch-n.Width/2), top+cellTop+hubH+layoutgraph.ConnectedNodeGap)
			}
			if !routeFan(f.hub, f.spokes) {
				return false
			}
		}
	}
	return root == nil || routeFan(root, links)
}

// A safe port leaves room for the arrowhead as well as the ordinary
// fractional side margin, including on unusually wide faces.
func fanPorts(start, size float64) (float64, float64) {
	inset := max(layoutgraph.FanCornerInset, size*layoutgraph.SidePortMarginFraction)
	return math.Ceil(start + inset), math.Floor(start + size - inset)
}

// Straight stems use the intersection of both safe face intervals. For
// disjoint intervals, turn once from the hub's side onto the spoke axis.
func routeFan(hub *layoutgraph.Node, edges []*layoutgraph.Edge) bool {
	x0, x1 := fanPorts(hub.TopLeft.X, hub.Width)
	y0, y1 := fanPorts(hub.TopLeft.Y, hub.Height)
	for i, e := range edges {
		n := hub.Adjacent(e)
		lo, hi := fanPorts(n.TopLeft.X, n.Width)
		if lo > hi {
			return false
		}
		if left, right := max(lo, x0), min(hi, x1); left <= right {
			x := math.Round((left + right) / 2)
			e.Points = []*geo.Point{geo.NewPoint(x, hub.TopLeft.Y+hub.Height), geo.NewPoint(x, n.TopLeft.Y)}
		} else {
			clearance := layoutgraph.MinPortClearance
			if e.To == hub {
				// Leave room for the incoming triangle after the rounded bend.
				const cornerRadius = 8.0
				clearance = layoutgraph.MinArrowheadClearance + cornerRadius
			}
			side := hub.TopLeft.X
			if n.Center().X > hub.Center().X {
				side += hub.Width
				lo = max(lo, side+clearance)
			} else {
				hi = min(hi, side-clearance)
			}
			// Farther branches turn above closer ones to avoid crossing.
			lane := float64(min(i, len(edges)-1-i)) - float64(len(edges)/2-1)/2
			y := math.Round(hub.Center().Y + lane*layoutgraph.NodeGap)
			if lo > hi || y < y0 || y > y1 {
				return false
			}
			x := min(hi, max(lo, math.Round(n.Center().X)))
			e.Points = []*geo.Point{geo.NewPoint(side, y), geo.NewPoint(x, y), geo.NewPoint(x, n.TopLeft.Y)}
		}
		if e.From != hub {
			slices.Reverse(e.Points)
		}
	}
	return true
}
