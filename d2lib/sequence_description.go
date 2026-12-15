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
		from, to := e.SequenceEndpoints()
		sender, receiver := from.SequenceDiagramActor(), to.SequenceDiagramActor()
		if sender == nil || receiver == nil {
			return ""
		}
		if it.Gap != nil {
			gap, _ := strconv.Atoi(it.Gap.Value)
			// A zero gap follows the return of a self-call or the tip of
			// a slant. Waits stay flat even with a height assigned.
			var height int
			if e.HeightAttr != nil {
				height, _ = strconv.Atoi(e.HeightAttr.Value)
			}
			if gap < 0 || gap == 0 && (e.IsSequenceSeparator() || sender != receiver && height == 0) {
				return ""
			}
		}
		a, b, msg := spokenLabel(sender.Label.Value), spokenLabel(receiver.Label.Value), spokenLabel(e.Label.Value)
		if a == "" || b == "" || msg == "" {
			return ""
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
		// Keep every action under its condition until the next alternative
		// or the first shared step after the decision.
		if branch != nil && branch == prior {
			out.WriteString(", then ")
		} else if out.Len() != 0 {
			out.WriteString(". ")
			if prior != nil {
				switch {
				case branch == nil && len(prior.Parent.ChildrenArray) == 2:
					out.WriteString("After either outcome, ")
				case branch == nil:
					out.WriteString("After the decision, ")
				case branch.Parent != prior.Parent:
					out.WriteString("The paths rejoin. ")
				}
			}
		}
		if branch != nil && branch != prior {
			// Read the author's question once, before the first alternative.
			// An unnamed frame has only its internal ID.
			if (prior == nil || prior.Parent != branch.Parent) && branch.Parent.SequenceDecisionTitle {
				if title := spokenLabel(branch.Parent.Label.Value); title != "" {
					out.WriteString(title)
					if last, _ := utf8.DecodeLastRuneInString(title); !strings.ContainsRune(".?!:…。？！", last) {
						out.WriteByte('.')
					}
					out.WriteByte(' ')
				}
			}
			label := spokenGuard(branch.Label.Value)
			if label == "" {
				return ""
			}
			if strings.EqualFold(label, "otherwise") {
				out.WriteString("Otherwise, ")
			} else {
				out.WriteString("If " + label + ", ")
			}
		}
		switch {
		case e.IsSequenceSeparator():
			switch {
			case sender == receiver:
				out.WriteString(a + " waits")
			case branch != nil || prior != nil:
				out.WriteString("wait")
			default:
				out.WriteString("Wait")
			}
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
		prior = branch
		if utf8.RuneCountInString(out.String()) >= 600 {
			return ""
		}
	}
	out.WriteByte('.')
	return out.String()
}

func spokenGuard(label string) string {
	// Strip one enclosing pair from [User == owners[0]]. In a guard
	// like [User] == owners[0], both pairs belong to the expression.
	if len(label) >= 2 && label[0] == '[' && label[len(label)-1] == ']' {
		depth := 0
		for i, r := range label {
			switch r {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 && i < len(label)-1 {
					return label
				}
			}
		}
		label = strings.TrimSpace(label[1 : len(label)-1])
	}
	first, n := utf8.DecodeRuneInString(label)
	if !unicode.IsUpper(first) || n == len(label) {
		return label
	}
	// Lowercase ordinary sentence-case words after “If”. Keep the spelling
	// of expressions, acronyms and mixed-case identifiers.
	for _, r := range label[n:] {
		if r != ' ' && !unicode.IsLower(r) {
			return label
		}
	}
	return string(unicode.ToLower(first)) + label[n:]
}

func spokenLabel(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
