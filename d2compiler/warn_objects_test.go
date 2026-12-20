package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestObjectSettingWarnings(t *testing.T) {
	const (
		track   = "empty-grid-track"
		grid    = "grid-gap-without-grid"
		elk     = "elk-constraint-with-dagre"
		icon    = "icon-option-without-icon"
		tooltip = "tooltip-position-without-text"
	)
	for _, tc := range []struct {
		name, src, engine, code string
		line                    int
	}{
		{"unused weighted row", "p: {layout: grid {heights: 1 1 1 4}; a;b;c;d;e;f}", "", track, 1},
		{"unused weighted column", "layout: grid {flow: column; widths: 1 1 1 4}\na;b;c;d;e;f", "", track, 1},
		{"full rows", "layout: grid {heights: 1 1 1 4; flow: column}\na;b;c;d;e;f", "", "", 0},
		{"partial last row", "layout: grid {heights: 1 1 1 4}\na;b;c;d;e;f;g", "", "", 0},
		{"explicit holes", "layout: grid {heights: 1 1 1 4; map: |\na b\nc d\ne f\n_ _\n|}", "", "", 0},
		{"row used in scenario", "p: {layout: grid {heights: 1 1 1 4}; a;b;c;d;e;f}\nscenarios.next.p.g", "", "", 0},
		{"grid gap", "panel: {\n grid-gap: 32\n api; worker\n}", "", grid, 2},
		{"horizontal gap", "panel.horizontal-gap: 32", "", grid, 1},
		{"vertical gap at board root", "vertical-gap: 32\napi; worker", "", grid, 1},
		{"grid nested inside owner", "panel.grid-gap: 32\npanel.inner: {grid-columns: 1; api}", "", grid, 1},
		{"grid supplied later", "panel.grid-gap: 32\npanel.grid-rows: 1", "", "", 0},
		{"grid supplied by class", "classes.tiled.grid-columns: 1\npanel: {class: tiled; grid-gap: 32; api}", "", "", 0},
		{"gap supplied by class", "classes.narrow.grid-gap: 32\npanel.class: narrow", "", "", 0},
		{"gap supplied by glob", "panel\n*.horizontal-gap: 20", "", "", 0},
		{"gap supplied by variable spread", "vars.opts: {grid-gap: 4}\npanel: { ...${opts} }", "", "", 0},
		{"grid supplied by scenario", "panel.grid-gap: 32\nscenarios.tiled: {panel.grid-columns: 1}", "", "", 0},
		{"distinct layer grid", "panel.grid-gap: 32\nlayers.tiled.panel: {grid-columns: 1; grid-gap: 32}", "", grid, 1},
		{"nested board gap", "layers.tiled: {\n panel.grid-gap: 32\n}", "", grid, 2},
		{"sequence spacing", "layout: sequence\ngrid-gap: 10\nhorizontal-gap: 40\nvertical-gap: 50\na -> b: Hello", "", "", 0},
		{"sequence spacing supplied by scenario", "panel.vertical-gap: 20\nscenarios.timed.panel: {layout: sequence; a -> b}", "", "", 0},
		{"sequence timeline spacing", `layout: sequence
a.n: Note {shape: page; vertical-gap: 17}
b.e: Event {shape: diamond; vertical-gap: 17}
a.r: {shape: actor; vertical-gap: 17}
cp: {shape: sequence-diagram-checkpoint; vertical-gap: 17}
f: {shape: edge-group {branched: true}; vertical-gap: 17; ok: {vertical-gap: 17; a -> b}}
b -> a`, "", "", 0},
		{"horizontal gap on sequence note", "layout: sequence\na.note: {shape: page; horizontal-gap: 12}", "", grid, 2},
		{"vertical gap on participant", "layout: sequence\na.vertical-gap: 12\na -> b", "", grid, 2},
		{"vertical gap on positioned title", "layout: sequence\ntitle: {near: top-center; vertical-gap: 12}\na -> b", "", grid, 2},
		{"explicit Dagre", "vars.d2-config.layout-engine: dagre\nentry.elk-layer-constraint: first", "", elk, 2},
		{"ELK override", "vars.d2-config.layout-engine: dagre\nentry.elk-layer-constraint: last", "elk", "", 0},
		{"Dagre override", "vars.d2-config.layout-engine: elk\nentry.elk-layer-constraint: last", "dagre", elk, 2},
		{"Dagre neutral constraint", "entry.elk-layer-constraint: none", "dagre", "", 0},
		{"unspecified engine", "entry.elk-layer-constraint: first", "", "", 0},
		{"third party engine", "entry.elk-layer-constraint: first", "tala", "", 0},
		{"constraint via class", "classes.layered.elk-layer-constraint: first\nentry.class: layered", "dagre", "", 0},
		{"constraint via variable", "vars.side: first\nentry.elk-layer-constraint: ${side}", "dagre", "", 0},
		{"icon position", "api.icon.near: bottom-right", "", icon, 1},
		{"positive icon radius", "api: {\n icon: {style.border-radius: 5}\n}", "", icon, 2},
		{"neutral icon radius", "api.icon.style.border-radius: 0", "", "", 0},
		{"icon supplied later", "api.icon.near: bottom-right\napi.icon: image.svg", "", "", 0},
		{"icon from class", "classes.image.icon: i.svg\napi: {class: image; icon.style.border-radius: 6; icon.near: bottom-right}", "", "", 0},
		{"icon option from class", "classes.round.icon.style.border-radius: 4\napi.class: round", "", "", 0},
		{"connection icon", "a -> b: {icon.near: center-left; icon.style.border-radius: 8; icon.style.animated: true}", "", "", 0},
		{"icon from scenario", "api.icon.style.border-radius: 8\nscenarios.withImage.api.icon: i.svg", "", "", 0},
		{"icon from import", "api: @icon\napi.icon.near: bottom-right", "", "", 0},
		{"tooltip position", "api.tooltip.near: top-left", "", tooltip, 1},
		{"empty tooltip", "api.tooltip: \"\" {near: top-left}", "", tooltip, 1},
		{"tooltip supplied later", "api.tooltip.near: top-left\napi.tooltip: a tip", "", "", 0},
		{"tooltip from class", "classes.withTip.tooltip: tip\napi: {class: withTip; tooltip.near: top-left}", "", "", 0},
		{"tooltip on linked shape", "api.tooltip.near: top-left\napi.link: https://example.org", "", "", 0},
		{"dropped self link", "api.tooltip.near: top-left\napi.link: root", "", tooltip, 1},
		{"tooltip from scenario", "api.tooltip.near: top-left\nscenarios.named.api.tooltip: a tip", "", "", 0},
		{"tooltip from step", "steps: {\n a: {api.tooltip.near: top-left}\n b: {api.tooltip: a tip}\n}", "", "", 0},
		{"position replaced in scenario", "api.tooltip.near: top-left\nscenarios.named.api.tooltip: a tip {near: bottom-right}", "", tooltip, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) {
				switch w.Code {
				case grid, track, elk, icon, tooltip:
					got = append(got, w)
				}
			})
			opts := &d2compiler.CompileOptions{
				Context: ctx, CheckSourceWarnings: true, WarningLayout: tc.engine,
				FS: fstest.MapFS{"icon.d2": {Data: []byte("icon: i.svg")}},
			}
			if _, _, err := d2compiler.Compile("objects.d2", strings.NewReader(tc.src), opts); err != nil {
				t.Fatal(err)
			}
			if tc.code == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected warnings: %+v", got)
				}
			} else if len(got) != 1 || got[0].Code != tc.code || got[0].Range.Start.Line+1 != tc.line {
				t.Fatalf("got warnings %+v, want %s on line %d", got, tc.code, tc.line)
			}
		})
	}
}
