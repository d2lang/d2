package d2talalayout

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

type stepScopeCase struct{ name, source string }

// Step runs in a scope that may write `layout: hierarchical`. {SCOPE} receives
// the keyword and a direction.
var stepScopeCases = []stepScopeCase{
	{"steps leading to other shapes", `{SCOPE}
order: {shape: step}
pack: {shape: step}
ship: {shape: step}
order -> pack -> ship
cart -> order
pack -> label printer
ship -> invoice
invoice -> ledger
`},
	{"branching steps", `{SCOPE}
plan: {shape: step}
build: {shape: step}
test: {shape: step}
docs: {shape: step}
plan -> build -> test
build -> docs
idea -> plan
test -> release
docs -> release
`},
	{"steps in a container", `{SCOPE}
factory: {
  {SCOPE}
  cut: {shape: step}
  weld: {shape: step}
  paint: {shape: step}
  cut -> weld -> paint
}
steel -> factory.cut
factory.paint -> showroom
factory.weld -> inspector
`},
	{"path leaving and entering the steps", `{SCOPE}
draft: {shape: step}
review: {shape: step}
publish: {shape: step}
draft -> review -> publish
draft -> editor
editor -> publish
publish -> readers
`},
	{"two runs one after the other", `{SCOPE}
wash: {shape: step}
dry: {shape: step}
fold: {shape: step}
sort: {shape: step}
iron: {shape: step}
bag: {shape: step}
wash -> dry -> fold
sort -> iron -> bag
basket -> wash
fold -> cart
cart -> sort
bag -> shelf
dry -> lint
`},
	{"two runs feeding each other", `{SCOPE}
a1: {shape: step}
a2: {shape: step}
b1: {shape: step}
b2: {shape: step}
a1 -> a2
b1 -> b2
a1 -> m1 -> b2
b1 -> m2 -> a2
`},
	{"branches from inside the steps", `{SCOPE}
s1: {shape: step}
s2: {shape: step}
s3: {shape: step}
s4: {shape: step}
s1 -> s2 -> s3 -> s4
s2 -> left wing
s2 -> right wing
s3 -> tail
head -> s1
`},
	{"steps on a cycle", `{SCOPE}
open: {shape: step}
work: {shape: step}
close: {shape: step}
open -> work -> close
close -> reopen
reopen -> open
start -> open
close -> done
`},
	{"undirected steps", `{SCOPE}
aa: {shape: step}
bb: {shape: step}
cc: {shape: step}
aa -- bb -- cc
aa -> x1
bb -> x2
cc -> x3
x1 -> end
x3 -> end
`},
}

var stepScopeDirections = []string{"right", "down", "left", "up", ""}

func stepScopeSource(template, keyword, direction string) string {
	var scope strings.Builder
	if keyword != "" {
		scope.WriteString(keyword + "\n")
	}
	if direction != "" {
		scope.WriteString("direction: " + direction + "\n")
	}
	return strings.ReplaceAll(template, "{SCOPE}", scope.String())
}

var stepScopeWord = regexp.MustCompile(`[a-z][a-z0-9]*`)

// renameStepScope gives every shape a new name, in the reverse alphabetical
// order of the written names.
func renameStepScope(template string) string {
	kept := map[string]bool{"shape": true, "step": true}
	names := map[string]string{}
	return stepScopeWord.ReplaceAllStringFunc(template, func(word string) string {
		if kept[word] {
			return word
		}
		if _, ok := names[word]; !ok {
			names[word] = fmt.Sprintf("n%02d", 99-len(names))
		}
		return names[word]
	})
}

// reorderStepScope declares every shape first, in the reverse of the
// written order.
func reorderStepScope(t *testing.T, source string) string {
	t.Helper()
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, obj := range slices.Backward(g.Objects) {
		declared = append(declared, obj.AbsID())
	}
	return strings.Join(declared, "\n") + "\n" + source
}

// layoutStepScope lays the source out and returns its connections as
// written: a step transition fused into chevrons leaves the drawing.
func layoutStepScope(t *testing.T, source string) (*d2graph.Graph, []*d2graph.Edge) {
	t.Helper()
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	written := slices.Clone(g.Edges)
	if err := Layout(t.Context(), g, &Options{Seeds: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	return g, written
}

// backwardInRankedScopes lists the one-way connections that do not run
// forward in a scope written with `layout: hierarchical`. A connection belongs to
// the scope holding its ends in two different children, and may run backward
// only between children on a common cycle. A transition fused into
// interlocking chevrons is not drawn: it runs forward only where the ranks
// run right, the way the chevrons point, and the two steps share a row.
func backwardInRankedScopes(g *d2graph.Graph, written []*d2graph.Edge) []string {
	drawn := make(map[*d2graph.Edge]bool, len(g.Edges))
	for _, e := range g.Edges {
		drawn[e] = true
	}
	type link struct {
		edge     *d2graph.Edge
		from, to *d2graph.Object
	}
	var scopes []*d2graph.Object
	links := map[*d2graph.Object][]link{}
	for _, e := range written {
		if !e.DstArrow || e.SrcArrow {
			continue
		}
		scope, from, to := sharedScope(e.Src, e.Dst)
		if scope == nil || scope.Shape.Value != d2target.ShapeHierarchy {
			continue
		}
		if links[scope] == nil {
			scopes = append(scopes, scope)
		}
		links[scope] = append(links[scope], link{e, from, to})
	}
	var backward []string
	for _, scope := range scopes {
		next := map[*d2graph.Object][]*d2graph.Object{}
		for _, l := range links[scope] {
			next[l.from] = append(next[l.from], l.to)
		}
		reaches := func(from, to *d2graph.Object) bool {
			seen := map[*d2graph.Object]bool{from: true}
			queue := []*d2graph.Object{from}
			for len(queue) > 0 {
				n := queue[0]
				queue = queue[1:]
				if n == to {
					return true
				}
				for _, m := range next[n] {
					if !seen[m] {
						seen[m] = true
						queue = append(queue, m)
					}
				}
			}
			return false
		}
		direction := scope.Direction.Value
		for _, l := range links[scope] {
			if reaches(l.to, l.from) {
				continue
			}
			var forward bool
			if drawn[l.edge] {
				forward = runsForward(l.edge.Src, l.edge.Dst, direction) || runsForward(l.from, l.to, direction)
			} else {
				src, dst := l.edge.Src, l.edge.Dst
				forward = direction == "right" && 2*dst.TopLeft.X+dst.Width > 2*src.TopLeft.X+src.Width &&
					math.Abs(2*dst.TopLeft.Y+dst.Height-2*src.TopLeft.Y-src.Height) < 2
			}
			if !forward {
				backward = append(backward, l.edge.AbsID())
			}
		}
	}
	return backward
}

// sharedScope returns the innermost container holding both shapes and the
// two of its children that hold them, or nil when one shape holds the other.
func sharedScope(a, b *d2graph.Object) (scope, from, to *d2graph.Object) {
	lineage := func(o *d2graph.Object) []*d2graph.Object {
		var line []*d2graph.Object
		for ; o != nil; o = o.Parent {
			line = append(line, o)
		}
		slices.Reverse(line)
		return line
	}
	la, lb := lineage(a), lineage(b)
	k := 0
	for k < len(la) && k < len(lb) && la[k] == lb[k] {
		k++
	}
	if k == 0 || k == len(la) || k == len(lb) {
		return nil, nil, nil
	}
	return la[k-1], la[k], lb[k]
}

// runsForward reports whether b starts where a ends, or later, along the
// direction; down when none is written.
func runsForward(a, b *d2graph.Object, direction string) bool {
	switch direction {
	case "right":
		return b.TopLeft.X >= a.TopLeft.X+a.Width-1
	case "left":
		return b.TopLeft.X+b.Width <= a.TopLeft.X+1
	case "up":
		return b.TopLeft.Y+b.Height <= a.TopLeft.Y+1
	default:
		return b.TopLeft.Y >= a.TopLeft.Y+a.Height-1
	}
}

func TestHierarchyKeywordRanksStepTransitions(t *testing.T) {
	for _, tc := range stepScopeCases {
		for _, direction := range stepScopeDirections {
			for _, variant := range []string{"written", "renamed", "reordered"} {
				name := fmt.Sprintf("%s/%s/%s", tc.name, cmp.Or(direction, "none"), variant)
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					template := tc.source
					if variant == "renamed" {
						template = renameStepScope(template)
					}
					source := stepScopeSource(template, "layout: hierarchical", direction)
					if variant == "reordered" {
						source = reorderStepScope(t, source)
					}
					g, written := layoutStepScope(t, source)
					if backward := backwardInRankedScopes(g, written); len(backward) > 0 {
						t.Errorf("not forward: %v\n%s", backward, source)
					}
				})
			}
		}
	}
}

// Where the ranks run right, the way chevrons point, a run that can take one
// rank keeps its interlocking chevrons. A path that leaves the run and
// enters it again cannot, nor can both of two runs that feed each other.
func TestHierarchyKeywordKeepsRightwardStepRows(t *testing.T) {
	type transition [2]string
	want := map[string]struct {
		fused, drawn []transition
		oneFused     [2]transition
	}{
		"steps leading to other shapes":       {fused: []transition{{"order", "pack"}, {"pack", "ship"}}},
		"steps in a container":                {fused: []transition{{"factory.cut", "factory.weld"}, {"factory.weld", "factory.paint"}}},
		"two runs one after the other":        {fused: []transition{{"wash", "dry"}, {"dry", "fold"}, {"sort", "iron"}, {"iron", "bag"}}},
		"branches from inside the steps":      {fused: []transition{{"s1", "s2"}, {"s2", "s3"}, {"s3", "s4"}}},
		"steps on a cycle":                    {fused: []transition{{"open", "work"}, {"work", "close"}}},
		"undirected steps":                    {fused: []transition{{"aa", "bb"}, {"bb", "cc"}}},
		"path leaving and entering the steps": {drawn: []transition{{"draft", "review"}, {"review", "publish"}}},
		"two runs feeding each other":         {oneFused: [2]transition{{"a1", "a2"}, {"b1", "b2"}}},
	}
	for _, tc := range stepScopeCases {
		w, ok := want[tc.name]
		if !ok {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _ := layoutStepScope(t, stepScopeSource(tc.source, "layout: hierarchical", "right"))
			drawn := func(tr transition) bool {
				return slices.ContainsFunc(g.Edges, func(e *d2graph.Edge) bool {
					return e.Src.AbsID() == tr[0] && e.Dst.AbsID() == tr[1]
				})
			}
			for _, tr := range w.fused {
				if drawn(tr) {
					t.Errorf("%s -> %s is drawn, want interlocking chevrons", tr[0], tr[1])
				}
			}
			for _, tr := range w.drawn {
				if !drawn(tr) {
					t.Errorf("%s -> %s is fused, want a drawn connection", tr[0], tr[1])
				}
			}
			if a, b := w.oneFused[0], w.oneFused[1]; a[0] != "" && drawn(a) == drawn(b) {
				t.Errorf("want exactly one of %v and %v fused", a, b)
			}
		})
	}
}

// Without the keyword, steps fuse as they always have.
func TestStepsFuseWithoutHierarchyKeyword(t *testing.T) {
	for _, tc := range stepScopeCases {
		for _, direction := range []string{"right", ""} {
			t.Run(tc.name+"/"+cmp.Or(direction, "none"), func(t *testing.T) {
				t.Parallel()
				source := stepScopeSource(tc.source, "", direction)
				written, _, err := d2compiler.Compile("test.d2", strings.NewReader(source), nil)
				if err != nil {
					t.Fatal(err)
				}
				transitions := 0
				for _, e := range written.Edges {
					if e.Src.Shape.Value == d2target.ShapeStep && e.Dst.Shape.Value == d2target.ShapeStep {
						transitions++
					}
				}
				g, _ := layoutStepScope(t, source)
				fused := len(written.Edges) - len(g.Edges)
				want := transitions
				if tc.name == "branching steps" {
					want = 0
				}
				if fused != want {
					t.Errorf("%d of %d step transitions fused, want %d", fused, transitions, want)
				}
			})
		}
	}
}
