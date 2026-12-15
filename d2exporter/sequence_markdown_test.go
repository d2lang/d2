package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
)

func TestSequenceMarkdownClearance(t *testing.T) {
	const head = `shape: sequence-diagram
App; API; DB
API.request: {style.fill: slategray; width: 60}
App -> API.request: Open
App -> DB: |md
  **Check stock**`
	const start = head + "\n|"
	const end = "\nAPI.request -> App: Done"
	for _, tc := range []struct{ source, fill string }{
		{start + end, color.N7},
		{start + " {style.fill: pink}" + end, "pink"},
		{start + " {style.fill: transparent}" + end, color.None},
		{"style.fill: transparent\n" + start + end, ""},
		{"shape: sequence-diagram\nApp -> DB: |md\n**Check stock**\n|", ""},
	} {
		d, err := compile(t.Context(), tc.source)
		require.NoError(t, err)
		var md *d2target.Connection
		for i := range d.Connections {
			if d.Connections[i].Language == "markdown" {
				md = &d.Connections[i]
			}
		}
		require.NotNil(t, md)
		require.Equal(t, tc.fill, md.Fill, tc.source)
	}

	// The automatic backdrop must not replace a fenced block's own panel.
	for _, style := range []string{"", " {style.fill: pink}"} {
		d, err := compile(t.Context(), head+"\n\n  ```json\n  {}\n  ```\n|"+style+end)
		require.NoError(t, err)
		for _, theme := range []int64{0, 200} {
			out, err := d2svg.Render(d, &d2svg.RenderOpts{ThemeID: &theme})
			require.NoError(t, err)
			if style == "" {
				require.Contains(t, string(out), "fill-N6 stroke-N4")
			} else {
				require.NotContains(t, string(out), "fill-N6 stroke-N4")
			}
		}
	}
}
