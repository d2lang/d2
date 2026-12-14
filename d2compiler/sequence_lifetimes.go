package d2compiler

import "github.com/d2lang/d2/d2graph"

type sequenceLifetime struct {
	pending bool
	deleted bool
}

// Determine which actors start out absent before walking the timeline. An
// actor with only a deletion starts at the top like an ordinary participant.
func sequenceLifetimes(spans []*d2graph.Object) map[*d2graph.Object]*sequenceLifetime {
	var lifetimes map[*d2graph.Object]*sequenceLifetime
	for _, span := range spans {
		event := span.SequenceLifetimeEvent()
		if event == "" {
			continue
		}
		if lifetimes == nil {
			lifetimes = make(map[*d2graph.Object]*sequenceLifetime)
		}
		if lifetimes[span.Parent] == nil {
			lifetimes[span.Parent] = &sequenceLifetime{}
		}
		if event == "create" {
			lifetimes[span.Parent].pending = true
		}
	}
	return lifetimes
}

func (c *compiler) checkSequenceLifetime(life *sequenceLifetime, actor *d2graph.Object, event string, it d2graph.SequenceItem) {
	if life == nil {
		return
	}
	if event != "" {
		// Alternative paths share one drawn lifeline. A boundary belonging
		// to only one alternative cannot describe its siblings.
		for frame := it.Frame; frame != nil && !frame.IsSequenceDiagram(); frame = frame.Parent {
			if frame.IsSequenceDiagramBranch() {
				// Avoid blaming subsequent messages for this misplaced boundary.
				if event == "create" {
					life.pending = false
				}
				c.errorf(it.Key, "move %s.%s outside the branched edge-group so all branches share the same actor lifetime", actor.AbsID(), event)
				return
			}
		}
	}
	switch {
	case event == "create":
		if it.Edge.Src.SequenceDiagramActor() == it.Edge.Dst.SequenceDiagramActor() {
			c.errorf(it.Key, "actor %s cannot create itself", actor.AbsID())
		} else if !life.pending {
			c.errorf(it.Key, "actor %s can only be created once. Use %s.\"create\" for an ordinary span", actor.AbsID(), actor.AbsID())
		}
		life.pending = false
	case life.pending:
		c.errorf(it.Key, "actor %s is used before creation. Move this item after %s.create or use %s.\"create\" for an ordinary span", actor.AbsID(), actor.AbsID(), actor.AbsID())
	case event == "delete":
		if life.deleted {
			c.errorf(it.Key, "actor %s can only be deleted once. Use %s.\"delete\" for an ordinary span", actor.AbsID(), actor.AbsID())
		}
		life.deleted = true
	case life.deleted:
		c.errorf(it.Key, "actor %s is used after deletion. Move this item before %s.delete or use %s.\"delete\" for an ordinary span", actor.AbsID(), actor.AbsID(), actor.AbsID())
	}
}
