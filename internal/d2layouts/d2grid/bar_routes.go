package d2grid

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

type barRoutesKey struct{}

// FixedRoute returns a path reserved by the grid for an outside turn
// or a shared bar. Hints are scoped to the current call.
func FixedRoute(ctx context.Context, e *d2graph.Edge) []*geo.Point {
	if lanes, _ := ctx.Value(clearanceKey{}).(map[*d2graph.Edge]clearanceLane); lanes[e].outside {
		path, _ := clearancePath(e, lanes[e])
		return path
	}
	return barRoute(ctx, e)
}

func barRoute(ctx context.Context, e *d2graph.Edge) []*geo.Point {
	paths, _ := ctx.Value(barRoutesKey{}).(map[*d2graph.Edge][2]geo.Point)
	if p, ok := paths[e]; ok {
		return []*geo.Point{&p[0], &p[1]}
	}
	return nil
}

type cellPair struct{ a, b *d2graph.Object }

// In an automatic grid, a cell alone in its row spans that entire row.
// Index only its immediate neighbors. The same applies to columns.
func (gd *gridDiagram) barNeighbors() map[cellPair]bool {
	var neighbors map[cellPair]bool
	for i, cells := range gd.tracks {
		if len(cells) != 1 {
			continue
		}
		for _, j := range []int{i - 1, i + 1} {
			if j < 0 || j >= len(gd.tracks) || len(gd.tracks[j]) < 2 {
				continue
			}
			if neighbors == nil {
				neighbors = make(map[cellPair]bool)
			}
			for _, cell := range gd.tracks[j] {
				neighbors[cellPair{cells[0], cell}] = true
			}
		}
	}
	return neighbors
}

// Reserve simple connections before routing the others. No guessed sizes or
// searches through the graph are needed once the grid's tracks are known.
func (gd *gridDiagram) withBarRoutes(ctx context.Context, edges []*d2graph.Edge) context.Context {
	if paths := gd.barRoutes(edges); len(paths) > 0 {
		return context.WithValue(ctx, barRoutesKey{}, paths)
	}
	return ctx
}

func (gd *gridDiagram) barRoutes(edges []*d2graph.Edge) map[*d2graph.Edge][2]geo.Point {
	bars := gd.barNeighbors()
	if gd.mapped == nil && len(bars) == 0 {
		return nil
	}

	// Parallel and reciprocal connections need separate lanes. Count even
	// the labeled edges that will be left to the router.
	count := make(map[cellPair]int, len(edges))
	for _, e := range edges {
		count[cellPair{e.Src, e.Dst}]++
	}
	var paths map[*d2graph.Edge][2]geo.Point
	for _, e := range edges {
		src, dst := e.Src, e.Dst
		forward, reverse := cellPair{src, dst}, cellPair{dst, src}
		if count[forward]+count[reverse] != 1 || e.Label.Value != "" || e.HasIcon() ||
			e.SrcArrowhead != nil || e.DstArrowhead != nil || e.SrcEdge != nil || e.DstEdge != nil ||
			!plainCell(src) || !plainCell(dst) || touchingFaces(src.Box, dst.Box) {
			continue
		}
		a, b := src.Center(), dst.Center()
		if gd.mapped != nil {
			if !alignMapEdge(src, dst, a, b) {
				continue
			}
		} else {
			bar, cell := a, b
			if bars[reverse] {
				bar, cell = b, a
			} else if !bars[forward] {
				continue
			}
			if gd.rowDirected {
				bar.X = cell.X
			} else {
				bar.Y = cell.Y
			}
		}
		path := []*geo.Point{a, b}
		e.TraceToShape(path, 0, 1)
		if paths == nil {
			paths = make(map[*d2graph.Edge][2]geo.Point)
		}
		paths[e] = [2]geo.Point{*path[0], *path[1]}
	}
	return paths
}
