package d2lib

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceInvisiblePageHitArea(t *testing.T) {
	d, _, _ := sequenceAtWidth(t, `shape: sequence-diagram
User -> API: Submit
API.hold: Manual review {
  shape: page
  style.opacity: 0
  tooltip: Check audit log
  link: https://example.org/audit
}
API -> User: Receipt {link: https://example.org/receipt}`, CompileOptions{})
	var page *d2target.Shape
	for i := range d.Shapes {
		if d.Shapes[i].SequenceRole == "note" {
			page = &d.Shapes[i]
		}
	}
	require.NotNil(t, page)
	require.Equal(t, "https://example.org/audit", page.Link)
	start, end := d.BoundingBox()
	// Reuse the target as a player would when a page fades in or out.
	for _, opacity := range []float64{0, .4, 1, 0} {
		page.Opacity = opacity
		svg, err := d2svg.Render(d, nil)
		require.NoError(t, err)
		require.Contains(t, string(svg), "https://example.org/receipt")
		for _, value := range []string{page.Link, page.Tooltip, page.Label} {
			require.Equal(t, opacity != 0, strings.Contains(string(svg), value), value)
		}
		tl, br := d.BoundingBox()
		require.Equal(t, start, tl)
		require.Equal(t, end, br)
	}
}

func TestSequenceLinkedCaptionColor(t *testing.T) {
	theme := int64(200)
	d, _, _ := sequenceAtWidth(t, `shape: sequence-diagram
User -> API: Request
User -- API: Wait {link: https://example.org/wait}
API -> User: Download {link: https://example.org/report}
API -> User: Reply {link: https://example.org/reply; style.stroke-dash: 4}
API -> User: Custom {link: https://example.org/custom; style.font-color: "#ffecb8"}`, CompileOptions{ThemeID: &theme})
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for name, fill := range map[string]string{"Wait": "#BAC2DE", "Reply": "#BAC2DE", "Download": "#CDD6F4", "Custom": "#ffecb8"} {
		prefix, _, found := strings.Cut(string(svg), ">"+name+"</text>")
		require.True(t, found, name)
		tag := prefix[strings.LastIndex(prefix, "<text "):]
		require.Contains(t, tag, "text-underline")
		require.Contains(t, tag, `fill="`+fill+`"`)
		require.NotContains(t, tag, "text-link")
	}
}

func TestSequenceInvisibleLinks(t *testing.T) {
	for _, item := range []string{
		"API -> Client: Pending",
		"Client -- API: Pending",
		"API.hold: Pending {shape: diamond}",
		"API.hold: Pending {shape: page}",
		"API -> Client: |md **Pending** |",
	} {
		for _, opacity := range []string{"0", "0.4"} {
			props := "style.opacity: " + opacity + "; link: https://example.org/audit; tooltip: See audit"
			m := item + " {" + props + "}"
			if strings.HasSuffix(item, "}") {
				m = strings.TrimSuffix(item, "}") + "; " + props + "}"
			}
			d, _, _ := sequenceAtWidth(t, "shape: sequence-diagram\nClient -> API: Submit\n"+m+"\nAPI -> Client: Receipt {link: https://example.org/receipt}", CompileOptions{})
			svg, err := d2svg.Render(d, nil)
			require.NoError(t, err)
			require.Contains(t, string(svg), "https://example.org/receipt")
			require.Equal(t, opacity != "0", strings.Contains(string(svg), "example.org/audit"), m)
		}
	}
}

func TestSequenceClickableLinkBadges(t *testing.T) {
	d, _, _ := sequenceAtWidth(t, `shape: sequence-diagram
Client
API: Billing {link: https://example.org/api}
order: Order {shape: edge-group
  link: https://example.org/order
  Client -> API: Submit
  API.help: How to pay {shape: page; link: https://example.org/help}
  API -> Client: Due
}
API.clock: Due {shape: circle; link: https://example.org/clock}
API -> Client: Receipt`, CompileOptions{})
	out, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for _, name := range []string{"api", "order", "help", "clock"} {
		href := `href="https://example.org/` + name + `"`
		// The shape is the keyboard stop. The badge has a separate
		// pointer target in the same foreground layer as the other icons.
		require.Equal(t, 1, strings.Count(string(out), href+` tabindex="-1" aria-hidden="true"><g transform=`), name)
		require.Contains(t, string(out), href+`>`, name)
	}
}

func TestSequenceUncaptionedSVGLinks(t *testing.T) {
	d, _, _ := sequenceAtWidth(t, `shape: sequence-diagram
shape.numbered: false
Shop -> Bank: Pay
Shop -- Bank: "" {icon.shape: diamond; link: https://example.org/status}
Bank -> Shop: "" {link: https://example.org/receipt}`, CompileOptions{})
	out, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for _, name := range []string{"status", "receipt"} {
		require.Equal(t, 1, strings.Count(string(out), `<a href="https://example.org/`+name+`"`))
	}
}
