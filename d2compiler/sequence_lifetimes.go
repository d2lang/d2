package d2compiler

import "github.com/d2lang/d2/d2graph"

type sequenceLifetime struct {
	pending   bool
	hasDelete bool
	deleted   bool
	branch    *d2graph.Object
}

// Look ahead for both endpoints. An actor with a creation starts out absent.
// A missing deletion can be diagnosed at the branch-local creation itself.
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
		} else {
			lifetimes[span.Parent].hasDelete = true
		}
	}
	return lifetimes
}

// Branches are consecutive on the timeline. Matching the innermost branch
// keeps the entire lifetime on one path, even across ordinary nested frames.
func lifetimeBranch(frame *d2graph.Object) *d2graph.Object {
	for ; frame != nil && !frame.IsSequenceDiagram(); frame = frame.Parent {
		if frame.IsSequenceDiagramBranch() {
			return frame
		}
	}
	return nil
}

func (c *compiler) checkSequenceLifetime(life *sequenceLifetime, actor *d2graph.Object, event string, it d2graph.SequenceItem) {
	if life == nil {
		return
	}
	switch {
	case event == "create":
		if it.Edge.Src.SequenceDiagramActor() == it.Edge.Dst.SequenceDiagramActor() {
			c.errorf(it.Key, "actor %s cannot create itself", actor.AbsID())
		} else if !life.pending {
			c.errorf(it.Key, "actor %s can only be created once. Use %s.\"create\" for an ordinary span", actor.AbsID(), actor.AbsID())
		} else {
			life.branch = lifetimeBranch(it.Frame)
			if life.branch != nil && !life.hasDelete {
				c.errorf(it.Key, "add %s.delete in the same branch or move %s.create outside the branched edge-group", actor.AbsID(), actor.AbsID())
			}
		}
		life.pending = false
	case life.pending:
		c.errorf(it.Key, "actor %s is used before creation. Move this item after %s.create or use %s.\"create\" for an ordinary span", actor.AbsID(), actor.AbsID(), actor.AbsID())
	case event == "delete":
		if life.deleted {
			c.errorf(it.Key, "actor %s can only be deleted once. Use %s.\"delete\" for an ordinary span", actor.AbsID(), actor.AbsID())
		} else if lifetimeBranch(it.Frame) != life.branch {
			c.errorf(it.Key, "place %s.create and %s.delete in the same branch or keep both outside the branched edge-group", actor.AbsID(), actor.AbsID())
		} else {
			life.deleted = true
		}
	case life.deleted:
		c.errorf(it.Key, "actor %s is used after deletion. Move this item before %s.delete or use %s.\"delete\" for an ordinary span", actor.AbsID(), actor.AbsID(), actor.AbsID())
	}
}
