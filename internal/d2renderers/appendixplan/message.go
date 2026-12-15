package appendixplan

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Heading identifies a message in a printed appendix. It never allocates a
// shape footnote number. A long ordinal can fall back to inline numbering.
type Heading struct {
	Text       string
	Badge      *d2target.SequenceBadge
	FontFamily string
}

const BadgeGap = 7

// MessageIndex is shared by all the rows in one diagram. Only unnumbered
// messages and empty captions need a lookup of the visible participants.
type MessageIndex struct {
	actors      map[string]string
	occurrences map[string]string
	headings    map[string]Heading
}

func visibleLabel(t *d2target.Text) string {
	text := t.Label
	if t.Language == "markdown" {
		text, _ = textmeasure.MarkdownText(text)
	}
	return strings.TrimSpace(text)
}

func (m *MessageIndex) participant(id string) string {
	for key := id; key != ""; {
		if name := m.actors[key]; name != "" {
			return name
		}
		// A span, including a delete event, belongs to its actor.
		i := strings.LastIndexByte(key, '.')
		if i < 0 {
			break
		}
		key = key[:i]
	}
	return id
}

func (m *MessageIndex) participants(c *d2target.Connection) string {
	src, dst := m.participant(c.Src), m.participant(c.Dst)
	if src == dst {
		return src
	}
	switch {
	case c.SrcArrow == d2target.NoArrowhead && c.DstArrow == d2target.NoArrowhead:
		return src + " – " + dst
	case c.SrcArrow == d2target.NoArrowhead:
		return src + " → " + dst
	case c.DstArrow == d2target.NoArrowhead:
		return dst + " → " + src
	default:
		return src + " ↔ " + dst
	}
}

func (m *MessageIndex) index(d *d2target.Diagram) {
	m.actors = make(map[string]string)
	for i := range d.Shapes {
		s := &d.Shapes[i]
		if s.SequenceRole == "actor" {
			m.actors[s.ID] = visibleLabel(&s.Text)
		}
	}
	// Include repetitions with no metadata. Moving the only tooltip from
	// one occurrence of the same request to another must change the print.
	type key struct{ caption, participants string }
	duplicates := make(map[key][]string)
	for i := range d.Connections {
		c := &d.Connections[i]
		if c.SequenceRole == "message" && c.Opacity != 0 && c.SequenceNumber == 0 {
			k := key{visibleLabel(&c.Text), m.participants(c)}
			duplicates[k] = append(duplicates[k], c.ID)
		}
	}
	m.occurrences = make(map[string]string)
	for _, ids := range duplicates {
		if len(ids) > 1 {
			for i, id := range ids {
				m.occurrences[id] = fmt.Sprintf(" (%d of %d)", i+1, len(ids))
			}
		}
	}
}

func (m *MessageIndex) Heading(d *d2target.Diagram, c *d2target.Connection) Heading {
	if c == nil || c.SequenceRole != "message" {
		return Heading{}
	}
	if h, ok := m.headings[c.ID]; ok {
		return h
	}
	text := visibleLabel(&c.Text)
	if text == "" || c.SequenceNumber == 0 {
		if m.actors == nil {
			m.index(d)
		}
		if text != "" {
			text += " · "
		}
		text += m.participants(c) + m.occurrences[c.ID]
	}
	// Match the marker style, at the appendix's type size. Measure and
	// paint an inline ordinal if a wide badge would extend into the margin.
	copy := *c
	copy.FontSize = FontSize
	badge := copy.SequenceBadge()
	if badge == nil || badge.Width+BadgeGap > TextOffset {
		badge = nil
		text = d2target.SequenceCaption(c.SequenceOrdinal(), text)
	}
	h := Heading{Text: text, Badge: badge, FontFamily: c.FontFamily}
	if m.headings == nil {
		m.headings = make(map[string]Heading)
	}
	m.headings[c.ID] = h
	return h
}
