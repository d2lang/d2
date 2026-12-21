package svgpaint

import (
	"bytes"
	"strings"
	"testing"
)

func TestGradients(t *testing.T) {
	base := "grad-" + strings.Repeat("a", 40)
	derived := "grad-" + strings.Repeat("b", 40)
	defs := `<defs><linearGradient id="` + base + `"><stop stop-color="red"/></linearGradient></defs>` +
		`<defs><linearGradient href="#` + base + `" id="` + derived + `" xlink:href="#` + base + `"/></defs>`
	literal := `<text>url(#` + base + `)</text><title>#` + derived + `</title>` +
		`<text><![CDATA[<use href="#` + base + `"/>]]></text>` +
		`<a href="https://example.org/#` + base + `" data-ref="url(#` + base + `)"/>`
	body := `<path fill="url(&#39;#` + base + `&#39;)" stroke="url(#` + derived + `)"/>`
	source := []byte(`<g>` + literal + body + defs + `</g>`)
	render := func(hash string) string {
		return string(bytes.Join(Scope(hash, source, source), nil))
	}
	got := render("d2-123")
	if !bytes.Equal(source, []byte(`<g>`+literal+body+defs+`</g>`)) || got != render("d2-123") || got == render("d2-234") {
		t.Fatal("expected deterministic, non-destructive instance names")
	}
	if strings.Count(got, literal) != 2 || strings.Count(got, "<linearGradient ") != 2 || strings.Contains(got, "<defs></defs>") {
		t.Fatalf("literal text or shared definitions changed: %s", got)
	}
	ids := strings.Split(got, ` id="`)
	if len(ids) != 3 {
		t.Fatalf("expected two definitions: %s", got)
	}
	first, _, _ := strings.Cut(ids[1], `"`)
	second, _, _ := strings.Cut(ids[2], `"`)
	if first == second || len(first) >= len(base) || len(second) >= len(derived) ||
		strings.Count(got, `href="#`+first+`"`) != 2 ||
		strings.Count(got, `fill="url(&#39;#`+first+`&#39;)" stroke="url(#`+second+`)"`) != 2 {
		t.Fatalf("gradient references did not follow their definitions: %s", got)
	}
}

func TestDifferentPaintStaysWithItsBoard(t *testing.T) {
	const hash = "d2-4"
	id := "grad-" + strings.Repeat("a", 40)
	other := "grad-" + strings.Repeat("b", 40)
	frame := func(fill string) []byte {
		return []byte(`<g class="d2-4"><defs><linearGradient id="` + id + `"><stop stop-color="` + fill + `"/></linearGradient></defs>` +
			`<defs><linearGradient id="` + other + `" href="#` + id + `"/></defs><rect fill="url(#` + other + `)"/>` +
			`<g fill="` + fill + `"><marker id="mk-d2-4-1"><path/></marker></g><path marker-end="url(#mk-d2-4-1)"/></g>`)
	}
	out := Scope(hash, frame("red"), frame("blue"))
	seen := map[string]bool{}
	for _, part := range out {
		s := string(part)
		ids := strings.Split(s, ` id="`)
		if len(ids) != 4 {
			t.Fatalf("merged two different paints: %s", s)
		}
		for _, v := range ids[1:] {
			key, _, _ := strings.Cut(v, `"`)
			if seen[key] || strings.Count(s, "#"+key) != 1 {
				t.Errorf("incorrect local binding %q in %s", key, s)
			}
			seen[key] = true
		}
	}
}

func TestKeepNonD2Fragments(t *testing.T) {
	const hash = "d2-4"
	custom := []byte(`<g><mask id="mine"/><a href="#mine"><path mask="url(#mine)"/></a><style>#mine{fill:red}</style></g>`)
	broken := []byte(`<g class="d2-4">`)
	frame := []byte(`<defs><radialGradient id="grad-` + strings.Repeat("0", 40) + `"/></defs>`)
	for _, parts := range [][][]byte{{custom, custom}, {frame, broken}} {
		got := Scope(hash, parts...)
		if !bytes.Equal(bytes.Join(got, nil), bytes.Join(parts, nil)) {
			t.Fatal("modified an unrelated or incomplete SVG fragment")
		}
	}
}

func TestReservedAndRepeatedIDs(t *testing.T) {
	const hash = "d2-4"
	id := "grad-" + strings.Repeat("a", 40)
	draw := func(color string) string {
		return `<linearGradient id="` + id + `"><stop stop-color="` + color + `"/></linearGradient>`
	}
	rect := `<rect fill="url(#` + id + `)"/>`
	out := Scope(hash,
		[]byte(`<path id = 'd2p4-0_'/><mask id="d2-custom"/>`+draw("red")+draw("blue")+rect),
		[]byte(`<mask id="d2-custom"/>`+rect+draw("green")+draw("yellow")))
	for i, want := range []string{"d2p4-1_", "d2p4-3_"} {
		if !bytes.Contains(out[i], []byte(`fill="url(#`+want+`)"`)) || !bytes.Contains(out[i], []byte(`<mask id="d2-custom"/>`)) {
			t.Fatalf("board %d lost its first definition or an unrelated ID: %s", i, out[i])
		}
	}
}
