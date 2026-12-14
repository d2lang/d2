package d2ascii_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceArrivalOrder(t *testing.T) {
	for _, endpoints := range [][2]string{{"DB -> App", "CDN -> App"}, {"App.run <- DB", "App.run <- CDN"}} {
		for _, height := range []int{32, 40, 48} {
			// All three arrivals round to the same row. The middle one really ties.
			board := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
DB; App; CDN
%s: Fresh {height: 153; vertical-gap: -40}
%s: Cached {height: %d}`, endpoints[0], endpoints[1], height))
			for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
				for range 2 {
					out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
					if err != nil {
						t.Fatal(err)
					}
					fresh, cached := -1, -1
					for i, line := range strings.Split(string(out), "\n") {
						if strings.ContainsAny(line, "▶>") {
							fresh = i
						}
						if strings.ContainsAny(line, "◀<") {
							cached = i
						}
					}
					if fresh < 0 || cached < 0 || (fresh < cached) != (height > 40) || (fresh == cached) != (height == 40) ||
						!strings.Contains(string(out), "1. Fresh") || !strings.Contains(string(out), "2. Cached") {
						t.Fatalf("height %d gave the wrong winner:\n%s", height, out)
					}
					// Paint order and text mode must not move the actual arrivals.
					slices.Reverse(board.Connections)
				}
			}
		}
	}
}

func TestSequencePipelinedUpload(t *testing.T) {
	for _, send := range []string{"App.work -> Store.save", "Store.save <- App.work"} {
		board := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
App; Store
Upload: {
 shape: edge-group
 %[1]s: Part A {height: 120; vertical-gap: -46}
 %[1]s: Part B {height: 120; vertical-gap: -46}
 %[1]s: Part C {height: 120; vertical-gap: 0}
 Store.save -> App.work: ACK
}`, send))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			arrows, left := "▶", "◀"
			if mode == d2ascii.ASCII {
				arrows, left = ">", "<"
			}
			if strings.Count(text, arrows) != 3 || strings.Count(text, left) != 1 {
				t.Fatalf("lost part or ACK:\n%s", text)
			}
			for _, want := range []string{"1. Part A", "2. Part B", arrows, "3. Part C", arrows, arrows, left, "4. ACK"} {
				_, after, ok := strings.Cut(text, want)
				if !ok {
					t.Fatalf("missing or out-of-order %q:\n%s", want, out)
				}
				text = after
			}
			if mode == d2ascii.Unicode {
				for _, tip := range []string{"└─▶", "└───▶", "└─────▶"} {
					if !strings.Contains(string(out), tip) {
						t.Fatalf("wire merged at %q:\n%s", tip, out)
					}
				}
			}
		}
	}
}

func TestSequencePipelineReusesColumns(t *testing.T) {
	const n = 24
	board := compileSequence(t, "shape: sequence-diagram\nStore; App\n"+strings.Repeat("App -> Store: Part {height: 120; vertical-gap: -46}\n", n-1)+"App -> Store: Part {height: 120}")
	out, err := d2ascii.Render(t.Context(), board, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(out), "\n")
	if len([]rune(first)) >= 2*n || strings.Count(string(out), "◀") != n || strings.Count(string(out), ". Part") != n {
		t.Fatalf("a two-deep pipeline should stay narrow and preserve each wire:\n%s", out)
	}
}

func TestSequenceArrivalWithImmediateACK(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
DB; App; CDN
DB -> App: Fresh {height: 153; vertical-gap: -40}
CDN -> App: Cached {height: 32; vertical-gap: 0}
App -> CDN: ACK`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		// The ACK travels farther right than the late delivery from DB.
		var tips []int
		for _, line := range strings.Split(string(out), "\n") {
			if x := strings.IndexAny(line, "◀<"); x >= 0 {
				tips = append(tips, -x)
			} else if x := strings.IndexAny(line, "▶>"); x >= 0 {
				tips = append(tips, x)
			}
		}
		if len(tips) != 3 || tips[0] >= 0 || tips[1] <= tips[2] || tips[2] <= 0 || !strings.Contains(string(out), "3. ACK") {
			t.Fatalf("expected Cached, ACK, then Fresh on separate rows:\n%s", out)
		}
	}
}

func TestSequenceFrameKeepsFinalMessage(t *testing.T) {
	for _, tc := range []struct {
		src  string
		left bool
	}{
		{`shape: sequence-diagram
App; Disk; Cloud
App -> Cloud: Connect
write: Save {
 shape: edge-group
 App -> Disk: Write
 App -> Cloud: Backup
 Cloud -> App: Synced
}
Disk -> App: Saved
Cloud: suspend`, false},
		{`shape: sequence-diagram
App; Disk; Cloud
(** -> App)[*].style.stroke-dash: 4
App -> Disk.write: Save draft
save: Commit {
 shape: edge-group
 Disk.write -> App: Local copy
 Disk.write -> Cloud.sync: Part A {height: 120; vertical-gap: -46}
 Disk.write -> Cloud.sync: Part B {height: 120; vertical-gap: -46}
 Disk.write -> Cloud.sync: Part C {height: 120}
 Cloud.sync -> App: Backup complete
}`, true},
	} {
		board := compileSequence(t, tc.src)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			label, tip := "1. Write", "▶>"
			if tc.left {
				label, tip = "6. Backup complete", "◀<"
			}
			_, rest, ok := strings.Cut(string(out), label)
			lines := strings.Split(rest, "\n")
			if !ok || len(lines) < 3 || !strings.ContainsAny(lines[1], tip) || !strings.ContainsAny(lines[2], "└+") {
				t.Errorf("expected a distinct arrow and closing frame below %q:\n%s", label, out)
			}
		}
	}
}

func TestSequenceCrossedFlights(t *testing.T) {
	for _, pair := range [][2]string{{"Store -> Buyer", "Buyer -> Store"}, {"Buyer <- Store", "Store <- Buyer"}} {
		board := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
Buyer; Store
%s: Shipped {height: 120; vertical-gap: -80}
%s: Cancel {height: 120}`, pair[0], pair[1]))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			for range 2 {
				out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
				if err != nil {
					t.Fatal(err)
				}
				text := string(out)
				left, right, bar := "◀", "▶", "│"
				if mode == d2ascii.ASCII {
					left, right, bar = "<", ">", "|"
				}
				start, end := strings.Index(text, "1. Shipped"), strings.Index(text, "2. Cancel")
				if start < 0 || end < 0 || strings.Index(text, left) <= start || strings.Index(text, right) <= strings.Index(text, left) || end <= strings.Index(text, right) {
					t.Fatalf("missing or out-of-order delivery:\n%s", text)
				}
				distinct := false
				for _, line := range strings.Split(text[start:end], "\n") {
					if strings.Count(line, bar) == 4 {
						distinct = true
					}
				}
				if !distinct {
					t.Fatalf("vertical legs merged:\n%s", text)
				}
				slices.Reverse(board.Connections)
			}
		}
	}
}

func TestSequenceLocalEventDuringDelivery(t *testing.T) {
	for _, send := range []string{"A -> C", "C <- A", "C -> A", "A <- C"} {
		for _, gap := range []int{60, 240} {
			board := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
A; B; C
%s: Data {height: 300; vertical-gap: -%d}
B.x: Timeout {shape: rectangle}
C -> A: Ack`, send, gap))
			for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
				out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(string(out), "\n")
				bar, edge := "│", "─"
				if mode == d2ascii.ASCII {
					bar, edge = "|", "-"
				}
				found := false
				for i, line := range lines {
					if !strings.Contains(line, "Timeout") {
						continue
					}
					found = true
					if i == 0 || !strings.Contains(lines[i-1], strings.Repeat(edge, 7)) || strings.Count(line, bar) != 5 {
						t.Fatalf("wire must clear both sides of the event:\n%s", out)
					}
				}
				if !found {
					t.Fatalf("missing event:\n%s", out)
				}
			}
		}
	}
}

func TestSequenceCrossedCaptionBeforeFirstDelivery(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
Buyer; Store
Store -> Buyer: Shipped {height: 120; vertical-gap: -80}
Buyer -> Store: Cancel {height: 79}`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		bar, tip := "│", "◀"
		if mode == d2ascii.ASCII {
			bar, tip = "|", "<"
		}
		text := string(out)
		if !strings.Contains(text, "2. Cancel") {
			t.Fatalf("missing caption:\n%s", text)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "2. Cancel") && !strings.Contains(line, tip) && strings.Count(line, bar) < 3 {
				t.Fatalf("caption erased the pending wire:\n%s", text)
			}
		}
	}
}
