package appendixplan

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestSequenceCalloutsDoNotUseFootnoteNumbers(t *testing.T) {
	pinned := d2target.Shape{ID: "Shop", SequenceRole: "actor", Tooltip: "Checkout service", TooltipPosition: "top-center", Opacity: 1}
	if rows := New([]d2target.Shape{pinned}).Rows; len(rows) != 0 {
		t.Fatalf("printed a footer for a tooltip with no badge: %v", rows)
	}
	bank := d2target.Shape{ID: "Bank", SequenceRole: "actor", Tooltip: "Card issuer", Opacity: 1}
	bank.Pos.X = 240
	plan := New([]d2target.Shape{pinned, bank})
	if len(plan.Rows) != 1 || plan.Rows[0].Text != "Card issuer" || plan.Markers[1].Tooltip != 1 {
		t.Fatalf("the first visible badge must refer to the first row: %+v", plan)
	}
	pinned.Link = "https://example.org"
	plan = New([]d2target.Shape{pinned, bank})
	if len(plan.Rows) != 2 || plan.Markers[0].Tooltip != 0 || plan.Markers[0].Link != 1 || plan.Markers[1].Tooltip != 2 {
		t.Fatalf("lost a link or changed the badge order: %+v", plan)
	}
}
