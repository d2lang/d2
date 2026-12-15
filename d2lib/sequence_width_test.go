package d2lib

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

func sequenceAtWidth(t *testing.T, src string, opts CompileOptions) (*d2target.Diagram, *d2graph.Graph, []d2ast.Error) {
	t.Helper()
	opts.LayoutFunc = d2talalayout.DefaultLayout
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	d, g, err := Compile(ctx, src, &opts)
	if err != nil {
		t.Fatal(err)
	}
	return d, g, warnings
}

func sequencePixels(d *d2target.Diagram) int {
	tl, br := d.BoundingBox()
	return br.X - tl.X + int(*d.Config.Pad)*2
}

func TestSequenceWidthExport(t *testing.T) {
	const src = `shape: sequence-diagram
Browser -> API: Request a CSV export of the last 90 days of activity
API -> Queue: Enqueue export with the current filters and time zone
API -> Browser: 202 Accepted
Queue -> Worker: Generate and upload the report
Worker -> Browser: The export is now ready for download`
	natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	if sequencePixels(natural) <= 960 {
		t.Fatal("fixture no longer requires wrapping")
	}
	for _, width := range []int64{640, 960, 1600} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			opts := CompileOptions{SequenceWidth: &width}
			d, g, warnings := sequenceAtWidth(t, src, opts)
			if got := sequencePixels(d); int64(got) > width || len(warnings) > 0 {
				t.Fatalf("wanted width <= %d, got %d, warnings %v", width, got, warnings)
			}
			if d.Connections[0].Label == "" || d.Connections[0].Label != natural.Connections[0].Label || g.Edges[0].Label.Value != d.Connections[0].Label {
				t.Fatal("wrapping changed the authored label")
			}
			if d.Connections[0].FontSize != natural.Connections[0].FontSize {
				t.Fatal("font size changed")
			}
			if width == 1600 {
				a, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				b, err := json.Marshal(natural)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(a, b) {
					t.Fatal("natural layout changed despite fitting")
				}
				return
			}
			if c := d.Connections[4]; c.WrappedLabel != "" {
				t.Fatalf("unused space across three lanes: %q", c.WrappedLabel)
			}
			c := d.Connections[0]
			if !strings.Contains(c.WrappedLabel, "\n") || strings.ReplaceAll(c.WrappedLabel, "\n", " ") != c.Label {
				t.Fatalf("invalid wrapping %q", c.WrappedLabel)
			}
			svg, err := d2svg.Render(d, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(svg, []byte("<tspan")) || bytes.Contains(svg, []byte(c.Label)) {
				t.Fatal("SVG ignored line breaks")
			}
			payload, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var decoded d2target.Diagram
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.Connections[0].WrappedLabel != c.WrappedLabel {
				t.Fatal("JSON round trip lost wrapping")
			}
		})
	}
}

func TestSequenceWidthNumbered(t *testing.T) {
	const src = `shape: sequence-diagram {numbered: inline; mirrored: true}
Client -> API.work: "Fetch pending orders and cancellations\nfrom the selected account"
API.work -> API.work: Verify permission before writing the new orders
checkpoint: {shape: sequence-diagram-checkpoint}
outcome: Result {
  shape: edge-group {branched: true}
  ok: Success {API.work -> Client: Show an overview of the newest orders}
  err: Failure {API.work -> Client: Please try your request again later}
}`
	// Keep the column narrow enough to wrap every message even when the loop turns inward.
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(420)), Pad: go2.Pointer(int64(8))}
	d, g, warnings := sequenceAtWidth(t, src, opts)
	if len(warnings) > 0 || sequencePixels(d) > 420 {
		t.Fatalf("width=%d, warnings=%v", sequencePixels(d), warnings)
	}
	natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	if len(d.Shapes) != len(natural.Shapes) || len(d.Connections) != len(natural.Connections) {
		t.Fatalf("layout probes produced duplicate actors or edges")
	}
	for i, c := range d.Connections {
		if c.SequenceRole != "message" {
			continue
		}
		first := c.VisualCaption()
		if !strings.HasPrefix(first, fmt.Sprintf("%d. ", i+1)) || !strings.Contains(first, "\n") {
			t.Fatalf("expected inline number and wrapped label, got %q", first)
		}
		if i == 0 && !strings.Contains(first, "cancellations\nfrom") {
			t.Fatalf("lost hard break: %q", first)
		}
		if c.Label != natural.Connections[i].Label || c.WrappedLabel != g.Edges[i].WrappedLabel {
			t.Fatalf("authored or wrapped label mismatch for %q", c.Label)
		}
	}
}

func TestSequenceWidthActorGroup(t *testing.T) {
	const src = `shape: sequence-diagram
pool: Payment processing services {
  shape: actor-group
  API; Risk; Bank; Ledger
}
pool.API -> pool.Risk: Check
pool.Risk -> pool.Bank: Hold
pool.Bank -> pool.Ledger: Log
pool.Ledger -> pool.API: OK`
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(560))}
	d, _, warnings := sequenceAtWidth(t, src, opts)
	if got := sequencePixels(d); got > 560 || len(warnings) != 0 {
		t.Fatalf("group should fit in 560 px, got %d with %v", got, warnings)
	}
	short, _, _ := sequenceAtWidth(t, strings.Replace(src, "Payment processing services", "Pool", 1), CompileOptions{})
	for i, c := range d.Connections {
		if c.WrappedLabel != "" || c.Label != short.Connections[i].Label ||
			*c.Route[0] != *short.Connections[i].Route[0] || *c.Route[1] != *short.Connections[i].Route[1] {
			t.Fatalf("a title that fits should leave the timeline unchanged: %s", c.ID)
		}
	}
}

func TestSequenceWidthRelaxesOnlyDefaultSpacing(t *testing.T) {
	const src = `shape: sequence-diagram
UI -> API: Get
API -> DB: Read
DB -> API: Row {style.stroke-dash: 3}
API -> UI: OK {style.stroke-dash: 3}`
	natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(320))}
	fit, _, warnings := sequenceAtWidth(t, src, opts)
	if len(warnings) != 0 || sequencePixels(fit) > 320 || sequencePixels(fit) < 319 || sequencePixels(natural) <= 320 {
		t.Fatalf("unexpected widths: natural %d, requested 320, got %d with %v", sequencePixels(natural), sequencePixels(fit), warnings)
	}
	for i, e := range fit.Connections {
		if e.WrappedLabel != "" || e.FontSize != natural.Connections[i].FontSize || e.Route[0].Y != natural.Connections[i].Route[0].Y {
			t.Fatalf("spacing change altered message %s", e.ID)
		}
	}
	for _, setting := range []string{"grid-gap", "horizontal-gap"} {
		s := src + "\n" + setting + ": 80"
		want, _, _ := sequenceAtWidth(t, s, CompileOptions{})
		got, _, warnings := sequenceAtWidth(t, s, opts)
		if len(warnings) != 1 || sequencePixels(got) != sequencePixels(want) {
			t.Errorf("%s override ignored: width %d, expected %d with one warning, got %v", setting, sequencePixels(got), sequencePixels(want), warnings)
		}
	}
}

func TestSequenceWidthImpossible(t *testing.T) {
	const src = `shape: sequence-diagram
App -> API: /v1/exports/leave-this-opaque-identifier-alone
API -> App: |json
  { "city": "San Francisco" }
|
App -> API: |md
  **Preserve this Markdown and its spaces**
|`
	natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	d, _, warnings := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: go2.Pointer(int64(160)), InputPath: "width.d2"})
	if len(warnings) != 1 || warnings[0].Code != "sequence-width-overflow" || warnings[0].Range.Path != "width.d2" || !strings.Contains(warnings[0].Message, fmt.Sprintf("%d px", sequencePixels(d))) {
		t.Fatalf("missing width diagnostic: %+v", warnings)
	}
	if sequencePixels(d) <= 160 {
		t.Fatal("diagram was truncated")
	}
	for i, c := range d.Connections {
		if c.WrappedLabel != "" || c.Label != natural.Connections[i].Label {
			t.Fatalf("modified an opaque label: %+v", c)
		}
	}
}

func TestSequenceWidthScriptAndPremeasurement(t *testing.T) {
	const src = `shape: sequence-diagram {numbered: true}
Browser -> API: すべてのレポートをまとめて一度にダウンロードします
API -> Browser: اكتمل تحميل الملفات وأصبح التقرير جاهزًا للمراجعة
Browser -> API: Long message with several segments in bold {style.bold: true}`
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	pre := g.Texts()
	for _, txt := range pre {
		txt.Dimensions = *d2graph.GetTextDimensions(nil, ruler, txt, nil)
	}
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(360))}
	d, _, warn := sequenceAtWidth(t, src, opts)
	if len(warn) > 0 || sequencePixels(d) > 360 {
		t.Fatalf("unexpected width=%d, warnings=%v", sequencePixels(d), warn)
	}
	opts.MeasuredTexts = pre
	premeasured, _, _ := sequenceAtWidth(t, src, opts)
	for i, c := range d.Connections {
		if c.SequenceRole != "message" {
			continue
		}
		other := premeasured.Connections[i]
		if c.WrappedLabel == "" || c.WrappedLabel != other.WrappedLabel || c.LabelWidth != other.LabelWidth || c.LabelHeight != other.LabelHeight {
			t.Fatalf("premeasured result differed at %d: %q vs %q", i, c.WrappedLabel, other.WrappedLabel)
		}
	}
}

func TestSequenceWidthLongProse(t *testing.T) {
	msg := strings.Repeat("Read this record from the export request ", 10) + "before writing a new one"
	d, _, warn := sequenceAtWidth(t, "shape: sequence-diagram\na -> b: "+msg, CompileOptions{SequenceWidth: go2.Pointer(int64(360))})
	if len(warn) > 0 || sequencePixels(d) > 360 {
		t.Fatalf("width=%d warnings=%v", sequencePixels(d), warn)
	}
	if wrapped := d.Connections[0].WrappedLabel; strings.ReplaceAll(wrapped, "\n", " ") != msg {
		t.Fatalf("long label changed: %q", wrapped)
	}
}

func TestSequenceWidthScope(t *testing.T) {
	for _, w := range []int64{-1, 0} {
		if _, _, err := Compile(t.Context(), "shape: sequence-diagram\na -> b", &CompileOptions{SequenceWidth: &w}); err == nil {
			t.Fatal("expected a width validation error")
		}
	}
	for _, src := range []string{
		"a -> b: an ordinary graph label which should never be reflowed",
		"s: {shape: sequence-diagram; a -> b: a nested sequence keeps natural width}",
		"shape: sequence-diagram\na -> b: the first step keeps natural width\nsteps: {more: {b -> a: the next step does too}}",
		"shape: sequence_diagram\na -> b: preserve the legacy layout too",
	} {
		d, _, warn := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: go2.Pointer(int64(10))})
		for _, warning := range warn {
			if warning.Code == "sequence-width-overflow" {
				t.Fatal(warning)
			}
		}
		for _, board := range append(d.Steps, d) {
			for _, c := range board.Connections {
				if c.WrappedLabel != "" {
					t.Fatalf("wrapped %q outside standalone v2", src)
				}
			}
		}
	}
}

func TestSequenceWidthWithActorLifetime(t *testing.T) {
	const src = `shape: sequence-diagram {numbered: true; mirrored: true}
Queue -> Worker.create: Prepare a worker for the next batch of products
Queue -> Worker.job: Calculate inventory and discounts
Worker.job -> Queue: Updated
Queue -> Worker.delete: Shut down the temporary worker`
	d, _, warnings := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: go2.Pointer(int64(365))})
	if len(warnings) != 0 || sequencePixels(d) > 365 || d.Connections[0].WrappedLabel == "" {
		t.Fatalf("lifetime layout at %d px, warnings %v", sequencePixels(d), warnings)
	}
	counts := map[string]int{}
	for _, s := range d.Shapes {
		counts[s.SequenceRole]++
	}
	if counts["actor"] != 2 || counts["delete"] != 1 || counts["span"] != 1 || counts["repeat"] != 1 {
		t.Fatalf("layout probes leaked objects: %v", counts)
	}
	if d.Connections[0].Dst != "Worker" || d.Connections[3].Dst != "Worker.delete" || d.Connections[3].SequenceNumber != 4 {
		t.Fatal("creation, deletion or numbering lost after wrapping")
	}
}

func TestSequenceWidthDetachedNears(t *testing.T) {
	const src = `shape: sequence-diagram
a -> b: Review all the recent team activities for the current quarter to date
title: Title {near: top-center}
status: Status {near: center-right}
`
	natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	for _, width := range []int64{420, 1200} {
		d, g, warnings := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: &width})
		if got := sequencePixels(d); int64(got) > width || len(warnings) > 0 {
			t.Fatalf("wanted width <= %d, got %d, warnings %v", width, got, warnings)
		}
		if len(d.Shapes) != len(natural.Shapes) || len(g.Root.Children) != 4 || len(g.Root.ChildrenArray) != 4 {
			t.Fatalf("trial layout lost or duplicated a near object: %d shapes, %d children, %d child entries", len(d.Shapes), len(g.Root.Children), len(g.Root.ChildrenArray))
		}
	}
}

func TestSequenceWidthCJKIdentifiers(t *testing.T) {
	for _, id := range []string{
		"/v1/注文履歴の一覧取得",
		"https://例え.jp/注文履歴",
		"注文履歴_一覧取得",
		"注文履歴-一覧取得",
	} {
		src := "shape: sequence-diagram\na -> b: \"すべてのレポートをまとめて一度にダウンロードします " + id + "\""
		d, _, _ := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: go2.Pointer(int64(330))})
		wrapped := d.Connections[0].WrappedLabel
		if !strings.Contains(wrapped, id) || !strings.Contains(wrapped, "\n") {
			t.Errorf("expected wrapped prose with intact identifier %q, got %q", id, wrapped)
		}
	}
}

func TestSequenceTargetScope(t *testing.T) {
	const src = `shape: sequence-diagram
Client -> API: Request an export of every transaction in the last ninety days
API -> Client: Export ready
scenarios: {
  delayed: {(API -> Client)[0].label: Export will be available in the morning}
  cancelled: {(API -> Client)[0].label: Cancelled}
}`
	opts := CompileOptions{
		SequenceWidth: go2.Pointer(int64(360)), SequenceTarget: []string{"scenarios", "delayed"},
		LayoutReuse: true, Title: "Order history",
	}
	d, _, warnings := sequenceAtWidth(t, src, opts)
	if len(warnings) != 0 || d.Config.Pad == nil || *d.Config.Pad != 24 {
		t.Fatalf("padding %v, warnings %v", d.Config.Pad, warnings)
	}
	selected := d.GetBoard(opts.SequenceTarget)
	if selected.Config == nil || selected.Config.Pad == nil || sequencePixels(selected) > 360 {
		t.Fatal("the selected board must fit when rendered directly")
	}
	if !strings.Contains(selected.Connections[0].WrappedLabel, "\n") || !strings.Contains(selected.SequenceDescription, "available in the morning") {
		t.Fatalf("selected board has no wrapping or description: %q %q", selected.Connections[0].WrappedLabel, selected.SequenceDescription)
	}
	for _, board := range []*d2target.Diagram{d, d.Scenarios[1]} {
		if board.Connections[0].WrappedLabel != "" || board.SequenceDescription != "" {
			t.Fatal("an unselected board was treated as a standalone sequence")
		}
	}

	opts.SequenceWidth = go2.Pointer(int64(100))
	d, _, warnings = sequenceAtWidth(t, "vars.d2-config.pad: 7\n"+src, opts)
	if *d.Config.Pad != 7 || len(warnings) != 1 || warnings[0].Code != "sequence-width-overflow" || warnings[0].Range.Start.Line != 5 {
		t.Fatalf("padding %d, warnings %v", *d.Config.Pad, warnings)
	}
	actual, err := d2svg.CanvasWidth(d.GetBoard(opts.SequenceTarget), 7)
	if err != nil || !strings.Contains(warnings[0].Message, fmt.Sprintf("%d px", actual)) {
		t.Fatalf("width %d, error %v, warning %v", actual, err, warnings[0])
	}
}
