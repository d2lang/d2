package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
)

// Remember to add if err != nil checks in production.
func main() {
	pad := int64(5)
	diagram, _, _ := d2lib.Compile(context.Background(), "x -> y", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
		ThemeID:    &d2themescatalog.GrapeSoda.ID,
	})
	out, _ := d2svg.Render(diagram, &d2svg.RenderOpts{
		Pad: &pad,
	})
	_ = os.WriteFile(filepath.Join("out.svg"), out, 0600)
}
