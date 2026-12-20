package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSequenceDeleteArrowAndCross(t *testing.T) {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{{
		ID: "worker.delete", Type: d2target.ShapeText, SequenceRole: "delete",
		Pos: d2target.Point{X: 94, Y: 46}, Width: 16, Height: 16, Opacity: 1, Stroke: "B1", StrokeWidth: 2,
	}}
	c := d2target.BaseConnection()
	c.ID, c.SequenceRole, c.Dst, c.DstArrow = "stop", "message", "worker.delete", d2target.TriangleArrowhead
	c.Route = []*geo.Point{{X: 10, Y: 54}, {X: 94, Y: 54}}
	d.Connections = []d2target.Connection{*c}
	// Depending on the lane position, the near edge and the center of
	// the marker can round to either the same cell or neighboring cells.
	for _, x := range []int{94, 97} {
		d.Shapes[0].Pos.X = x
		d.Connections[0].Route[1].X = float64(x)
		for charset, want := range map[d2ascii.Charset]string{d2ascii.ASCII: ">X", d2ascii.Unicode: "▶X"} {
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: charset})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(strings.TrimSpace(string(out)), want) {
				t.Fatalf("missing delete arrow and cross %q in %q", want, out)
			}
		}
	}
}

func compileSequence(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	ctx := log.WithDefault(t.Context())
	board, _, err := d2lib.Compile(ctx, source, &d2lib.CompileOptions{
		Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return d2dagrelayout.DefaultLayout, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return board
}

func TestSequencePackageTitle(t *testing.T) {
	board := compileSequence(t, `flow: Checkout {
  shape: package
  layout: sequence
  Shop -> Bank: Request
  Bank -> Shop: Approved
  Shop -> Bank: Pay
}`)
	for _, charset := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: charset})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) < 3 || !strings.Contains(lines[2], "Checkout") || !strings.Contains(string(out), "1. Request") {
			t.Fatalf("expected title below the package fold and numbered messages:\n%s", out)
		}
	}
}

func TestSequenceCreationAndSelfDeletion(t *testing.T) {
	for _, tc := range []struct {
		source, ascii, unicode string
	}{
		{"queue -> worker.create: Spawn", ">|", "▶│"},
		{"worker.create <- queue: Spawn", "|<", "│◀"},
	} {
		board := compileSequence(t, "shape: sequence-diagram\n"+tc.source+"\nworker.delete <- worker: Exit")
		for _, v := range []struct {
			charset      d2ascii.Charset
			create, exit string
		}{
			{d2ascii.ASCII, tc.ascii, "X<"},
			{d2ascii.Unicode, tc.unicode, "X◀"},
		} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: v.charset})
			if err != nil {
				t.Fatal(err)
			}
			var center string
			for line := range strings.SplitSeq(string(out), "\n") {
				if strings.Contains(line, "worker") {
					center = line
				}
			}
			if !strings.Contains(center, v.create) || !strings.Contains(string(out), v.exit) {
				t.Fatalf("creation and exit should hit the header center and deletion cross:\n%s", out)
			}
		}
	}
}

func TestSequenceBranchCaptionsAndRoutes(t *testing.T) {
	const source = `shape: sequence-diagram
client
service
result: Outcome {
  shape: edge-group {branched: true}
  hit: Available {
    client -> service: Request
    service -> client: Return item
  }
  miss: Missing {service -> client: Return error}
}`
	board := compileSequence(t, source)
	ctx := log.WithDefault(t.Context())
	for _, tc := range []struct {
		charset    d2ascii.Charset
		arrowLeft  string
		arrowRight string
	}{
		{charset: d2ascii.ASCII, arrowLeft: "<", arrowRight: ">"},
		{charset: d2ascii.Unicode, arrowLeft: "◀", arrowRight: "▶"},
	} {
		output, err := d2ascii.Render(ctx, board, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		text := string(output)
		i := strings.Index(text, "[Missing]")
		title, first := strings.Index(text, "Outcome"), strings.Index(text, "[Available]")
		if title < 0 || first <= title || i <= first || !strings.Contains(text[title:first], "\n") {
			t.Fatalf("expected separate title and guard rows in order:\n%s", text)
		}
		column := func(at int) int { return len([]rune(text[strings.LastIndex(text[:at], "\n")+1 : at])) }
		if column(first) != column(i) {
			t.Fatalf("branch guards should align:\n%s", text)
		}
		before := strings.Split(text[:i], "\n")
		sep := before[len(before)-2]
		if strings.Count(sep, "- ") < 8 {
			t.Fatalf("branch divider does not span the frame:\n%s", text)
		}
		if strings.Count(text, tc.arrowLeft) != 2 || strings.Count(text, tc.arrowRight) != 1 {
			t.Fatalf("a message lost its arrowhead:\n%s", text)
		}
	}
}

func TestSequenceSlantedMessages(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram {numbered: true}
Client
Shop
Bank
Client -> Shop.order: Checkout
Payment: {
  shape: edge-group
  Shop.order -> Bank.auth: Authorize $80 {height: 24}
  Bank.auth -> Shop.order: Approved {height: 24; style.stroke-dash: 3}
}
Shop.order <- Bank.auth: Settled {height: 64}
Bank.auth <- Shop.order: Done {height: 1}`)
	for _, tc := range []struct {
		charset                 d2ascii.Charset
		left, right, wire, wall string
	}{
		{d2ascii.ASCII, "<", ">", "-", "|"},
		{d2ascii.Unicode, "◀", "▶", "─", "│"},
	} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if strings.Count(text, tc.left) != 2 || strings.Count(text, tc.right) != 3 {
			t.Fatalf("slanted messages must keep their horizontal arrowheads:\n%s", out)
		}
		for line := range strings.SplitSeq(text, "\n") {
			if strings.Contains(line, tc.left) && !strings.Contains(line, tc.wall+tc.left+tc.wire) {
				t.Fatalf("reply must meet its activation clear of the frame:\n%s", out)
			}
			if strings.Contains(line, "4. Settled") && strings.Contains(line, tc.wire) {
				t.Fatalf("caption must clear the stepped wire:\n%s", out)
			}
		}
		for _, caption := range []string{"2. Authorize $80", "3. Approved", "4. Settled", "5. Done"} {
			if !strings.Contains(text, caption) {
				t.Fatalf("missing caption %q:\n%s", caption, out)
			}
		}
	}
}

func TestSequenceDottedSeparators(t *testing.T) {
	const source = `shape: sequence-diagram {numbered: true}
shop
api
bank
shop -> api.pay: Pay
api.pay -> bank: Authorize
bank -- shop: Wait 2 seconds
api.pay -> bank: Retry with the same key
bank -> api.pay: Result {style.stroke-dash: 2}
api.pay -> shop: Done
shop -- bank`
	d := compileSequence(t, source)
	for _, tc := range []struct {
		charset    d2ascii.Charset
		bar, arrow string
	}{{d2ascii.ASCII, "|", "<"}, {d2ascii.Unicode, "│", "◀"}} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if strings.Count(text, tc.arrow) != 2 || !strings.Contains(text, "3. Retry with the same key") {
			t.Fatalf("reply or retry numbering was changed:\n%s", out)
		}
		var wait, empty string
		for row := range strings.SplitSeq(text, "\n") {
			if strings.Contains(row, "Wait 2 seconds") {
				wait = strings.TrimSpace(row)
			}
			if strings.Contains(row, "...") && strings.Trim(strings.TrimSpace(row), "."+tc.bar) == "" {
				empty = strings.TrimSpace(row)
			}
		}
		if strings.Count(wait, tc.bar) != 4 || !strings.Contains(wait, ". Wait 2 seconds .") || strings.Count(empty, tc.bar) != 3 {
			t.Fatalf("waits must skip numbering and keep guides and activation bars:\n%s", out)
		}
	}
}

func TestSequenceNarrowSeparator(t *testing.T) {
	// The proportional caption fits, but the terminal needs more cells.
	d := compileSequence(t, `shape: sequence-diagram
Client -- Server: 30 seconds later`)
	for _, cs := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: cs})
		if err != nil {
			t.Fatal(err)
		}
		_, tail, found := strings.Cut(string(out), "30 seconds later")
		_, tail, _ = strings.Cut(tail, "\n")
		rule, _, _ := strings.Cut(tail, "\n")
		if !found || !strings.Contains(rule, "......") {
			t.Fatalf("narrow separator needs a clear caption and a visible dotted rule:\n%s", out)
		}
	}
}

func TestSequenceSeparatorOverrides(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
client -- api: custom {style.stroke-dash: 0}
client -> api: ordinary {target-arrowhead.shape: none; style.stroke-dash: 2}
client -- api: hidden {style.stroke: transparent}
client -- api: {style.opacity: 0}`)
	out, err := d2ascii.Render(t.Context(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "...") || !strings.Contains(string(out), "custom") || !strings.Contains(string(out), "ordinary") || !strings.Contains(string(out), "hidden") {
		t.Fatalf("unexpected wait style or missing caption:\n%s", out)
	}
}

func TestCreationKeepsLastReplyAboveMirroredHeaders(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram {mirrored: true}
Bob -> Alice: hello
Alice -> Other.create: new
Alice -> Other: Work
Alice -> Bob: ok {style.stroke-dash: 3}`)
	for _, tc := range []struct {
		charset       d2ascii.Charset
		arrow, corner string
	}{
		{d2ascii.ASCII, "<", "+"},
		{d2ascii.Unicode, "◀", "┌"},
	} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) < 4 || !strings.Contains(lines[len(lines)-4], tc.arrow) || strings.Count(lines[len(lines)-3], tc.corner) < 3 {
			t.Fatalf("the last reply must clear all three repeated headers:\n%s", out)
		}
	}
}

func TestSequenceSharedNote(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
App; Shop; Bank
App -> Shop: Place order
Shop -> Bank: Reserve $84
Bank -> Shop: Hold H7 {style.stroke-dash: 3}
Shop.expiry: "Hold H7 expires\nat noon" {shape: page}
Bank.expiry: {shape: page}
Shop -> App: Order reserved {style.stroke-dash: 3}`)
	for set, left := range map[d2ascii.Charset]string{d2ascii.ASCII: "<", d2ascii.Unicode: "◀"} {
		out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: set})
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if strings.Count(text, left) != 2 || strings.Count(text, "Hold H7 expires") != 1 || strings.Contains(text, "expiry") {
			t.Fatalf("expected both replies and one shared note:\n%s", text)
		}
	}
}

func TestSequenceSharedNoteCoversBars(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
a.work -> b.work: Begin
a.n: Hold {shape: page}
b.n: {shape: page}
b.work -> a.work: Done`)
	out, err := d2ascii.Render(t.Context(), board, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range strings.Split(string(out), "\n") {
		if strings.Contains(row, "Hold") {
			if strings.Count(row, "│") != 1 || !strings.Contains(row, "╲┐") {
				t.Fatalf("activation visible inside the page:\n%s", out)
			}
			return
		}
	}
	t.Fatalf("missing shared note:\n%s", out)
}

func TestSequenceBranchNumbers(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
client; service
result: {
 shape: edge-group {branched: true; numbered: true}
 yes: {service -> client: Approved}
 no: {service -> client: Declined}
}
client -> service: Done`)
	for _, charset := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
		output, err := d2ascii.Render(log.WithDefault(t.Context()), board, &d2ascii.RenderOpts{Charset: charset})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"1a. Approved", "1b. Declined", "2. Done"} {
			if !strings.Contains(string(output), want) {
				t.Fatalf("missing %q in\n%s", want, output)
			}
		}
	}
}

func TestSequenceLostReply(t *testing.T) {
	for _, reply := range []string{
		"Server -> Client: 201 {target-arrowhead.shape: cross; width: 90}",
		"Client <- Server: 201 {source-arrowhead.shape: cross; width: 90}",
	} {
		board := compileSequence(t, "shape: sequence-diagram\nClient; Server\n"+reply)
		for _, mode := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(out), "X") != 1 || strings.ContainsAny(string(out), "<>◀▶") || !strings.Contains(string(out), "1. 201") {
				t.Fatalf("lost message needs a detached X in either direction:\n%s", out)
			}
		}
	}
}

func TestSequenceSlantedTurnCells(t *testing.T) {
	for _, height := range []string{"1", "14", "80"} {
		for _, reply := range []string{"A <- B", "B -> A"} {
			for _, drop := range []string{"0", height} {
				board := compileSequence(t, "shape: sequence-diagram\nA; B\nA -> B: Ping {height: "+height+"; vertical-gap: 0}\n"+reply+": Pong {height: "+drop+"}")
				for _, mode := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
					out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
					if err != nil {
						t.Fatal(err)
					}
					incoming, outgoing := -1, -1
					lines := strings.Split(string(out), "\n")
					for i, line := range lines {
						if strings.ContainsAny(line, ">▶") {
							incoming = i
						}
						if strings.ContainsAny(line, "<◀") {
							outgoing = i
						}
					}
					if incoming < 0 || outgoing <= incoming || !strings.Contains(strings.Join(lines[outgoing+1:], "\n"), "2. Pong") {
						t.Fatalf("turn must keep the two wires and caption separate:\n%s", out)
					}
					if height == "80" && mode == d2ascii.Unicode && (!strings.Contains(lines[incoming], "└─") || drop != "0" && !strings.Contains(lines[incoming+1], "┌─")) {
						t.Fatalf("the return elbow overwrote the request:\n%s", out)
					}
				}
			}
		}
	}
}

func TestSequenceSimultaneousReceipts(t *testing.T) {
	for _, reply := range []string{"B -> A", "C <- B"} {
		board := compileSequence(t, "shape: sequence-diagram\nA; B; C\nA -> B: Left {height: 120; vertical-gap: -60}\nC -> B: Right {height: 60; vertical-gap: 0}\n"+reply+": ACK")
		for _, mode := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			arrivals, ack := -1, -1
			for i, line := range strings.Split(string(out), "\n") {
				if strings.ContainsAny(line, ">▶") && strings.ContainsAny(line, "<◀") {
					arrivals = i
				} else if strings.ContainsAny(line, "<>◀▶") {
					ack = i
				}
			}
			if arrivals < 0 || ack <= arrivals {
				t.Fatalf("expected two arrivals before the ACK:\n%s", out)
			}
		}
	}
}
