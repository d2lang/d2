package d2exporter_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// The patch behind a label that would be lost on the theme's canvas blends into
// the fill under the label. Every other label keeps the canvas.
func TestConnectionLabelWash(t *testing.T) {
	const board = "style.fill: \"#0b1021\"\n"
	const white = "{style.font-color: white}\n"
	const navy = "{style.font-color: navy}\n"
	const v1 = "shape: sequence_diagram\na; b\n"
	const v2 = "layout: sequence\na; b\n"
	for _, tc := range []struct{ name, source, fill string }{
		{"default label on a dark board", board + "a -> b: GET", "N7"},
		{"white label on the default board", "a -> b: GET " + white, "N7"},
		{"white label on a dark board", board + "a -> b: GET " + white, "#0b1021"},
		{"gray label on a dark board", board + "a -> b: GET {style.font-color: gray}", "N7"},
		{"navy label on a dark board", board + "a -> b: GET " + navy, "N7"},
		{"dark container", "box: {style.fill: navy; a -> b: GET " + white + "}", "navy"},
		{"orange label on a dark container", "box: {style.fill: \"#264653\"; a -> b: GET {style.font-color: orange}}", "#264653"},
		{"transparent container", board + "box: {style.fill: transparent; a -> b: GET " + white + "}", "#0b1021"},
		{"default container on a dark board", board + "box: {a -> b: GET " + white + "}", "#0b1021"},
		{"white label on a see-through container", "box: {style: {fill: navy; opacity: 0.5}; a -> b: GET " + white + "}", ""},
		{"navy label on a see-through container", "box: {style: {fill: \"#264653\"; opacity: 0.5}; a -> b: GET " + navy + "}", "N7"},
		{"white label on a gradient", "style.fill: \"linear-gradient(navy, black)\"\na -> b: GET " + white, ""},
		{"navy label on a gradient", "style.fill: \"linear-gradient(navy, black)\"\na -> b: GET " + navy, "N7"},
		{"transparent board", "style.fill: transparent\nbox: {style.fill: navy; a -> b: GET " + white + "}", ""},
		{"between containers", board + "x.style.fill: green\ny.style.fill: green\nx.a -> y.b: GET " + white, "#0b1021"},
		{"container to its child", board + "box: {style.fill: green; a}\nbox -> box.a: GET " + white, "green"},
		{"child to its container", board + "box: {style.fill: green; a}\nbox.a -> box: GET " + white, "green"},
		{"self-loop", "a: {style.fill: navy; b}\na -> a: retry " + white, "N7"},
		{"explicit fill", board + "a -> b: GET {style: {font-color: white; fill: green}}", "green"},
		{"dark theme, light container", "box: {style.fill: white; a -> b: GET " + navy + "}", "white"},
		{"dark theme, light gradient", "style.fill: \"linear-gradient(white, pink)\"\na -> b: GET " + white, "N7"},

		{"message", board + v1 + "a -> b: GET " + white, "#0b1021"},
		{"message between spans", v1 + "a.style.fill: navy\na.x -> a.y: retry " + white, "N7"},
		{"message written outside its diagram", "box: {style.fill: navy; s: {style.fill: transparent; " + v1 + "}}\nbox.s.a -> box.s.b: GET " + white, "navy"},
		{"message in a group", board + v1 + "g: {a -> b: GET " + white + "}", "#0b1021"},
		{"white message in a filled group", v1 + "g: {style.fill: navy; a -> b: GET " + white + "}", ""},
		{"navy message in a light group on a dark board", board + v1 + "g: {style.fill: white; a -> b: GET " + navy + "}", "N7"},
		{"message in a frame", board + v2 + "g: {shape: edge-group; a -> b: GET " + white + "}", "#0b1021"},
		{"white message in a filled frame", "style.fill: white\n" + v2 + "g: {shape: edge-group; style.fill: navy; a -> b: GET " + white + "}", ""},
		{"navy message in a filled frame", "style.fill: white\n" + v2 + "g: {shape: edge-group; style.fill: \"#264653\"; a -> b: GET " + navy + "}", "N7"},
		{"navy message in a light frame on a dark board", board + v2 + "g: {shape: edge-group; style.fill: white; a -> b: GET " + navy + "}", "N7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var theme int64
			if strings.HasPrefix(tc.name, "dark theme") {
				theme = 200
			}
			c := compileExportArrowheads(t, tc.source, theme).Connections[0]
			alpha := d2target.DEFAULT_LABEL_FILL_OPACITY
			if tc.fill == "" || tc.name == "explicit fill" {
				alpha = 0
			}
			if c.Fill != tc.fill || c.FillOpacity != alpha {
				t.Errorf("got fill %q at %v, want %q at %v", c.Fill, c.FillOpacity, tc.fill, alpha)
			}
		})
	}
}
