package d2compiler

import (
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
)

// assignBranchNumbers changes only the display text. Connection IDs and
// global sequence numbers stay stable when a frame opts into path numbering.
func assignBranchNumbers(items []d2graph.SequenceItem, frames []*d2graph.Object) {
	if !slices.ContainsFunc(frames, func(f *d2graph.Object) bool {
		return f.Sequence != nil && f.Sequence.Branched && f.Sequence.Numbered
	}) {
		return
	}

	type path struct {
		step   int
		suffix string
		parent *path
	}
	type choice struct {
		incoming int
		next     int
	}
	var root path
	choices := make(map[*d2graph.Object]*choice)
	paths := make(map[*d2graph.Object]*path)
	var branches []*d2graph.Object
	for _, item := range items {
		// A branch gets its letter at its first timeline row, even if that
		// is a wait, note, or empty branch. Styles carry no order here.
		frame := item.Frame
		if item.Object.IsSequenceDiagramBranch() {
			frame = item.Object
		}
		branches = branches[:0]
		for f := frame; f != nil && !f.IsSequenceDiagram(); f = f.Parent {
			if f.IsSequenceDiagramBranch() && f.Parent.Sequence.Numbered {
				branches = append(branches, f)
			}
		}
		current := &root
		for _, branch := range slices.Backward(branches) {
			if paths[branch] == nil {
				// All alternatives start at the same incoming step. A prior
				// alternative may already have advanced the enclosing path.
				group := choices[branch.Parent]
				if group == nil {
					group = &choice{incoming: current.step}
					choices[branch.Parent] = group
				}
				prefix := current.suffix
				if prefix != "" {
					prefix += "."
				}
				paths[branch] = &path{group.incoming, prefix + branchLetters(group.next), current}
				group.next++
			}
			current = paths[branch]
		}
		edge := item.Edge
		if edge == nil || edge.SequenceNumber == 0 {
			continue
		}
		current.step++
		if current.suffix != "" || current.step != edge.SequenceNumber {
			edge.SequenceNumberText = strconv.Itoa(current.step) + current.suffix
		}
		// A join resumes after the longest alternative, even when the last
		// alternative is shorter or contains only waits.
		for p := current.parent; p != nil && p.step < current.step; p = p.parent {
			p.step = current.step
		}
	}
}

// branchLetters continues after z with aa, ab, ...
func branchLetters(index int) string {
	if index < 26 {
		return string(rune('a' + index))
	}
	return branchLetters(index/26-1) + string(rune('a'+index%26))
}
