package d2exporter_test

import (
	"bytes"
	"context"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2renderers/d2raster"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/label"
)

func TestPortExport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := compile(ctx, `
direction: right
service: {
  charge: {shape: port {side: left}; style.fill: magenta}
  refund: {shape: port {side: left; icon: none}}
  settled: {shape: port {side: right; icon: tab}; style.fill: gold}
  hidden: "" {shape: port {side: bottom}}
}
checkout -> service.charge
service.settled -> ledger
`)
	require.NoError(t, err)
	byID := make(map[string]d2target.Shape)
	for _, s := range d.Shapes {
		byID[s.ID] = s
	}
	require.Len(t, d.Connections, 2)
	require.Equal(t, "service.charge", d.Connections[0].Dst)
	require.Equal(t, "service.settled", d.Connections[1].Src)
	require.Equal(t, byID["checkout"].Fill, byID["service"].Fill)
	require.Empty(t, byID["service"].PortMarker)

	square := byID["service.charge"]
	require.Equal(t, "square", square.PortMarker)
	require.Equal(t, d2target.ShapeRectangle, square.Type)
	require.Positive(t, square.Width)
	require.Equal(t, square.Width, square.Height)
	require.False(t, square.Bold)
	require.Equal(t, 15, square.FontSize)
	require.Equal(t, label.OutsideRightMiddle.String(), square.LabelPosition)

	tab := byID["service.settled"]
	require.Equal(t, "tab", tab.PortMarker)
	require.Equal(t, d2target.ShapeRectangle, tab.Type)
	require.Equal(t, "gold", tab.Fill)
	require.Greater(t, tab.Width, tab.LabelWidth)
	require.Equal(t, label.InsideMiddleCenter.String(), tab.LabelPosition)

	for _, id := range []string{"service.refund", "service.hidden"} {
		s := byID[id]
		require.Equal(t, "none", s.PortMarker)
		require.Equal(t, d2target.ShapeText, s.Type)
		require.Zero(t, s.Width)
		require.Zero(t, s.Height)
		require.Equal(t, "transparent", s.Fill)
	}
	require.Empty(t, byID["service.hidden"].Label)
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for _, caption := range []string{"charge", "refund", "settled"} {
		require.Equal(t, 1, bytes.Count(svg, []byte(">"+caption+"</text>")), caption)
	}
	data, err := d2raster.RenderPNG(ctx, d, nil)
	require.NoError(t, err)
	frame, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	// Only the square and tab use these two paints in the fixture. Verify
	// that their interiors survive the full scene build and PNG render.
	var magenta, gold int
	for y := 0; y < frame.Bounds().Dy(); y++ {
		for x := 0; x < frame.Bounds().Dx(); x++ {
			r, g, b, _ := frame.At(x, y).RGBA()
			switch (r>>8)<<16 | (g>>8)<<8 | b>>8 {
			case 0xff00ff:
				magenta++
			case 0xffd700:
				gold++
			}
		}
	}
	require.Greater(t, magenta, 30)
	require.Greater(t, gold, 100)

	for charset, marker := range map[d2ascii.Charset]string{d2ascii.Unicode: "□", d2ascii.ASCII: "o"} {
		grid, err := d2ascii.Render(ctx, d, &d2ascii.RenderOpts{Charset: charset})
		require.NoError(t, err)
		require.Contains(t, string(grid), marker+" charge")
		require.Contains(t, string(grid), "refund")
		require.NotContains(t, string(grid), marker+" refund")
		require.Contains(t, string(grid), "settled")
		require.NotContains(t, string(grid), "hidden")
	}
}

func TestPortCaptionTheme(t *testing.T) {
	t.Parallel()
	d, err := compile(context.Background(), `
vars.d2-config.theme: 303
leaf: {input.shape: port}
container: {
  child
  input.shape: port
  output: {shape: port; style.font-color: red}
}
`)
	require.NoError(t, err)
	byID := make(map[string]d2target.Shape)
	for _, s := range d.Shapes {
		byID[s.ID] = s
	}
	require.Equal(t, color.B6, byID["leaf"].Fill)
	require.Equal(t, color.N7, byID["leaf.input"].Color)
	require.Equal(t, color.N1, byID["container.input"].Color)
	require.Equal(t, "red", byID["container.output"].Color)
}

func TestPortASCIISharedEndpoint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := compile(ctx, `
direction: right
payments: {
  charge.shape: port
  paid: Settled {shape: port {side: right; icon: tab}; style.font-color: transparent}
  charge -> worker -> paid
}
web -> payments.charge
mobile -> payments.charge
payments.paid -> queue
`)
	require.NoError(t, err)
	for _, tc := range []struct {
		charset       d2ascii.Charset
		end, reversed string
	}{
		{d2ascii.ASCII, ">o", "<"},
		{d2ascii.Unicode, "▶□", "◀"},
	} {
		grid, err := d2ascii.Render(ctx, d, &d2ascii.RenderOpts{Charset: tc.charset})
		require.NoError(t, err)
		require.Contains(t, string(grid), tc.end)
		require.NotContains(t, string(grid), tc.reversed)
		require.NotContains(t, string(grid), "Settled")
		if tc.charset == d2ascii.Unicode {
			require.Contains(t, string(grid), "├─")
		}
	}
}

func TestPortASCIICaptionBounds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		side, marker string
	}{
		{"left", "tab"},
		{"top", "square"},
		{"right", "none"},
	} {
		const caption = "initial file listing with ids"
		d, err := compile(ctx, "db: Storage {input: "+caption+" {shape: port {side: "+tc.side+"; icon: "+tc.marker+"}}}")
		require.NoError(t, err)
		for _, charset := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
			grid, err := d2ascii.Render(ctx, d, &d2ascii.RenderOpts{Charset: charset})
			require.NoError(t, err)
			require.Contains(t, string(grid), "Storage")
			want := caption
			if tc.marker == "tab" {
				border := "│"
				if charset == d2ascii.ASCII {
					border = "|"
				}
				want = border + caption + border
			}
			require.Contains(t, string(grid), want, tc.side)
		}
	}
}

func TestPortMarkerNoneAndCodeLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := compile(ctx, `
direction: right
svc: {
  ghost: Ghost {
    shape: port {side: left; icon: none}
    style: {
      fill: "#ff0000"
      stroke: "#00ff00"
      stroke-width: 6
      shadow: true
      fill-pattern: dots
      font-color: "#123456"
    }
  }
  snippet: |go
    x := 1
  | {shape: port {side: right}}
}
a -> svc.ghost
svc.snippet -> b
`)
	require.NoError(t, err)
	byID := make(map[string]d2target.Shape)
	for _, s := range d.Shapes {
		byID[s.ID] = s
	}
	ghost := byID["svc.ghost"]
	require.Equal(t, "none", ghost.PortMarker)
	require.Equal(t, "transparent", ghost.Fill)
	require.Equal(t, "transparent", ghost.Stroke)
	require.Zero(t, ghost.StrokeWidth)
	require.False(t, ghost.Shadow)
	require.Empty(t, ghost.FillPattern)
	require.Equal(t, "#123456", ghost.Color)

	snippet := byID["svc.snippet"]
	require.Equal(t, "golang", snippet.Language)
	require.Equal(t, "square", snippet.PortMarker)
	// Room for six monospaced characters at 0.6em each.
	require.InDelta(t, 3.6*float64(snippet.FontSize), snippet.LabelWidth, 2)
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	// A port with a code label renders code without a separate framed code box
	// inside the 10x10 square socket.
	require.Contains(t, string(svg), "light-code")
	require.NotContains(t, string(svg), `class="shape" style="fill:`)
}
