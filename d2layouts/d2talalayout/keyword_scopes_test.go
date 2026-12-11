package d2talalayout

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
)

// requireKeywordScopesRanked fails t when a laid-out diagram draws a one-way
// connection of a scope with shape: hierarchy against that scope's direction
// (see backwardInKeywordScopes).
func requireKeywordScopesRanked(t testing.TB, g *d2graph.Graph) {
	t.Helper()
	if back := backwardInKeywordScopes(g); len(back) > 0 {
		t.Errorf("%d one-way connections do not run forward in their keyword scope:\n  %s", len(back), strings.Join(back, "\n  "))
	}
}

// backwardInKeywordScopes lists the one-way connections that a laid-out
// diagram does not draw forward in a scope with shape: hierarchy, the diagram
// or a container. A connection belongs to the lowest scope that holds both
// its ends, and joins the two children of that scope, its blocks, that are or
// hold its ends. It runs forward when the box of its head, or of the head's
// block, starts where the box of its tail, or of the tail's block, ends, or
// later, along the scope's own direction, down when the scope has none, to
// within a pixel. Exempt are connections whose blocks lie on a cycle of the
// scope's one-way connections, a strip of steps counting as one block
// (stepStrips), loops, connections between a container and what it holds,
// and the parts of the drawing that D2 places itself: the inside of sequence
// diagrams, and shapes near a constant position such as top-center, which D2
// puts at the edge of the drawing after the layout.
func backwardInKeywordScopes(g *d2graph.Graph) []string {
	type link struct {
		tail, head, from, to *d2graph.Object
	}
	links := make(map[*d2graph.Object][]link)
	next := make(map[*d2graph.Object][]*d2graph.Object)
	strips := stepStrips(g)
	block := func(obj *d2graph.Object) *d2graph.Object {
		if first, ok := strips[obj]; ok {
			return first
		}
		return obj
	}
	for _, e := range g.Edges {
		if e.SrcArrow == e.DstArrow {
			continue
		}
		tail, head := e.Src, e.Dst
		if e.SrcArrow {
			tail, head = e.Dst, e.Src
		}
		if tail == head || keywordScopeHolds(tail, head) || keywordScopeHolds(head, tail) ||
			placedByD2(tail) || placedByD2(head) {
			continue
		}
		scope := tail.Parent
		for !keywordScopeHolds(scope, head) {
			scope = scope.Parent
		}
		if !strings.EqualFold(scope.Shape.Value, d2target.ShapeHierarchy) {
			continue
		}
		from, to := keywordScopeChild(scope, tail), keywordScopeChild(scope, head)
		links[scope] = append(links[scope], link{tail, head, from, to})
		next[block(from)] = append(next[block(from)], block(to))
	}
	reaches := func(start, goal *d2graph.Object) bool {
		seen := map[*d2graph.Object]bool{start: true}
		stack := []*d2graph.Object{start}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if n == goal {
				return true
			}
			for _, m := range next[n] {
				if !seen[m] {
					seen[m] = true
					stack = append(stack, m)
				}
			}
		}
		return false
	}
	var back []string
	for _, scope := range append([]*d2graph.Object{g.Root}, g.Objects...) {
		dir := scope.Direction.Value
		if dir == "" {
			dir = "down"
		}
		for _, l := range links[scope] {
			if reaches(block(l.to), block(l.from)) || drawnForwardIn(dir, l.tail, l.head) || drawnForwardIn(dir, l.from, l.to) {
				continue
			}
			name := scope.AbsID()
			if scope == g.Root {
				name = "the diagram"
			}
			back = append(back, fmt.Sprintf("%s -> %s in %s, %s", l.tail.AbsID(), l.head.AbsID(), name, dir))
		}
	}
	return back
}

// stepStrips maps each step of a drawn strip to the strip's first step. A
// strip is two steps or more side by side in one container whose chevrons
// interlock: each starts where the one before it advances to, on the same
// line. TALA draws a fused run of steps so and takes the connections between
// them out of the drawing, and ranks the strip as one block.
func stepStrips(g *d2graph.Graph) map[*d2graph.Object]*d2graph.Object {
	steps := make(map[*d2graph.Object][]*d2graph.Object)
	for _, obj := range g.Objects {
		if obj.TopLeft != nil && strings.EqualFold(obj.Shape.Value, d2target.ShapeStep) {
			steps[obj.Parent] = append(steps[obj.Parent], obj)
		}
	}
	strips := make(map[*d2graph.Object]*d2graph.Object)
	for _, row := range steps {
		slices.SortFunc(row, func(a, b *d2graph.Object) int {
			return cmp.Or(cmp.Compare(a.TopLeft.Y, b.TopLeft.Y), cmp.Compare(a.TopLeft.X, b.TopLeft.X))
		})
		for i := 1; i < len(row); i++ {
			a, b := row[i-1], row[i]
			advance := layoutgraph.SequenceAdvance(a.Width)
			if math.Abs(b.TopLeft.Y-a.TopLeft.Y) <= 0.5 && math.Abs(b.TopLeft.X-a.TopLeft.X-advance) <= 0.5 {
				first, ok := strips[a]
				if !ok {
					first = a
					strips[a] = a
				}
				strips[b] = first
			}
		}
	}
	return strips
}

// keywordScopeHolds reports whether scope is or holds obj.
func keywordScopeHolds(scope, obj *d2graph.Object) bool {
	for ; obj != nil; obj = obj.Parent {
		if obj == scope {
			return true
		}
	}
	return false
}

// keywordScopeChild returns the child of scope that is or holds obj.
func keywordScopeChild(scope, obj *d2graph.Object) *d2graph.Object {
	for obj.Parent != scope {
		obj = obj.Parent
	}
	return obj
}

// placedByD2 reports whether D2 rather than the layout places obj: inside a
// sequence diagram, or at or inside a shape near a constant position.
func placedByD2(obj *d2graph.Object) bool {
	if obj.IsConstantNear() {
		return true
	}
	for p := obj.Parent; p != nil; p = p.Parent {
		if p.IsSequenceDiagram() || p.IsConstantNear() {
			return true
		}
	}
	return false
}

// drawnForwardIn reports whether the box of b starts where the box of a ends,
// or later, along dir, to within a pixel.
func drawnForwardIn(dir string, a, b *d2graph.Object) bool {
	ax, ay, bx, by := a.TopLeft.X, a.TopLeft.Y, b.TopLeft.X, b.TopLeft.Y
	switch dir {
	case "up":
		return by+b.Height <= ay+1
	case "right":
		return bx >= ax+a.Width-1
	case "left":
		return bx+b.Width <= ax+1
	default:
		return by >= ay+a.Height-1
	}
}
