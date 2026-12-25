package d2ascii_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceShortReturnChain(t *testing.T) {
	for _, height := range []int{1, 8, 17, 40, 120} {
		src := fmt.Sprintf(`shape: sequence-diagram
App; DB
App -> DB: Send {height: %[1]d; vertical-gap: 0}
App <- DB: ACK {height: %[1]d; vertical-gap: 0}
App -> DB: Retry`, height)
		orders := [][]string{{"▶", "◀", "▶"}}
		if height < 40 {
			// A short leg has room only for a wire in the graphical layout.
			src = strings.NewReplacer(": Send", "", ": ACK", "", ": Retry", "").Replace(src) + "\nshape.numbered: false"
		} else {
			orders = append(orders, []string{"1. Send", "2. ACK", "3. Retry"})
		}
		d := compileSequence(t, src)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			// The middle message can leave and arrive within the same
			// character row. Keep its reply beneath both its legs.
			text := string(out)
			for _, order := range orders {
				rest := text
				for _, want := range order {
					if mode == d2ascii.ASCII {
						want = strings.NewReplacer("▶", ">", "◀", "<").Replace(want)
					}
					_, after, ok := strings.Cut(rest, want)
					if !ok {
						t.Fatalf("lost or reordered %q at height %d\n%s", want, height, out)
					}
					rest = after
				}
			}
		}
	}
}

func TestSequenceTerminalText(t *testing.T) {
	narrow := strings.Repeat("i", 38)
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"A -> B: " + narrow, []string{"1. " + narrow}},
		{"A: " + narrow + " {label.near: outside-left-center}\nA -> B: Ping", []string{narrow, "Ping"}},
		{"A -> A: " + narrow, []string{"1. " + narrow}},
		{"A -> B: Job {source-arrowhead.label: " + narrow + "; target-arrowhead.label: destination}", []string{narrow, "destination"}},
		{`A: 支付商
B: 服务端
A -> B: 检查付款 {source-arrowhead.label: 账户; target-arrowhead.label: 银行}
B -> A: "é 🛠️"`, []string{"支付商", "服务端", "检查付款", "账户", "银行", "é 🛠️"}},
		{`A -> B: Start
B.n: "支付\n确认" {shape: diamond}
B -> A: Done`, []string{"支付", "确认", "Done"}},
		{`A;B
A -> B: Request
B.n: Pending {shape: diamond; label.near: outside-left-center}
B -> A: Done`, []string{"Pending", "Request", "Done"}},
	} {
		d := compileSequence(t, "shape: sequence-diagram\n"+tc.source)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
			cols := uniseg.StringWidth(strings.SplitN(string(out), "\n", 2)[0])
			for row := range strings.SplitSeq(strings.TrimSuffix(string(out), "\n"), "\n") {
				if uniseg.StringWidth(row) != cols {
					t.Fatalf("shifted terminal columns on %q:\n%s", row, out)
				}
			}
		}
	}
}

func TestSequenceMultilineHeadersAndPages(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
A: "Client\nPhone\nPaid"
B: "Store\nSales\nBelgium"
A -> B: Request
B.n: "First line\nSecond line\nThird line\nFourth" {shape: page}
B -> A: Done`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(out), "\n")
		for _, pair := range [][2]string{{"Client", "Store"}, {"Phone", "Sales"}, {"Paid", "Belgium"}} {
			_, tail, ok := strings.Cut(string(out), pair[0])
			if !ok || !strings.Contains(strings.SplitN(tail, "\n", 2)[0], pair[1]) {
				t.Fatalf("header rows misaligned at %v:\n%s", pair, out)
			}
		}
		for _, s := range []string{"First line", "Second line", "Third line", "Fourth"} {
			hit := false
			for _, line := range lines {
				if strings.Contains(line, s) {
					hit = true
					if strings.ContainsAny(line, "─-") {
						t.Fatalf("page label on border:\n%s", out)
					}
				}
			}
			if !hit {
				t.Fatalf("missing %q:\n%s", s, out)
			}
		}
	}
}

func TestSequenceTurnEndpointLabels(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
 A -> B: Ping {height: 120; vertical-gap: 0; target-arrowhead.label: destination}
 B -> A: ACK {height: 120; vertical-gap: 0; target-arrowhead.label: response}
 A -> B: Again`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"destination", "response"} {
			hit := false
			for line := range strings.SplitSeq(string(out), "\n") {
				if strings.Contains(line, s) {
					hit = true
					if strings.ContainsAny(line, "◀▶<>─-") {
						t.Fatalf("endpoint caption covered an adjacent wire:\n%s", out)
					}
				}
			}
			if !hit {
				t.Fatalf("missing %q:\n%s", s, out)
			}
		}
	}
}

func TestSequenceTurnBeforeAdjacentArrival(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
A; B; C
Frame: {
 shape: edge-group
 A -> B: Left {height: 158; vertical-gap: -40}
 C -> B: Right {height: 38; vertical-gap: 0}
 B -> C: ACK
}`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		for line := range strings.SplitSeq(string(out), "\n") {
			if strings.ContainsAny(line, "◀▶<>") {
				rows++
			}
		}
		if rows != 3 {
			t.Fatalf("ACK must precede the later arrival:\n%s", out)
		}
	}
}

func TestSequenceArrivalCaptionBesideEndpoint(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
Client; API; Cache
Client -> API: Receive {height: 110; vertical-gap: -60; source-arrowhead: From; target-arrowhead: To}
Cache -> API: Arrive {height: 65; vertical-gap: 0; source-arrowhead: From; target-arrowhead: To}
API -> Client: Confirm {source-arrowhead: From; target-arrowhead: To}`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		words := strings.Fields(string(out))
		for _, label := range []string{"From", "To", "Arrive"} {
			count := 0
			for _, word := range words {
				if word == label {
					count++
				}
			}
			want := 3
			if label == "Arrive" {
				want = 1
			}
			if count != want {
				t.Fatalf("expected %d separate %q captions:\n%s", want, label, out)
			}
		}
	}
}

func TestSequenceNestedActivationCaptions(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
App; API; Store
API.job: Handling upload {label.near: center-center}
API.job.save: Store profile {label.near: outside-bottom-center}
App -> API.job: Begin
API.job.save -> Store: Persist
API.job -> App: Done
App -> Store: End`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		wall := "│"
		if mode == d2ascii.ASCII {
			wall = "|"
		}
		_, tail, found := strings.Cut(string(out), "Store profile")
		if !found || !strings.Contains(tail, wall+" Handling upload "+wall) {
			t.Fatalf("outer caption should fit inside its activation below the child caption:\n%s", out)
		}
	}
}

func TestSequenceFlatMessageRows(t *testing.T) {
	for _, tc := range []struct {
		src, tips string
	}{
		{`Shop -> Bank: Prepare
Shop -> Bank: Charge {vertical-gap: 8}
Bank -> Shop: Paid {label.near: outside-bottom-center}`, "> > <"},
		{`Shop -> Bank: Charge {vertical-gap: 8}
Shop <- Bank: Paid {label.near: outside-bottom-center}`, "> <"},
		{`shape.numbered: false
A; B; C; D
A -> D: {vertical-gap: 3}
C -> B`, "> <"},
		{`shape.numbered: false
A; B; C; D
A -> B: {vertical-gap: 3}
D -> C`, "><"},
	} {
		d := compileSequence(t, "shape: sequence-diagram\n"+tc.src)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			for range 2 {
				out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
				if err != nil {
					t.Fatal(err)
				}
				text := strings.NewReplacer("◀", "<", "▶", ">").Replace(string(out))
				// Preserve which tips share a row, regardless of paint order.
				tips := strings.Map(func(r rune) rune {
					if r == '>' || r == '<' || r == '\n' {
						return r
					}
					return -1
				}, text)
				if strings.Join(strings.Fields(tips), " ") != tc.tips {
					t.Fatalf("want arrow rows %q:\n%s", tc.tips, out)
				}
				if strings.Contains(tc.src, "Charge") {
					charge, paid := strings.Index(text, "Charge"), strings.Index(text, "Paid")
					if charge < 0 || charge > strings.LastIndex(text, ">") || paid < strings.Index(text, "<") {
						t.Fatalf("captions separated from their wires:\n%s", out)
					}
				}
				slices.Reverse(d.Connections)
			}
		}
	}
}

func TestSequenceGuardCells(t *testing.T) {
	for _, tc := range []struct{ gap, guard string }{
		{"horizontal-gap: 12", "Card has enough credit"},
		{"", "Issuer approved the maximum order amount"},
		{"horizontal-gap: 12", "可用额度能支付这笔订单"},
	} {
		d := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
%s
App; API; Log
App -> API: Pay
frame: Decision {
  shape: edge-group {branched: true}
  "card.approved": %s {API -> App: Paid}
  fail: No {API -> App: Retry}
}
App -> Log: Record`, tc.gap, tc.guard))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			// From the frame's top-right corner through Log's lifeline,
			// the same two columns must survive every guard.
			text := strings.NewReplacer("│", "|", "┐", "+").Replace(string(out))
			suffix := ""
			seen := 0
			for line := range strings.SplitSeq(text, "\n") {
				if i := strings.LastIndex(line, "+"); i >= 0 && strings.Contains(line, "Decision") {
					suffix = "|" + line[i+1:]
				}
				if strings.Contains(line, "["+tc.guard+"]") || strings.Contains(line, "[No]") {
					seen++
					_, after, _ := strings.Cut(line, "]")
					if strings.Count(suffix, "|") != 2 || !strings.HasSuffix(after, " "+suffix) {
						t.Fatalf("guard broke the frame wall or Log's lifeline:\n%s", out)
					}
				}
			}
			if seen != 2 {
				t.Fatalf("missing guard:\n%s", out)
			}
		}
	}
}

func TestSequenceGuardUsesExistingSpace(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
Shop -> Bank: Authorize $40
result: Result {
  shape: edge-group {branched: true}
  ok: Approved {Bank -> Shop: Hold H7}
  no: Declined {Bank -> Shop: Try again}
}`)
	header := func() string {
		out, err := d2ascii.Render(t.Context(), d, nil)
		if err != nil {
			t.Fatal(err)
		}
		line, _, _ := strings.Cut(string(out), "\n")
		return line
	}
	withGuards := header()
	for i := range d.Shapes {
		if d.Shapes[i].SequenceRole == "branch" {
			d.Shapes[i].Label = ""
		}
	}
	if without := header(); withGuards != without {
		t.Fatalf("short guards widened the lanes:\n%s\n%s", without, withGuards)
	}
}

func TestSequenceWaitInsideFrame(t *testing.T) {
	const wait = "Wait until the next billing cycle starts"
	for _, ends := range []string{"App -- Bank", "Bank -- App", "App -- App", "Bank -- Bank"} {
		d := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
App; Bank; Log
invoice: Billing {
  shape: edge-group
  App -> Bank: Pay
  %s: %s
  Bank -> App: Paid
}
App -> Log: Record`, ends, wait))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			bar := "│"
			if mode == d2ascii.ASCII {
				bar = "|"
			}
			want := 5
			if ends == "App -- App" || ends == "Bank -- Bank" {
				want = 4
			}
			if !strings.Contains(string(out), wait) {
				t.Fatalf("%s: lost caption\n%s", ends, out)
			}
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, wait) && strings.Count(line, bar) != want {
					t.Fatalf("%s: wait erased a frame wall or lane\n%s", ends, out)
				}
			}
		}
	}
}

func TestSequenceFrameTitleCells(t *testing.T) {
	const title = "Waiting for the confirmation to finish"
	for _, tc := range []struct {
		source string
		walls  int
	}{
		{"App; Bank; Log\norder: %s {shape: edge-group; App -> Bank: Pay}\nBank -> Log: Done", 3},
		{"App; Bank; Log\norder: %s {shape: edge-group; label.near: top-right; App -> Bank: Pay}\nBank -> Log: Done", 3},
		{"order: %s {shape: actor-group; App; Bank}\norder.Bank -> Log: Done", 2},
		{"order: %s {shape: actor-group; Bank}\norder.Bank -> Log: Done", 2},
	} {
		board := compileSequence(t, "shape: sequence-diagram\n"+fmt.Sprintf(tc.source, title))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			wall := "│"
			if mode == d2ascii.ASCII {
				wall = "|"
			}
			before, after, found := strings.Cut(string(out), title)
			left := before[strings.LastIndex(before, "\n")+1:]
			right, _, _ := strings.Cut(after, "\n")
			if !found || strings.Count(left, wall) != 1 || strings.Count(right, wall) != tc.walls-1 || !strings.Contains(after, "Done") {
				t.Fatalf("title crossed the frame or an unrelated lifeline:\n%s", out)
			}
		}
	}
}

func TestSequenceNestedClosingBorders(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
App; Bank
invoice: Billing {
  shape: edge-group
  attempt: Retry {
    shape: edge-group
    ack: Accepted {
      shape: edge-group
      App -> Bank: Send
      Bank -> App: Paid
    }
  }
}
App -> Bank: Done`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		tip, left, right := "◀", "└", "┘"
		if mode == d2ascii.ASCII {
			tip, left, right = "<", "+", "+"
		}
		_, tail, paid := strings.Cut(string(out), tip)
		middle, _, done := strings.Cut(tail, "Done")
		if !paid || !done {
			t.Fatalf("lost the reply or the following message:\n%s", out)
		}
		l, r, count := len(out), -1, 0
		for _, row := range strings.Split(middle, "\n") {
			start, end := strings.Index(row, left), strings.LastIndex(row, right)
			if start < 0 && end < 0 {
				continue
			}
			// Both corners must be outside the previous frame.
			if start < 0 || end <= start || start >= l || end <= r {
				t.Fatalf("frame extends outside its parent:\n%s", out)
			}
			l, r, count = start, end, count+1
		}
		if count != 3 {
			t.Fatalf("expected three distinct closing rows, got %d:\n%s", count, out)
		}
	}
}

// The frame closes on a row of its own, above whatever comes next.
func TestSequenceBoxAfterFrame(t *testing.T) {
	for _, next := range []string{
		"a.n: check it {shape: page}",
		"a.n: check it {shape: document}",
		"b.e: check it {shape: hexagon}",
		"a.n: check it {shape: page}\nb.n: {shape: page}",
		"layout: sequence {mirrored: true}",
	} {
		d := compileSequence(t, "layout: sequence\na; b\ng: Retry {shape: edge-group; a -> b: ask}\n"+next)
		text := renderText(t, d)
		_, tail, _ := strings.Cut(text, "▶")
		_, tail, _ = strings.Cut(tail, "\n")
		border, _, _ := strings.Cut(tail, "\n")
		if border = strings.TrimSpace(border); strings.ReplaceAll(border, "─", "") != "└┘" {
			t.Errorf("%s: the frame ends in %q:\n%s", next, border, text)
		}
	}
}

func TestSequenceGuardPreservesLiveActivations(t *testing.T) {
	for _, tc := range []struct {
		buyer, gap string
	}{
		{"Shop.sale", ""},
		{"Shop", "horizontal-gap: 12"},
	} {
		d := compileSequence(t, fmt.Sprintf(`shape: sequence-diagram
%[1]s
%[2]s -> API.auth: Pay
result: Decision {
  shape: edge-group {branched: true}
  approved: Verified by the issuer {API.auth -> %[2]s: Ship}
  failed: Declined {API.auth -> %[2]s: Retry}
}
API.auth -> %[2]s: Done`, tc.gap, tc.buyer))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			rows := strings.Split(strings.ReplaceAll(string(out), "│", "|"), "\n")
			for _, guard := range []string{"[Verified by the issuer]", "[Declined]"} {
				i := slices.IndexFunc(rows, func(line string) bool { return strings.Contains(line, guard) })
				if i <= 0 {
					t.Fatalf("missing guard %s:\n%s", guard, out)
				}
				before, after, _ := strings.Cut(rows[i], guard)
				if !strings.Contains(after, " ||") || tc.buyer == "Shop.sale" && !strings.Contains(before, "||") {
					t.Fatalf("guard covered a live activation:\n%s", out)
				}
			}
		}
	}
}
