package lspserver

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/assert"
)

func TestRenameCycleCenter(t *testing.T) {
	const uri = "untitled:cycle"
	for _, input := range []string{
		`ring: {layout: cycle {center: bu¦s}; bus -> A; B}`,
		`ring: {shape: package; layout: cycle; bu¦s -> A; B}
ring.layout.center: bus`,
		`layout: cycle {center: bus}
bu¦s -> x`,
		`classes.ring.layout: cycle
net: {class: ring; layout.center: bu¦s; bus -> e}`,
		// A class of the board itself.
		`classes.ring.layout: cycle
class: ring; layout.center: bu¦s; bus -> e`,
		`classes.main.style.fill: red
class: main; bu¦s; bus -> e`,
		`class: missing; bu¦s; bus -> e`,
	} {
		c := newTestClient(t)
		pos := openAtCursor(t, c, uri, input)
		edits := c.rename(pos, "orders.v2")[uri]
		assert.Equal(t, 2, len(edits))
		got := applyEdits(t, strings.ReplaceAll(input, "¦", ""), edits)
		_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
		assert.Success(t, err)
		assert.Equal(t, 2, strings.Count(got, "orders.v2"))
	}
	for _, input := range []string{
		`classes.fan.layout: cycle {center: bus}
a: {class: fan; bu¦s -> A}
b: {class: fan; bus -> B}`,
		`classes.fan.layout: cycle {center: bus}
class: fan; bu¦s -> A`,
		`vars.hub: bus
layout: cycle {center: ${hub}}
bu¦s -> A`,
	} {
		c := newTestClient(t)
		pos := openAtCursor(t, c, uri, input)
		rpcErr := c.requestError("textDocument/rename", renameParams{pos, "orders"})
		assert.Equal(t, -32803, rpcErr.Code)
		assert.True(t, strings.Contains(rpcErr.Message, "cycle center"))
	}
}
