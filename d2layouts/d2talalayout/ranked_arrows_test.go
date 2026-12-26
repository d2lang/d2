package d2talalayout_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// In a scope written with layout: hierarchical, every one-way connection outside
// a cycle runs forward. Spacing passes after ranking slide shapes along the
// flow, and in each of these two acyclic sources one of them used to leave a
// target beside its source, at the root and inside a ranked frame alike.
// Rename the shapes and reverse the lines as well: the rule does not depend on
// what the shapes are called.
func TestRankedDrawingKeepsArrowsForward(t *testing.T) {
	for _, tc := range []struct {
		name, direction string
		lines           []string
	}{
		{"lanes", "right", []string{
			"media -> api", "media -> events: owns", "media -> queue", "media -> secrets: sends", "media -> tasks",
			"trace -> export", "trace -> gateway", "trace -> invoice", "events -> tasks", "queue <- invoice",
			"secrets -> queue", "queue -> gateway",
		}},
		{"alignment", "up", []string{
			"webhook -> graph", "payments -> quota: checks", "policy -> graph", "policy -> invoice", "policy -> keys",
			"policy -> vault", "graph -> auth: emits", "graph -> quota", "graph -> vault", "quota -> keys", "auth -> invoice",
		}},
	} {
		for _, naming := range []string{"", "x_", "node "} {
			for _, reversed := range []bool{false, true} {
				for _, framed := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%q/reversed=%v/framed=%v", tc.name, naming, reversed, framed), func(t *testing.T) {
						lines := slices.Clone(tc.lines)
						if reversed {
							slices.Reverse(lines)
						}
						body := strings.Join(lines, "\n") + "\n"
						if naming != "" {
							body = regexp.MustCompile(`(?m)(^|-> |<- )(\w+)`).ReplaceAllString(body, "$1"+naming+"$2")
						}
						header := "layout: hierarchical\ndirection: " + tc.direction + "\n"
						source := header + body
						if framed {
							// Only the frame is ranked, not the diagram around it.
							source = "direction: " + tc.direction + "\nframe: {\n" + header + body + "}\n"
						}
						diagram := compileDefaultMode(t, source)
						if backward := backwardArrows(diagram, tc.direction); len(backward) != 0 {
							t.Fatalf("not forward in a ranked scope: %s\n%s", strings.Join(backward, ", "), source)
						}
					})
				}
			}
		}
	}
}

// backwardArrows lists the one-way connections whose target does not start
// past the end of its source in direction. Positions are whole pixels, so
// allow one pixel of rounding.
func backwardArrows(diagram *d2target.Diagram, direction string) []string {
	shapes := map[string]d2target.Shape{}
	for _, shape := range diagram.Shapes {
		shapes[shape.ID] = shape
	}
	var backward []string
	for _, c := range diagram.Connections {
		head, tail := c.DstArrow != d2target.NoArrowhead, c.SrcArrow != d2target.NoArrowhead
		if head == tail {
			continue
		}
		from, to := shapes[c.Src], shapes[c.Dst]
		if tail {
			from, to = to, from
		}
		var gap int
		switch direction {
		case "right":
			gap = to.Pos.X - from.Pos.X - from.Width
		case "left":
			gap = from.Pos.X - to.Pos.X - to.Width
		case "up":
			gap = from.Pos.Y - to.Pos.Y - to.Height
		default:
			gap = to.Pos.Y - from.Pos.Y - from.Height
		}
		if gap < -1 {
			backward = append(backward, fmt.Sprintf("%s -> %s (%d)", from.ID, to.ID, gap))
		}
	}
	return backward
}
