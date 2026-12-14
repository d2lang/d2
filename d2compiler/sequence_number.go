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
	var root path
	paths := make(map[*d2graph.Object]*path)
	var branches []*d2graph.Object
	for _, item := range items {
		edge := item.Edge
		if edge == nil || edge.SequenceNumber == 0 {
			continue
		}

		branches = branches[:0]
		for f := item.Frame; f != nil && !f.IsSequenceDiagram(); f = f.Parent {
			if f.IsSequenceDiagramBranch() && f.Parent.Sequence.Numbered {
				branches = append(branches, f)
			}
		}
		current := &root
		for _, branch := range slices.Backward(branches) {
			if paths[branch] == nil {
				// Capture the incoming step once for all siblings, including empty
				// alternatives. Each nested choice adds one letter to the path.
				prefix := current.suffix
				if prefix != "" {
					prefix += "."
				}
				for i, sibling := range branch.Parent.SequenceChildren() {
					paths[sibling] = &path{current.step, prefix + branchLetters(i), current}
				}
			}
			current = paths[branch]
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
