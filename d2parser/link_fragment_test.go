package d2parser_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestLinkURLFragments(t *testing.T) {
	const link = "https://example.org/guide?q=1#install"
	for _, tc := range []struct {
		source, value, comment string
	}{
		{"guide.link: " + link, link, ""},
		{"guide.LINK: " + link + " # note", link, "note"},
		{"guide.link: HTTPS://example.org/#тест", "HTTPS://example.org/#тест", ""},
		{"guide.link: https://example.org/#", "https://example.org/#", ""},
		{"guide.link: https://example.org/#\r\n", "https://example.org/#", ""},
		{"guide.link: https://example.org/# # note", "https://example.org/#", "note"},
		{"guide.link: " + link + "# note", link, "note"},
		{"guide.link: https://example.org/ #note", "https://example.org/", "note"},
		{"guide.link: https://example.org/# note", "https://example.org/", "note"},
		{"guide.link: https://example.org/a\\;b#install", "https://example.org/a;b#install", ""},
		{"guide.link: https://example.org/# ; old note", "https://example.org/", "; old note"},
		{"guide.link: https://example.org/# } old note", "https://example.org/", "} old note"},
		{"vars.link: " + link, "https://example.org/guide?q=1", "install"},
		{"classes.link: " + link, "https://example.org/guide?q=1", "install"},
		{"layers.link: " + link, "https://example.org/guide?q=1", "install"},
		{"guide.link: https://example.org/guide\\#install", "https://example.org/guide#install", ""},
		{"guide.link: 'https://example.org/guide#install'", "https://example.org/guide#install", ""},
		{"guide.link: \"https://example.org/guide#install\"", "https://example.org/guide#install", ""},
		{"(a -> b)[0].link: " + link, link, ""},
		{"a -> b: " + link, "https://example.org/guide?q=1", "install"},
		{"guide.\"link\": " + link, "https://example.org/guide?q=1", "install"},
		{"guide.label: " + link, "https://example.org/guide?q=1", "install"},
		{"guide.link: layers.next#note", "layers.next", "note"},
		{"guide.link: https://#note", "https://", "note"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			source := tc.source
			for i := range 2 {
				m, err := d2parser.Parse("links.d2", strings.NewReader(source), nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := m.Nodes[0].MapKey.Value.ScalarBox().ScalarString(); got != tc.value {
					t.Fatalf("value = %q, want %q", got, tc.value)
				}
				if tc.comment == "" && len(m.Nodes) != 1 || tc.comment != "" && (len(m.Nodes) != 2 || m.Nodes[1].Comment == nil || m.Nodes[1].Comment.Value != tc.comment) {
					t.Fatalf("expected trailing comment %q, got %+v", tc.comment, m.Nodes)
				}
				formatted := d2format.Format(m)
				if i == 1 && formatted != source {
					t.Fatalf("formatter changed %q to %q on second pass", source, formatted)
				}
				source = formatted
			}
		})
	}
}

func TestFormatLinkURLAsOrdinaryValue(t *testing.T) {
	mk, err := d2parser.ParseMapKey("guide.link: https://example.org/#install")
	if err != nil {
		t.Fatal(err)
	}
	value := mk.Value.UnquotedString
	formatted := d2format.Format(value)
	got, err := d2parser.ParseValue(formatted)
	if err != nil || got.(d2ast.String).ScalarString() != value.ScalarString() {
		t.Fatalf("could not move %q into an ordinary value: %v", formatted, err)
	}
}

func TestLinkFragmentContext(t *testing.T) {
	for _, tc := range []struct {
		source, value string
		comment       bool
	}{
		{"guide: {link: https://example.org/guide#install}", "https://example.org/guide#install", false},
		{"a -> b: {link: https://example.org/guide#install}", "https://example.org/guide#install", false},
		{"vars: {link: https://example.org/guide#note\n}", "https://example.org/guide", true},
	} {
		m, err := d2parser.Parse("links.d2", strings.NewReader(tc.source), nil)
		if err != nil {
			t.Fatal(err)
		}
		nodes := m.Nodes[0].MapKey.Value.Map.Nodes
		if len(nodes) == 0 || nodes[0].MapKey.Value.UnquotedString.ScalarString() != tc.value || (len(nodes) == 2 && nodes[1].Comment != nil) != tc.comment {
			t.Errorf("unexpected nested value or comment in %q: %+v", tc.source, nodes)
		}
	}
}

func TestFormatEmptyFragmentBeforeMap(t *testing.T) {
	m, err := d2parser.ParseMapKey("x.link: https://example.org/#{x}")
	if err != nil {
		t.Fatal(err)
	}
	formatted := d2format.Format(m)
	second, err := d2parser.ParseMapKey(formatted)
	if err != nil || second.Value.Map == nil || second.Primary.ScalarString() != "https://example.org/#" || d2format.Format(second) != formatted {
		t.Fatalf("could not format an empty fragment before a map: %q, %v", formatted, err)
	}
}
