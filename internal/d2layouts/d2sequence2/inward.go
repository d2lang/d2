package sequencediagram

import (
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

// The row solver lets a right-facing loop share an instant with a call
// from the left. A reflected loop must clear that call, including its
// arrowhead and any labels, as well as the objects on neighboring lanes.
// Test only the final candidate and leave all explicit times untouched.
func (d *diagram) loopsClear() bool {
	// Keep the marks belonging to each row contiguous. Test the actual
	// legs separately so the receiving activation can begin inside a loop.
	var marks []captionObstacle
	offsets := make([]int, len(d.timeline)+1)
	for i, it := range d.timeline {
		if it.edge != nil {
			var c d2target.Connection
			d.exportMessage(&c, it.edge)
			marks = messageObstacles(marks, &c, i)
			marks = arrowheadObstacles(marks, &c, i)
		}
		offsets[i+1] = len(marks)
	}
	var bodies []bounds
	for _, o := range d.graph.Objects {
		if o.IsSequenceDiagramGroup() || o.IsSequenceDiagramActorGroup() || o.IsSequenceDiagramCheckpoint() || o.SequenceNoteContinuation {
			continue
		}
		bodies = append(bodies, objectBounds(o))
	}
	for i, it := range d.timeline {
		if !it.loopLeft {
			continue
		}
		b := edgeBounds(it.edge)
		b.minY -= label.PADDING
		b.maxY += label.PADDING
		for _, mark := range marks {
			if mark.row != i && b.overlaps(mark.at(b)) {
				return false
			}
		}
		for _, body := range bodies {
			if !b.overlaps(body) {
				continue
			}
			for _, leg := range marks[offsets[i]:offsets[i+1]] {
				if leg.overlaps(body) {
					return false
				}
			}
		}
	}
	return true
}
