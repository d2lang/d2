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
	// A displayed name can occur on several lifelines in different groups.
	names := make(map[string]int)
	var frames []*d2graph.Object
	for _, o := range g.Objects {
		if o.SequenceTimelineOwner() != g.Root || o.Style.Opacity != nil || o.Language != "" {
			return ""
		}
		switch {
		case o.IsSequenceDiagramGroup(), o.IsSequenceDiagramBranch():
			frames = append(frames, o)
		case o.IsSequenceDiagramActor():
			names[spokenLabel(o.Label.Value)]++
		case o.IsSequenceDiagramSpan(), o.IsSequenceDiagramActorGroup(),
			o.IsSequenceDiagramCheckpoint(), o.IsSequenceDiagramActorRepeat():
		default:
			return ""
		}
	}
	var out strings.Builder
	// Share the write path across the many short phrases. Inlining a
	// separate copy at each call site adds over 3 KB to the CLI.
	write := out.WriteString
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
		a, b, msg := spokenActor(sender, names), spokenActor(receiver, names), spokenLabel(e.Label.Value)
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
			write(", then ")
		} else if out.Len() != 0 {
			write(". ")
			if prior != nil {
				switch {
				case branch == nil && len(prior.Parent.ChildrenArray) == 2:
					write("After either outcome, ")
				case branch == nil:
					write("After the decision, ")
				case branch.Parent != prior.Parent:
					write("The paths rejoin. ")
				}
			}
		}
		if branch != nil && branch != prior {
			// Read the author's question once, before the first alternative.
			// An unnamed frame has only its internal ID.
			if (prior == nil || prior.Parent != branch.Parent) && branch.Parent.SequenceDecisionTitle {
				if title := spokenLabel(branch.Parent.Label.Value); title != "" {
					write(title)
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
			write(label + ", ")
		}
		switch {
		case e.IsSequenceSeparator():
			switch {
			case sender == receiver:
				write(a + " waits")
			case branch != nil || prior != nil:
				write("wait")
			default:
				write("Wait")
			}
			msg = strings.TrimSuffix(msg, ".")
			first, rest, _ := strings.Cut(msg, " ")
			if strings.EqualFold(first, "wait") || strings.EqualFold(first, "waiting") {
				msg = rest
			}
			if msg != "" {
				write(" " + msg)
			}
		case e.IsLostSequenceMessage():
			write(a + " sends “" + msg + "” but it never reaches " + b)
		case to.SequenceBoundary:
			verb := " creates "
			if to.SequenceLifetimeEvent() == "delete" {
				verb = " deletes "
			}
			write(a + verb + b + " with “" + msg + "”")
		case sender == receiver:
			write(a + " sends “" + msg + "” to itself")
		default:
			write(a + " sends “" + msg + "” to " + b)
		}
		// Endpoint labels can be the only difference between two outcomes.
		// Follow message direction. A wait has participants but no sender.
		ends := [2]*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead}
		if e.SrcArrow {
			ends[0], ends[1] = ends[1], ends[0]
		}
		endNames := [2]string{"sender", "receiver"}
		if e.IsSequenceSeparator() {
			endNames = [2]string{a, b}
		}
		hasEndpoint := false
		for i, attr := range ends {
			if attr == nil {
				continue
			}
			label := spokenLabel(attr.Label.Value)
			if label == "" {
				continue
			}
			if hasEndpoint {
				write(", ")
			} else {
				write(" (")
				hasEndpoint = true
			}
			write(endNames[i])
			write(" label “")
			write(label)
			write("”")
		}
		if hasEndpoint {
			write(")")
		}
		prior = branch
		if utf8.RuneCountInString(out.String()) >= 600 {
			return ""
		}
	}
	out.WriteByte('.')
	return out.String()
}

func spokenActor(actor *d2graph.Object, names map[string]int) string {
	name := spokenLabel(actor.Label.Value)
	if name == "" || names[name] < 2 {
		return name
	}
	var path string
	for group := actor.Parent; group.IsSequenceDiagramActorGroup(); group = group.Parent {
		if label := spokenLabel(group.Label.Value); label != "" {
			if path != "" {
				label += " / " + path
			}
			path = label
		}
	}
	if path == "" {
		return name
	}
	return name + " (" + path + ")"
}

func spokenGuard(label string) string {
	label = spokenLabel(label)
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
					return "If " + label
				}
			}
		}
		label = strings.TrimSpace(label[1 : len(label)-1])
	}
	if label == "" {
		return ""
	}
	// A guard can already be a conditional phrase. Match whole words
	// so identifiers such as IfReady keep their spelling.
	word, rest, _ := strings.Cut(label, " ")
	switch {
	case strings.EqualFold(label, "otherwise"), strings.EqualFold(label, "else"):
		return "Otherwise"
	case rest != "" && strings.EqualFold(word, "if"):
		return "If " + rest
	case rest != "" && strings.EqualFold(word, "when"):
		return "When " + rest
	case strings.EqualFold(word, "else"):
		if next, condition, ok := strings.Cut(rest, " "); ok && strings.EqualFold(next, "if") {
			return "Else if " + condition
		}
	}

	// Lowercase ordinary sentence-case words after “If”. Keep the spelling
	// of expressions, acronyms and mixed-case identifiers.
	first, n := utf8.DecodeRuneInString(label)
	if unicode.IsUpper(first) && n < len(label) {
		for _, r := range label[n:] {
			if r != ' ' && !unicode.IsLower(r) {
				return "If " + label
			}
		}
		label = string(unicode.ToLower(first)) + label[n:]
	}
	return "If " + label
}

func spokenLabel(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
