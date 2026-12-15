package sequencediagram_test

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/lib/label"
)

func TestNestedActivationPins(t *testing.T) {
	for _, tc := range []struct {
		name, outer, inner, messages string
	}{
		{"middle over bottom", "center-center", "outside-bottom-center", "A -> B.h: Begin\nB.h.sub -> C: Persist\nB.h -> A: Done"},
		{"left over bottom", "outside-left-center", "outside-bottom-center", "A -> B.h: Begin\nB.h.sub -> C: Persist\nB.h -> A: Done"},
		{"both top", "outside-left-top", "outside-left-top", "B.h.sub -> C: Persist"},
		{"both bottom", "outside-right-bottom", "outside-right-bottom", "B.h.sub -> C: Persist"},
		{"single message", "outside-right-center", "outside-left-center", "B.h.sub -> C: Persist"},
		{"following message", "outside-bottom-center", "outside-right-center", "B.h.sub -> C: Persist"},
		{"border", "border-bottom-center", "center-center", "B.h.sub -> C: Persist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, fmt.Sprintf(`A; B; C
B.h: Handling upload {label.near: %s}
B.h.sub: Store profile {label.near: %s}
%s
A -> C: End`, tc.outer, tc.inner, tc.messages))
			checkCaptionClearance(t, g, "B.h", "B.h.sub")
		})
	}
}

func TestActivationCaptionRechecksSwitchedLane(t *testing.T) {
	g := compile(t, `L; M; R
M.h: Check purchase details
L -> M.h: Check {label.near: outside-bottom-center}
L -> R: |md **Order** details |
M.h -> L: Complete`)
	checkActivationCaption(t, g, "M.h", label.OutsideLeftMiddle)
}

func TestPinnedCaptionClearsGrandchild(t *testing.T) {
	g := compile(t, `A; B; C
B.h: Handling upload {label.near: outside-right-center}
B.h.sub: Store profile {label.near: outside-left-center}
B.h.sub.sub: Survey input {label.near: outside-left-center}
B.h.sub.sub -> C: Persist
C -> B.h.sub.sub: Done
A -> C: End`)
	checkCaptionClearance(t, g, "B.h", "B.h.sub", "B.h.sub.sub")
	outer := outsideText(obj(t, g, "B.h"))
	if outer.Overlaps(*obj(t, g, "B.h.sub.sub").Box) {
		t.Fatal("the innermost bar covers the outer caption")
	}
}
