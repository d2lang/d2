package d2graph

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// titleCase must agree with golang.org/x/text on every rune, wherever it
// stands in a word. A new Unicode version in Go can add runes to wordSymbols.
func TestTitleCase(t *testing.T) {
	if cases.UnicodeVersion != unicode.Version {
		t.Skipf("golang.org/x/text has Unicode %s and Go %s", cases.UnicodeVersion, unicode.Version)
	}
	want := cases.Title(language.Und)
	check := func(s string) {
		t.Helper()
		if got, want := titleCase(s), want.String(s); got != want {
			t.Errorf("titleCase(%q) = %q, want %q", s, got, want)
		}
	}
	for _, s := range []string{
		"", "order service", "it's o'neil's API", "e.g. a.b..c", "ΟΔΟΣ ΟΔΟΣ'Σ", "İSTANBUL ﬁne ǆ ßa", "x\xffy \xe2\x82",
	} {
		check(s)
	}
	for r := rune(0); r <= unicode.MaxRune && !t.Failed(); r++ {
		if unicode.Is(unicode.Cn, r) {
			continue
		}
		c := string(r)
		check(c + "a " + "a" + c + "a" + c + "'a aΣ" + c + "a AΣ" + c)
	}
	runes := []rune("aBß'’.:-_^` 1Σσİ\u0301\u0345ʰªǅ中ไא\u200b\u200d🏻é")
	random := rand.New(rand.NewSource(1))
	for range 100_000 {
		var b strings.Builder
		for range 1 + random.Intn(12) {
			b.WriteRune(runes[random.Intn(len(runes))])
		}
		check(b.String())
		if t.Failed() {
			return
		}
	}
}
