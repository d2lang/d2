package d2compiler

import (
	"fmt"
	"sort"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
)

// Only activity that survives overlays separates declarations in the
// drawing. Build the position index lazily for repeated event IDs.
func (c *compiler) warnReusedSequenceIDs(items []d2graph.SequenceItem, events []*d2graph.Object) {
	var activity []int
	for _, o := range events {
		if !o.IsSequenceDiagramEvent() || len(o.References) < 2 {
			continue
		}
		if activity == nil {
			activity = make([]int, 0, len(items))
			for _, it := range items {
				if it.Edge == nil && (it.Object.IsSequenceDiagramGroup() || it.Object.IsSequenceDiagramBranch() || it.Object.IsSequenceDiagramSpan()) {
					continue
				}
				if c.directKey(it.Key) {
					activity = append(activity, it.Key.Range.Start.Byte)
				}
			}
			sort.Ints(activity)
		}
		c.warnReusedEvent(o, activity)
	}

	spans := make(map[*d2graph.Object]*branchCall)
	for _, it := range items {
		if it.Edge == nil {
			continue
		}
		for _, span := range []*d2graph.Object{it.Edge.Src, it.Edge.Dst} {
			if len(span.References) < 4 || len(span.ChildrenArray) != 0 || !span.IsSequenceDiagramSpan() {
				continue
			}
			call := spans[span]
			if call == nil {
				call = &branchCall{skip: !span.SequenceEndpointOnly()}
				spans[span] = call
			}
			if !call.skip {
				call.skip = !c.directKey(it.Key) || !call.visit(span, it)
			}
		}
	}
	for span, call := range spans {
		if !call.skip && call.second != nil && call.caller == nil {
			c.warnAt("reused-branch-span", call.second.Range, fmt.Sprintf("Activation %q was first called at %s. Reusing it here draws one bar through both alternatives. Use a distinct span ID for a separate call.", span.AbsID(), call.first.Range))
		}
	}
}

func (c *compiler) warnReusedEvent(o *d2graph.Object, activity []int) {
	var first branchDeclaration
	for _, ref := range o.References {
		d := c.branchDeclaration(ref, false)
		if d.key != nil && (first.key == nil || d.key.Range.Before(first.key.Range)) {
			first = d
		}
	}
	if first.key == nil {
		return
	}
	i := sort.SearchInts(activity, first.key.Range.End.Byte)
	if i == len(activity) {
		return
	}
	for _, ref := range o.References {
		d := c.branchDeclaration(ref, false)
		if d.key == nil || d.caption == first.caption || d.key.Range.Start.Byte <= activity[i] {
			continue
		}
		// warnBranchItem already diagnoses a conflict between alternatives.
		if first.branch != nil && d.branch != nil && first.branch != d.branch {
			continue
		}
		c.warnAt("reused-sequence-event", d.key.Range, fmt.Sprintf("Event %q was declared at %s. This caption replaces the earlier one at its original position. Use a distinct event ID to draw a later event.", o.AbsID(), first.key.Range))
	}
}

// Only diagnose independent request/return pairs. A span used outside the
// decision, a return to a different caller or an unclosed call is ambiguous.
type branchCall struct {
	branch, caller *d2graph.Object
	first, second  *d2ast.Key
	skip           bool
}

func (a *branchCall) visit(span *d2graph.Object, it d2graph.SequenceItem) bool {
	branch := it.Frame
	for branch != nil && !branch.IsSequenceDiagramBranch() {
		branch = branch.Parent
	}
	e := it.Edge
	if branch == nil || e.SrcArrow == e.DstArrow || e.Src == e.Dst || e.IsLostSequenceMessage() {
		return false
	}
	from, to := e.SequenceEndpoints()
	if a.caller != nil {
		if branch != a.branch || from != span || to != a.caller {
			return false
		}
		a.caller = nil
		return true
	}
	if to != span {
		return false
	}
	if a.branch == nil {
		a.first = it.Key
	} else if branch.Parent != a.branch.Parent {
		return false
	} else if branch != a.branch && a.second == nil {
		a.second = it.Key
	}
	a.caller, a.branch = from, branch
	return true
}
