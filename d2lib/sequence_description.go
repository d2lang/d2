package d2lib

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/d2lang/d2/d2graph"
)

// The fallback is a short reading of the whole exchange. For timelines
// requiring interpretation (payloads, simultaneous sends, etc.), leave the
// description to the author instead of narrating a partial or serial story.
func sequenceDescription(g *d2graph.Graph) string {
	if len(g.Edges) == 0 || len(g.Edges) > 12 {
		return ""
	}
	var frames []*d2graph.Object
	for _, o := range g.Objects {
		if o.SequenceTimelineOwner() != g.Root || o.Style.Opacity != nil || o.Language != "" {
			return ""
		}
		switch {
		case o.IsSequenceDiagramGroup(), o.IsSequenceDiagramBranch():
			frames = append(frames, o)
		case o.IsSequenceDiagramActor(), o.IsSequenceDiagramSpan(), o.IsSequenceDiagramActorGroup(),
			o.IsSequenceDiagramCheckpoint(), o.IsSequenceDiagramActorRepeat():
		default:
			return ""
		}
	}
	var out strings.Builder
	var prior *d2graph.Object
	for _, it := range d2graph.SequenceTimeline(g.Edges, nil, nil, frames) {
		e := it.Edge
		if e == nil || e.Style.Opacity != nil || e.Language != "" || e.SrcArrow && e.DstArrow {
			return ""
		}
		if it.Gap != nil {
			gap, _ := strconv.Atoi(it.Gap.Value)
			if gap < 0 || gap == 0 && (e.HeightAttr == nil || e.HeightAttr.Value == "0") {
				return ""
			}
		}
		from, to := e.SequenceEndpoints()
		sender, receiver := from.SequenceDiagramActor(), to.SequenceDiagramActor()
		if sender == nil || receiver == nil {
			return ""
		}
		a, b, msg := spokenLabel(sender.Label.Value), spokenLabel(receiver.Label.Value), spokenLabel(e.Label.Value)
		if a == "" || b == "" || msg == "" {
			return ""
		}
		if out.Len() != 0 {
			out.WriteByte(' ')
		}
		var branch *d2graph.Object
		for f := it.Frame; f != nil && f != g.Root; f = f.Parent {
			if f.IsSequenceDiagramBranch() {
				if branch != nil {
					return ""
				}
				branch = f
			}
		}
		guard := branch != nil && branch != prior
		if guard {
			label := strings.TrimSpace(strings.Trim(spokenLabel(branch.Label.Value), "[]"))
			if label == "" {
				return ""
			}
			// Preserve acronyms and the case of identifiers in the guard.
			r, n := utf8.DecodeRuneInString(label)
			if next, _ := utf8.DecodeRuneInString(label[n:]); unicode.IsLower(next) {
				label = string(unicode.ToLower(r)) + label[n:]
			}
			out.WriteString("If " + label + ", ")
		}
		prior = branch
		switch {
		case e.IsSequenceSeparator():
			wait := "Wait"
			if guard {
				wait = "wait"
			}
			out.WriteString(wait)
			msg = strings.TrimSuffix(msg, ".")
			if first, rest, _ := strings.Cut(msg, " "); strings.EqualFold(first, "wait") {
				msg = rest
			}
			if msg != "" {
				out.WriteString(" " + msg)
			}
		case e.IsLostSequenceMessage():
			out.WriteString(a + " sends “" + msg + "” but it never reaches " + b)
		case to.SequenceBoundary:
			verb := " creates "
			if to.SequenceLifetimeEvent() == "delete" {
				verb = " deletes "
			}
			out.WriteString(a + verb + b + " with “" + msg + "”")
		case sender == receiver:
			out.WriteString(a + " sends “" + msg + "” to itself")
		default:
			out.WriteString(a + " sends “" + msg + "” to " + b)
		}
		out.WriteByte('.')
		if utf8.RuneCountInString(out.String()) > 600 {
			return ""
		}
	}
	return out.String()
}

func spokenLabel(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
