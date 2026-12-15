package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceStandaloneText(t *testing.T) {
	t.Parallel()
	const messages = `shape: sequence-diagram
App -> API: Refund
API -> App: Accepted
`
	for _, tc := range []struct {
		text        string
		top, bottom []string
	}{
		{`title: Refunds {shape: text; near: top-center}
foot: No retry {shape: text; near: bottom-center}`, []string{"Refunds"}, []string{"No retry"}},
		{`a: Left {shape: text; near: top-left}
b: "Résumé\n退款" {shape: text; near: top-center}
c: Right {shape: text; near: top-right}
d: Start {shape: text; near: bottom-left}
e: "世界\nDone" {shape: text; near: bottom-center}
f: End {shape: text; near: bottom-right}`, []string{"Left", "Résumé", "退款", "Right"}, []string{"Start", "世界", "Done", "End"}},
		{`title: "支付记录及退款记录汇总信息\nReceived\nPublic\nDone" {shape: text; near: top-center; style.font-size: 8}
foot: "确认这是不可逆转的操作\n退款" {shape: text; near: bottom-center; style.font-size: 8}`, []string{"支付记录及退款记录汇总信息", "Received", "Public", "Done"}, []string{"确认这是不可逆转的操作", "退款"}},
		{`title: |md
  **Refunds** for [buyers](https://example.org)
| {shape: text; near: top-center}
foot: |md
  *Pause* before retry
| {shape: text; near: bottom-center}`, []string{"Refunds for buyers"}, []string{"Pause before retry"}},
		{`hidden: Secret {shape: text; near: top-center; style.opacity: 0}
foot: Silent {shape: text; near: bottom-center; style.font-color: transparent}`, nil, nil},
	} {
		board := compileSequence(t, messages+tc.text)
		for _, charset := range []d2ascii.Charset{d2ascii.ASCII, d2ascii.Unicode} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: charset})
			require.NoError(t, err)
			got := string(out)
			require.NotContains(t, got, "Secret")
			require.NotContains(t, got, "Silent")
			require.NotContains(t, got, "https://example.org")
			top, body, ok := strings.Cut(got, "App")
			require.True(t, ok, got)
			body, bottom, ok := strings.Cut(body, "2. Accepted")
			require.True(t, ok, got)
			require.Contains(t, body, "API")
			require.Contains(t, body, "1. Refund")
			for _, label := range tc.top {
				require.Equal(t, 1, strings.Count(top, label), got)
			}
			for _, label := range tc.bottom {
				require.Equal(t, 1, strings.Count(bottom, label), got)
			}
			if charset == d2ascii.ASCII {
				require.Equal(t, 8, strings.Count(got, "+"), got)
			} else {
				require.Equal(t, 2, strings.Count(got, "┌"), got)
			}
		}
	}
}
