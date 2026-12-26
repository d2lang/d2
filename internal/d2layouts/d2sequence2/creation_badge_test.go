package sequencediagram_test

import (
	"fmt"
	"testing"
)

func TestCreationArrowClearsHeaderBadges(t *testing.T) {
	for _, order := range []string{"Worker; Queue", "Queue; Worker"} {
		for _, edge := range []string{"Queue -> Worker.create", "Worker.create <- Queue"} {
			for _, attr := range []string{"link: https://example.org", "tooltip: More", "link: https://example.org; tooltip: More"} {
				for _, height := range []int{0, 120} {
					source := fmt.Sprintf(`layout.mirrored: true
%s
Worker: {%s}
%s: Start {height: %d}
Worker -> Queue: Done
Worker.again: {shape: actor}
later: {shape: sequence-diagram-checkpoint}`, order, attr, edge, height)
					g := compile(t, source)
					fromRight := order == "Worker; Queue"
					worker := obj(t, g, "Worker")
					route := messages(g)[0].Route
					start, tip := route[0], route[1]
					if edge == "Worker.create <- Queue" {
						start, tip = tip, start
					}
					x := worker.TopLeft.X
					if fromRight {
						x += worker.Width
					}
					if tip.X != x || tip.Y != worker.Center().Y || tip.Y-start.Y != float64(height) {
						t.Fatalf("wrong arrival for %s: %v", source, tip)
					}
					for _, id := range []string{"Worker", "Worker.again", "Worker.later", "Worker.mirror"} {
						if obj(t, g, id).SequenceAppendixLeft != fromRight {
							t.Fatalf("badges on the arrival side of %s in %s", id, source)
						}
					}
				}
			}
		}
	}
}

func TestCreationPreservesPinnedHeaderContent(t *testing.T) {
	for _, tc := range []struct {
		order, attr string
		left        bool
	}{
		{"Worker; Queue", "label.near: top-left", false},
		{"Queue; Worker", "label.near: top-right", true},
		{"Worker; Queue", "icon: ./logo.svg; icon.near: top-left", false},
	} {
		g := compile(t, fmt.Sprintf(`%s
Worker: {link: https://example.org; %s}
Queue -> Worker.create: Start`, tc.order, tc.attr))
		if obj(t, g, "Worker").SequenceAppendixLeft != tc.left {
			t.Fatalf("creation moved the badge onto %s", tc.attr)
		}
	}
}
