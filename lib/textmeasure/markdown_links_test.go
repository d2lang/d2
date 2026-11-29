package textmeasure

import (
	"encoding/xml"
	"reflect"
	"strings"
	"testing"
)

func TestEmphasizeMarkdownLinks(t *testing.T) {
	t.Parallel()

	targets := map[string]bool{
		"api":           true,
		"db":            true,
		"db.r2":         true,
		"load balancer": true,
	}

	cases := []struct {
		name            string
		input           string
		wantChanged     bool
		wantMatches     []string
		wantMarkdown    string // optional exact Markdown check when non-empty
		wantHTMLContain []string
		wantHTMLAbsent  []string
	}{
		{
			name:            "plain links and external url",
			input:           "The [API](api) reads [a replica](db.r2). See [docs](https://d2lang.com).",
			wantChanged:     true,
			wantMatches:     []string{"api", "db.r2"},
			wantMarkdown:    "The **API** reads **a replica**. See [docs](https://d2lang.com).",
			wantHTMLContain: []string{"<strong>API</strong>", "<strong>a replica</strong>", `<a href="https://d2lang.com">docs</a>`},
			wantHTMLAbsent:  []string{`href="api"`, `href="db.r2"`},
		},
		{
			name:            "angle bracket destination",
			input:           "Traffic enters at [the balancer](<load balancer>).",
			wantChanged:     true,
			wantMatches:     []string{"load balancer"},
			wantMarkdown:    "Traffic enters at **the balancer**.",
			wantHTMLContain: []string{"<strong>the balancer</strong>"},
			wantHTMLAbsent:  []string{"<a "},
		},
		{
			name:            "single and multi backtick code spans untouched",
			input:           "Write `[api](api)` or ``[db](db)`` or ``` `[api](api)` ```.",
			wantChanged:     false,
			wantHTMLContain: []string{"<code>[api](api)</code>", "<code>[db](db)</code>", "<code>`[api](api)`</code>"},
			wantHTMLAbsent:  []string{"<strong>", "<a "},
		},
		{
			name:            "fenced backtick and tilde code blocks untouched",
			input:           "```d2\n[api](api)\n```\n\n~~~\n[db](db)\n~~~",
			wantChanged:     false,
			wantHTMLContain: []string{"[api](api)", "[db](db)"},
			wantHTMLAbsent:  []string{"<strong>", "<a "},
		},
		{
			name:            "indented code block untouched",
			input:           "    [api](api)\n",
			wantChanged:     false,
			wantHTMLContain: []string{"<pre><code>[api](api)"},
			wantHTMLAbsent:  []string{"<strong>", "<a "},
		},
		{
			name:            "image syntax and nested link in image alt untouched",
			input:           "![diagram](api) and ![see [db](db)](https://example.com/img.png)",
			wantChanged:     false,
			wantHTMLContain: []string{`<img src="api" alt="diagram"`, `<img src="https://example.com/img.png"`},
			wantHTMLAbsent:  []string{"<strong>", "<a "},
		},
		{
			name:            "escaped brackets untouched",
			input:           `Literal \[api](api) and [escaped\]](missing).`,
			wantChanged:     false,
			wantHTMLContain: []string{"[api](api)", `<a href="missing">escaped]</a>`},
			wantHTMLAbsent:  []string{"<strong>"},
		},
		{
			name:            "escaped backslash before real link still resolves",
			input:           `Path \\[api](api).`,
			wantChanged:     true,
			wantMatches:     []string{"api"},
			wantHTMLContain: []string{`\<strong>api</strong>.`},
			wantHTMLAbsent:  []string{"<a ", "**"},
		},
		{
			name:            "already bold link text",
			input:           "Check [**api**](api) and [__db__](db).",
			wantChanged:     true,
			wantMatches:     []string{"api", "db"},
			wantMarkdown:    "Check **api** and __db__.",
			wantHTMLContain: []string{"<strong>api</strong>", "<strong>db</strong>"},
			wantHTMLAbsent:  []string{"****", "<a "},
		},
		{
			name:            "inline code inside link label",
			input:           "Call [`api`](api) and [`api`](api)s.",
			wantChanged:     true,
			wantMatches:     []string{"api", "api"},
			wantHTMLContain: []string{"<strong><code>api</code></strong> and <strong><code>api</code></strong>s."},
			wantHTMLAbsent:  []string{"**", "<a "},
		},
		{
			name:            "mixed bold and plain text inside link label avoids rule of three",
			input:           "See [**api** server](api), [**api**s](api), [a**b**](api), and [*italic*](db).",
			wantChanged:     true,
			wantMatches:     []string{"api", "api", "api", "db"},
			wantHTMLContain: []string{"<strong><strong>api</strong> server</strong>", "<strong><strong>api</strong>s</strong>", "<strong>a<strong>b</strong></strong>", "<strong><em>italic</em></strong>"},
			wantHTMLAbsent:  []string{"*", "<a "},
		},
		{
			name:            "adjacent cues without space",
			input:           "[api](api)[db](db)[api](api)",
			wantChanged:     true,
			wantMatches:     []string{"api", "db", "api"},
			wantHTMLContain: []string{"<strong>api</strong><strong>db</strong><strong>api</strong>"},
			wantHTMLAbsent:  []string{"*", "<a "},
		},
		{
			name:            "link inside surrounding emphasis",
			input:           "*see [api](api)* and **foo[db](db)bar** and **[api](api)**",
			wantChanged:     true,
			wantMatches:     []string{"api", "db", "api"},
			wantHTMLContain: []string{"<em>see <strong>api</strong></em>", "<strong>foo<strong>db</strong>bar</strong>", "<strong><strong>api</strong></strong>"},
			wantHTMLAbsent:  []string{"*", "<a "},
		},
		{
			name:            "leading and trailing whitespace and trailing backslash in label",
			input:           `See [ API ](api) and [foo\ ](db).`,
			wantChanged:     true,
			wantMatches:     []string{"api", "db"},
			wantHTMLContain: []string{"<strong>API</strong>", `<strong>foo\ </strong>.`},
			wantHTMLAbsent:  []string{"*", "<a "},
		},
		{
			name:            "multiline link and blockquote continuation",
			input:           "> See [the\n> API](api) and [\n> db](db).",
			wantChanged:     true,
			wantMatches:     []string{"api", "db"},
			wantHTMLContain: []string{"<blockquote>", "<strong>the\nAPI</strong>", "<strong>db</strong>"},
			wantHTMLAbsent:  []string{"*", "<a "},
		},
		{
			name:            "table cell and reference link",
			input:           "| Node |\n| - |\n| [API][a] |\n\n[a]: api\n",
			wantChanged:     true,
			wantMatches:     []string{"api"},
			wantHTMLContain: []string{"<td><strong>API</strong></td>"},
			wantHTMLAbsent:  []string{"<a ", "*"},
		},
		{
			name:           "empty label link is ignored",
			input:          "Empty [](api) and [   ](db).",
			wantChanged:    false,
			wantHTMLAbsent: []string{"<strong>", "*"},
		},
		{
			name:            "link with title targeting board object",
			input:           `See [the API](api "gateway") and [docs](https://d2lang.com "D2").`,
			wantChanged:     true,
			wantMatches:     []string{"api"},
			wantMarkdown:    `See **the API** and [docs](https://d2lang.com "D2").`,
			wantHTMLContain: []string{"<strong>the API</strong>", `<a href="https://d2lang.com" title="D2">docs</a>`},
			wantHTMLAbsent:  []string{`href="api"`},
		},
		{
			name:            "mixed real cue code span image escaped bracket and external url",
			input:           "The [API](api) ignores `[api](api)`, ![img](api), and \\[api](api); see [docs](https://example.com).",
			wantChanged:     true,
			wantMatches:     []string{"api"},
			wantHTMLContain: []string{"<strong>API</strong>", "<code>[api](api)</code>", `<img src="api" alt="img"`, "[api](api)", `<a href="https://example.com">docs</a>`},
			wantHTMLAbsent:  []string{`href="api"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var matched []string
			got, changed := EmphasizeMarkdownLinks(tc.input, func(dest string) bool {
				if targets[dest] {
					matched = append(matched, dest)
					return true
				}
				return false
			})
			if changed != tc.wantChanged {
				t.Fatalf("changed = %v, want %v (got %q)", changed, tc.wantChanged, got)
			}
			if !reflect.DeepEqual(matched, tc.wantMatches) {
				t.Fatalf("matched = %v, want %v", matched, tc.wantMatches)
			}
			if tc.wantMarkdown != "" && got != tc.wantMarkdown {
				t.Fatalf("markdown = %q, want %q", got, tc.wantMarkdown)
			}
			if !tc.wantChanged && got != tc.input {
				t.Fatalf("unchanged input was altered: got %q, want %q", got, tc.input)
			}

			rendered, err := RenderMarkdown(got)
			if err != nil {
				t.Fatalf("RenderMarkdown(%q) error = %v", got, err)
			}
			var parsed any
			if err := xml.Unmarshal([]byte("<div>"+rendered+"</div>"), &parsed); err != nil {
				t.Fatalf("rendered HTML is not valid XML: %v\nmarkdown: %q\nhtml: %s", err, got, rendered)
			}
			for _, want := range tc.wantHTMLContain {
				if !strings.Contains(rendered, want) {
					t.Errorf("rendered HTML missing %q\nmarkdown: %q\nhtml: %s", want, got, rendered)
				}
			}
			for _, absent := range tc.wantHTMLAbsent {
				if strings.Contains(rendered, absent) {
					t.Errorf("rendered HTML unexpectedly contains %q\nmarkdown: %q\nhtml: %s", absent, got, rendered)
				}
			}
		})
	}
}
