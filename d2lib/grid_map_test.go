package d2lib

import "testing"

func TestGridMapContentSizing(t *testing.T) {
	const src = `layout: grid; layout.map: |
  Web     Mobile   Kiosk   Logs
  API     API      API     Logs
  Orders  Billing  Search  Logs
  SQL     SQL      Cache   Logs
|
layout.gap: 10
steps: {
  rename: {Web: Merchant dashboard}
}
`
	d, _ := compileGridMotionTest(t, src)
	if len(d.Steps) != 1 || len(d.Shapes) != 10 {
		t.Fatalf("got %d steps and %d shapes", len(d.Steps), len(d.Shapes))
	}
	after := d.Steps[0]
	delta := shapeByID(t, after, "Web").Width - shapeByID(t, d, "Web").Width
	if delta <= 0 {
		t.Fatal("longer label did not expand the first column")
	}
	for _, id := range []string{"Orders", "API", "SQL", "Mobile", "Billing", "Kiosk", "Search", "Cache", "Logs"} {
		before, now := shapeByID(t, d, id), shapeByID(t, after, id)
		want := 0
		if id == "Orders" || id == "API" || id == "SQL" {
			want = delta
		}
		if got := now.Width - before.Width; got != want {
			t.Errorf("%s grew by %d, want %d", id, got, want)
		}
	}
	web, api, logs := shapeByID(t, after, "Web"), shapeByID(t, after, "API"), shapeByID(t, after, "Logs")
	sql, cache := shapeByID(t, after, "SQL"), shapeByID(t, after, "Cache")
	if api.Pos.X != web.Pos.X || api.Pos.X+api.Width+10 != logs.Pos.X ||
		sql.Pos.X+sql.Width+10 != cache.Pos.X || logs.Pos.Y != web.Pos.Y ||
		logs.Pos.Y+logs.Height != sql.Pos.Y+sql.Height {
		t.Fatal("spanning shapes lost alignment after changing a label")
	}
}

func TestGridMapNestedPlacement(t *testing.T) {
	d, _ := compileGridMotionTest(t, `
panel.layout: grid
panel.layout.map: |
  inner  inner  rail
  inner  inner  _
|
panel.inner.layout: grid
panel.inner.layout.map: | src dst |
panel.inner.src -> panel.inner.dst
panel.rail -> outside
`)
	inner, side := shapeByID(t, d, "panel.inner"), shapeByID(t, d, "panel.rail")
	left, right := shapeByID(t, d, "panel.inner.src"), shapeByID(t, d, "panel.inner.dst")
	if len(d.Connections) != 2 || inner.Pos.X+inner.Width > side.Pos.X ||
		left.Pos.X < inner.Pos.X || left.Pos.X+left.Width > right.Pos.X ||
		right.Pos.X+right.Width > inner.Pos.X+inner.Width {
		t.Fatal("nested grid lost child placement or edge endpoints")
	}
}
