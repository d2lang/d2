package d2scenebuild_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
)

func sequencePrint(t *testing.T, src string, width int64) (*d2scene.Document, []d2ast.Error) {
	t.Helper()
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	enabled := true
	diagram, _, err := d2lib.Compile(ctx, "layout: sequence"+src, &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout, SequenceWidth: &width,
		SequenceAppendix: d2lib.SequenceAppendix{Enabled: &enabled, Native: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := d2scenebuild.Build(ctx, diagram, d2scenebuild.Options{
		Pad: diagram.Config.Pad, Appendix: true,
		LinkBudget: d2scenebuild.LinkBudget{MaxRegions: 16, MaxStringBytes: 1 << 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc, warnings
}

func TestSequencePrintedMessageOwners(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"first", "\nShop -> Bank: Authorize {tooltip: Hold}\nBank -> Shop: Approved", []string{"1", "Authorize", "Hold"}},
		{"second", "\nShop -> Bank: Authorize\nBank -> Shop: Approved {tooltip: Hold}", []string{"2", "Approved", "Hold"}},
		{"empty caption", "\nA <- B: {tooltip: Reply}", []string{"1", "B → A", "Reply"}},
		// The fonts of PNG and PDF have the two-way arrow only as a color emoji.
		{"two ways", "\nA <-> B: {tooltip: Sync}", []string{"1", "A <-> B", "Sync"}},
		{"inline", " {numbered: inline}\nA -> B: Pay\nA -> B: Pay {tooltip: Again}", []string{"2. Pay", "Again"}},
		{"no numbers", " {numbered: false}\nA: Shop\nB: Bank\nA -> B: Pay\nA.job -> B: Pay {tooltip: Again}", []string{"Pay · Shop → Bank (2 of 2)", "Again"}},
		{"actor and waits", "\nA: Shop {tooltip: Seller}\nA -- A: Pause {tooltip: Short}\nA -- B: Pause {tooltip: Long}\nA -> B: Pay {tooltip: Sent}", []string{"1", "Seller", "Pause · Shop", "Short", "Pause · Shop – B", "Long", "1", "Pay", "Sent"}},
		{"replicas", ` {numbered: false}
east: East {shape: actor-group; db: DB; api: API}
west: West {shape: actor-group; db: DB}
east.db -> west.db: Sync
west.db -> east.db: Sync {tooltip: Return}
west.db <- east.db.job: Sync {tooltip: Repeat}
east.api -> east.db: Check {tooltip: Status}`, []string{
			"Sync · DB (West) → DB (East)", "Return",
			"Sync · DB (East) → DB (West) (2 of 2)", "Repeat",
			"Check · API → DB (East)", "Status",
		}},
		{"shared and local waits", `
a: East {shape: actor-group; x: Shop {shape: actor-group; db: DB}}
b: West {shape: actor-group; x: Shop {shape: actor-group; db: DB}}
a.x.db -> b.x.db: Copy
a.x.db -- b.x.db: Wait {tooltip: Replicate}
b.x.db -- b.x.db: Wait {tooltip: Start}`, []string{
			"Wait · DB (East / Shop) – DB (West / Shop)", "Replicate",
			"Wait · DB (West / Shop)", "Start",
		}},
		{"matching labels", ` {numbered: false}
a: DB
b: DB
a -> b: Sync {tooltip: Transfer}
b -> b: Sync {tooltip: Local}`, []string{"Sync · DB → DB", "Transfer", "Sync · DB", "Local"}},
		{"numbered repeats", "\nA -> B: Pay\nA -> B: Pay {tooltip: Again}", []string{"2", "Pay", "Again"}},
		{"branches", `
A -> B: Pay
f: {shape: edge-group {branched: true; numbered: true}
  ok: Approved {A -> B: Send {tooltip: First}}
  no: Declined {A -> B: Log {tooltip: Second}}
}`, []string{"2a", "Send", "First", "2b", "Log", "Second"}},
		{"Markdown link", `
A -> B: |md
  [**Checkout**](https://example.com "Payment receipt")
|`, []string{"1", "Checkout", "Payment receipt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, warnings := sequencePrint(t, tc.src, 640)
			last := doc.Root.Children[len(doc.Root.Children)-1]
			if last.ID != "appendix" || len(warnings) != 0 {
				t.Fatalf("last node %q, warnings %v", last.ID, warnings)
			}
			var got []string
			var visit func(*d2scene.Node)
			visit = func(node *d2scene.Node) {
				if run, ok := node.Primitive.(d2scene.TextRun); ok {
					got = append(got, run.Text)
				}
				for _, child := range node.Children {
					visit(child)
				}
			}
			visit(last)
			if !slices.Equal(tc.want, got) {
				t.Fatalf("printed %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFootnoteNumbersSkipMessages(t *testing.T) {
	diagram, _, err := d2lib.Compile(t.Context(), `
s: {
  layout: sequence {numbered: false}
  A: {tooltip: Shop}
  A -> B: Pay {tooltip: Sent}
}
c -> d: record {tooltip: Nightly}
d -> e: export {tooltip: Weekly}`, &d2lib.CompileOptions{LayoutFunc: d2dagrelayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := d2scenebuild.Build(t.Context(), diagram, d2scenebuild.Options{
		Appendix: true, LinkBudget: d2scenebuild.LinkBudget{MaxRegions: 16, MaxStringBytes: 1 << 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ids := make(map[string]bool)
	var visit func(*d2scene.Node)
	visit = func(node *d2scene.Node) {
		if strings.HasPrefix(node.ID, "appendix:row:") {
			if ids[node.ID] {
				t.Errorf("node ID %s is used twice", node.ID)
			}
			ids[node.ID] = true
		}
		if run, ok := node.Primitive.(d2scene.TextRun); ok {
			got = append(got, run.Text)
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(doc.Root.Children[len(doc.Root.Children)-1])
	if want := []string{"1", "Shop", "Pay · A → B", "Sent", "2", "Nightly", "3", "Weekly"}; !slices.Equal(got, want) {
		t.Fatalf("printed %q, want %q", got, want)
	}
}

func TestSequencePrintedMessageWidth(t *testing.T) {
	const heading = "Check whether the customer is eligible for the discount before making this purchase"
	const body = "The offer expires tomorrow at noon"
	doc, warnings := sequencePrint(t, "\nA -> B: "+heading+" {tooltip: "+body+"}", 300)
	if doc.ViewBox.Width > 300 || len(warnings) != 0 {
		t.Fatalf("width %v, warnings %v", doc.ViewBox.Width, warnings)
	}
	last := doc.Root.Children[len(doc.Root.Children)-1]
	var bold, regular []string
	for _, n := range last.Children[1].Children {
		if run, ok := n.Primitive.(d2scene.TextRun); ok && run.Anchor == d2scene.AnchorStart {
			if run.Font.Weight == 700 {
				bold = append(bold, run.Text)
			} else {
				regular = append(regular, run.Text)
			}
		}
	}
	if len(bold) < 2 || strings.Join(bold, " ") != heading || strings.Join(regular, " ") != body {
		t.Fatalf("heading %q, body %q", bold, regular)
	}

	// The small message fits. Its unbreakable printed heading does not.
	doc, warnings = sequencePrint(t, "\nA -> B: "+strings.Repeat("W", 27)+" {style.font-size: 8; tooltip: X}", 350)
	if doc.ViewBox.Width <= 350 || len(warnings) != 1 || warnings[0].Code != "sequence-width-overflow" ||
		!strings.Contains(warnings[0].Message, fmt.Sprintf("needs %.0f px", doc.ViewBox.Width)) {
		t.Fatalf("width %v, warnings %v", doc.ViewBox.Width, warnings)
	}
}
