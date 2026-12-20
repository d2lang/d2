package textmeasure

import (
	"strings"
	"testing"
	"unicode"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/d2lang/d2/d2renderers/d2fonts"
)

func TestMeasureGlyphsOutsideDefaultAtlas(t *testing.T) {
	for _, custom := range []bool{false, true} {
		name := "bundled"
		if custom {
			name = "custom"
		}
		t.Run(name, func(t *testing.T) {
			ruler, err := NewRuler()
			if err != nil {
				t.Fatal(err)
			}
			spec := d2fonts.SourceSansPro.Font(16, d2fonts.FONT_STYLE_REGULAR)
			key := spec
			key.Size = SIZELESS_FONT_SIZE
			if custom {
				f, err := parseFont(goregular.TTF)
				if err != nil {
					t.Fatal(err)
				}
				ruler.ttfs[key] = f
			}
			font := ruler.ttfs[key]
			// Use an independently packed atlas as the reference, including kerning,
			// outward-rounded ink bounds and per-line widths.
			reference, err := NewRuler()
			if err != nil {
				t.Fatal(err)
			}
			reference.ttfs[key] = font
			for _, size := range []int{13, 16, 32} {
				spec.Size = size
				reference.addFontSize(spec)
				corpus := "аҐєіїКиївСервісʼ’ΔΑθήνα–“”"
				reference.atlases[spec] = newAtlas(font.newFace(float64(size)), defaultRunes, []rune(corpus))
				labels := []string{strings.Repeat("а", 10), "Київ", "Ґєії", "Сервіс", "A’B – “Δ”", "Αθήνα", "aaaаaaa\nКиїв"}
				// The bundled face contains the Ukrainian apostrophe. Go Regular does not.
				if !custom {
					labels = append(labels, strings.Repeat("ʼ", 10))
				}
				for _, s := range labels {
					w, h := ruler.Measure(spec, s)
					wantW, wantH := reference.Measure(spec, s)
					if w != wantW || h != wantH {
						t.Errorf("%q at %d measured %dx%d, explicitly packed glyphs give %dx%d", s, size, w, h, wantW, wantH)
					}
				}
				c, _ := ruler.Measure(spec, strings.Repeat("а", 10))
				replacement, _ := ruler.Measure(spec, strings.Repeat(string(unicode.ReplacementChar), 10))
				if c == replacement {
					t.Errorf("Cyrillic a measured as replacement at size %d", size)
				}
				missing, _ := ruler.MeasurePrecise(spec, string('\U0010FFFF'))
				fallback, _ := ruler.MeasurePrecise(spec, string(unicode.ReplacementChar))
				if missing != fallback {
					t.Errorf("unsupported code point measured %v, want replacement width %v", missing, fallback)
				}
			}
		})
	}
}

func TestAdditionalGlyphsStayLocalToRuler(t *testing.T) {
	a, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	spec := d2fonts.SourceSansPro.Font(17, d2fonts.FONT_STYLE_REGULAR)
	a.addFontSize(spec)
	b.addFontSize(spec)
	a.Measure(spec, "абв")
	if _, ok := b.atlases[spec].mapping['а']; ok {
		t.Fatal("added Cyrillic to shared atlas")
	}
	if !a.atlases[spec].contains('а') || b.atlases[spec].contains('а') {
		t.Fatal("additional glyphs must be local to the measuring ruler")
	}
}

func TestLabelMeasurementsDoNotChangeMarkdown(t *testing.T) {
	r, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	spec := d2fonts.SourceSansPro.Font(MarkdownFontSize, d2fonts.FONT_STYLE_REGULAR)
	const text = "Cloud — Київ"
	w, h, err := MeasureMarkdown(text, r, nil, nil, MarkdownFontSize)
	if err != nil {
		t.Fatal(err)
	}
	beforeW, beforeH := r.Measure(spec, text)
	gotW, gotH, err := MeasureMarkdown(text, r, nil, nil, MarkdownFontSize)
	if err != nil {
		t.Fatal(err)
	}
	if gotW != w || gotH != h {
		t.Fatalf("Markdown changed from %d×%d to %d×%d after measuring an ordinary label", w, h, gotW, gotH)
	}
	if x, y := r.Measure(spec, text); x != beforeW || y != beforeH {
		t.Fatalf("label changed after Markdown measurement")
	}
}
