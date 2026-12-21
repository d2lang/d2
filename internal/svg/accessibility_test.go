package svg

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestAccessibleMetadata(t *testing.T) {
	t.Parallel()

	t.Run("empty and whitespace emit nothing", func(t *testing.T) {
		for _, tc := range []struct{ title, desc string }{
			{"", ""},
			{"   \n\t ", ""},
			{"", " \r\n "},
			{"  ", "\t"},
		} {
			attrs, elements := AccessibleMetadata("d2-123", tc.title, tc.desc)
			if len(attrs) != 0 || elements != "" {
				t.Fatalf("AccessibleMetadata(%q, %q) = (%v, %q), want empty", tc.title, tc.desc, attrs, elements)
			}
		}
	})

	t.Run("title and description with prefixed IDs", func(t *testing.T) {
		attrs, elements := AccessibleMetadata("d2-42", "  Order Flow  ", "  Checkout sends orders to Postgres.  ")
		gotAttrs := RenderAttributes(attrs...)
		wantAttrs := ` role="img" aria-labelledby="d2-42-title" aria-describedby="d2-42-desc"`
		if gotAttrs != wantAttrs {
			t.Fatalf("attrs = %q, want %q", gotAttrs, wantAttrs)
		}
		wantElements := `<title id="d2-42-title">Order Flow</title><desc id="d2-42-desc">Checkout sends orders to Postgres.</desc>`
		if elements != wantElements {
			t.Fatalf("elements = %q, want %q", elements, wantElements)
		}
	})

	t.Run("title only", func(t *testing.T) {
		attrs, elements := AccessibleMetadata("d2-42", "Order Flow", "")
		if got, want := RenderAttributes(attrs...), ` role="img" aria-labelledby="d2-42-title" aria-description=""`; got != want {
			t.Fatalf("attrs = %q, want %q", got, want)
		}
		if want := `<title id="d2-42-title">Order Flow</title>`; elements != want {
			t.Fatalf("elements = %q, want %q", elements, want)
		}
	})

	t.Run("description only", func(t *testing.T) {
		attrs, elements := AccessibleMetadata("d2-42", "", "A short description.")
		if got, want := RenderAttributes(attrs...), ` role="img" aria-labelledby="d2-42-desc" aria-description=""`; got != want {
			t.Fatalf("attrs = %q, want %q", got, want)
		}
		if want := `<desc id="d2-42-desc">A short description.</desc>`; elements != want {
			t.Fatalf("elements = %q, want %q", elements, want)
		}
	})

	t.Run("empty prefix never emits bare title or desc IDs", func(t *testing.T) {
		attrs, elements := AccessibleMetadata("", "Title", "Desc")
		if got, want := RenderAttributes(attrs...), ` role="img" aria-labelledby="d2-title" aria-describedby="d2-desc"`; got != want {
			t.Fatalf("attrs = %q, want %q", got, want)
		}
		if strings.Contains(elements, `id="title"`) || strings.Contains(elements, `id="desc"`) {
			t.Fatalf("emitted bare IDs: %s", elements)
		}
	})

	t.Run("escapes XML markup and unsafe prefix", func(t *testing.T) {
		attrs, elements := AccessibleMetadata(`bad id"<>`, `<script>a & "b"</script>`, `viewBox="0 0 1 1" & 'c'`)
		doc := `<svg xmlns="http://www.w3.org/2000/svg"` + RenderAttributes(attrs...) + `>` + elements + `</svg>`
		var parsed struct {
			Role        string `xml:"role,attr"`
			LabelledBy  string `xml:"aria-labelledby,attr"`
			DescribedBy string `xml:"aria-describedby,attr"`
			Title       struct {
				ID   string `xml:"id,attr"`
				Text string `xml:",chardata"`
			} `xml:"title"`
			Desc struct {
				ID   string `xml:"id,attr"`
				Text string `xml:",chardata"`
			} `xml:"desc"`
		}
		if err := xml.Unmarshal([]byte(doc), &parsed); err != nil {
			t.Fatalf("xml.Unmarshal failed: %v\n%s", err, doc)
		}
		if parsed.Role != "img" {
			t.Fatalf("role = %q, want img", parsed.Role)
		}
		if want := parsed.Title.ID; want == "" || parsed.LabelledBy != want {
			t.Fatalf("aria-labelledby = %q, want %q", parsed.LabelledBy, want)
		}
		if want := parsed.Desc.ID; want == "" || parsed.DescribedBy != want {
			t.Fatalf("aria-describedby = %q, want %q", parsed.DescribedBy, want)
		}
		if parsed.Title.Text != `<script>a & "b"</script>` {
			t.Fatalf("title text = %q", parsed.Title.Text)
		}
		if parsed.Desc.Text != `viewBox="0 0 1 1" & 'c'` {
			t.Fatalf("desc text = %q", parsed.Desc.Text)
		}
	})
}
