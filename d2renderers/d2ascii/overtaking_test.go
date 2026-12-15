package d2ascii_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func textFlightSteps(text string) (turns string, departures, arrivals []int) {
	// The first three rows are participant headers. Follow each
	// remaining wire by the column where it bends down.
	for _, line := range strings.Split(text, "\n")[3:] {
		col := slices.IndexFunc([]rune(line), func(r rune) bool { return strings.ContainsRune("└┘┌┐+", r) })
		if strings.ContainsAny(line, "▶◀><") {
			turns += "R"
			arrivals = append(arrivals, col)
		} else if col >= 0 {
			turns += "S"
			departures = append(departures, col)
		}
	}
	return turns, departures, arrivals
}

func TestOvertakingTextRoutes(t *testing.T) {
	for _, order := range []string{"App; Store", "Store; App"} {
		for _, fast := range []string{"App -> Store", "Store <- App"} {
			board := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
%s
App -> Store: First {height: 170; vertical-gap: -120}
%s: Second {height: 50; vertical-gap: 2}
App -> Store: Third {height: 35}`, order, fast))
			for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
				for range 2 {
					out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
					if err != nil {
						t.Fatal(err)
					}
					text := string(out)
					turns, departures, arrivals := textFlightSteps(text)
					// The second receipt and third dispatch are only two pixels
					// apart. They must stay distinct when rounded to text rows.
					if turns != "SSRSRR" || departures[0] == departures[1] || departures[0] == departures[2] || !slices.Equal(arrivals, []int{departures[1], departures[2], departures[0]}) {
						t.Fatalf("merged or reordered steps %q, sends %v receipts %v:\n%s", turns, departures, arrivals, text)
					}
					if !strings.Contains(text, "1. First") || !strings.Contains(text, "2. Second") || !strings.Contains(text, "3. Third") {
						t.Fatalf("missing label:\n%s", text)
					}
					slices.Reverse(board.Connections)
				}
			}
		}
	}
}

func TestOvertakingTextClearance(t *testing.T) {
	for _, input := range []struct {
		src, label    string
		before, after int
	}{
		{"App -> Store: First {height: 100; vertical-gap: -70}\nStore <- App: Second", "2. Second", 1, 2},
		{"App -> Store: First {height: 160; vertical-gap: -100}\nStore <- App: Second {height: 40; source-arrowhead: early}", "early", 2, 1},
		{"App -> Store: First {height: 360; vertical-gap: -280}\nApp -> Store: Second {height: 160; vertical-gap: -90}\nStore.limit: Timeout {shape: diamond}", "Timeout", 3, 0},
	} {
		board := compileSequence(t, "shape: sequence-diagram\nApp; Store\n"+input.src)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			kept := false
			for _, line := range strings.Split(text, "\n") {
				// Count the lifelines and in-flight legs on each side of
				// the caption. A local event hides its own lifeline.
				if before, after, ok := strings.Cut(line, input.label); ok {
					bars := func(s string) int { return strings.Count(s, "│") + strings.Count(s, "|") }
					kept = bars(before) >= input.before && bars(after) >= input.after
				}
			}
			if !kept || strings.Count(text, "▶")+strings.Count(text, ">") != 2 {
				t.Fatalf("lost a wire near %q:\n%s", input.label, text)
			}
		}
	}
}

func TestOvertakingTextCrossings(t *testing.T) {
	// One of the three vertical steps lines up with a header edge.
	// The horizontal leg crossing it must not appear to join it.
	board := compileSequence(t, `shape: sequence-diagram
App -> Store: Part A {height: 240; vertical-gap: -200}
App -> Store: Part B {height: 160; vertical-gap: -120}
App -> Store: Part C {height: 80}
Store -> App: Saved`)
	for range 2 {
		out, err := d2ascii.Render(t.Context(), board, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(string(out), "├┤") || strings.Count(string(out), "▶") != 3 {
			t.Fatalf("crossed steps should stay separate:\n%s", out)
		}
		slices.Reverse(board.Connections)
	}
}

func TestOvertakingTextSimultaneousSteps(t *testing.T) {
	// D reuses A's column while B is still in flight. C arrives at
	// the instant D leaves. Their horizontal legs must remain distinct.
	for _, order := range []string{"App; Store", "Store; App"} {
		board := compileSequence(t, "shape: sequence-diagram\n"+order+`
App -> Store: PartA {height: 130; vertical-gap: -90}
App -> Store: PartB {height: 260; vertical-gap: -220}
Store <- App: PartC {height: 110; vertical-gap: 0}
App -> Store: PartD {height: 60}`)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			for range 2 {
				out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
				if err != nil {
					t.Fatal(err)
				}
				steps, sends, receipts := textFlightSteps(string(out))
				if steps != "SSSRRSRR" || sends[3] != sends[0] || !slices.Equal(receipts, []int{sends[0], sends[2], sends[3], sends[1]}) {
					t.Fatalf("overlapping steps %q, sends %v receipts %v:\n%s", steps, sends, receipts, out)
				}
				slices.Reverse(board.Connections)
			}
		}
	}
}

func TestOvertakingTextReusesColumns(t *testing.T) {
	const n = 24
	src := "shape: sequence-diagram\nshape.numbered: false\nApp -> Store {height: 1600; vertical-gap: -1550}\n" +
		strings.Repeat("App -> Store {height: 24; vertical-gap: 22}\n", n-1) + "App -> Store {height: 24}"
	board := compileSequence(t, src)
	out, err := d2ascii.Render(t.Context(), board, nil)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(out), "\n")
	if len([]rune(header)) >= 2*n || strings.Count(string(out), "▶") != n+1 {
		t.Fatalf("one long flight should not consume a new column per short one:\n%s", out)
	}
}
