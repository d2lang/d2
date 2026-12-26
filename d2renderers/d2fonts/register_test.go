package d2fonts

import (
	"bytes"
	"testing"
)

func TestReplacingFontFamily(t *testing.T) {
	const family FontFamily = "replacement-test"
	count := len(FontFamilies)
	t.Cleanup(func() {
		FontFamilies = FontFamilies[:count]
		for _, style := range FontStyles {
			f := Font{Family: family, Style: style}
			fontFaces.Delete(f)
			fontEncodings.Delete(f)
		}
	})
	regular := Font{Family: family, Style: FONT_STYLE_REGULAR}
	first := fontFaces.Get(Font{Family: SourceCodePro, Style: FONT_STYLE_REGULAR})
	second := fontFaces.Get(Font{Family: SourceSansPro, Style: FONT_STYLE_REGULAR})
	if _, err := AddFontFamily(string(family), first, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	initial := fontEncodings.Get(regular)
	if _, err := AddFontFamily(string(family), second, []byte("invalid font"), nil, nil); err == nil {
		t.Fatal("registered invalid italic font")
	}
	if !bytes.Equal(fontFaces.Get(regular), first) || fontEncodings.Get(regular) != initial {
		t.Fatal("failed registration partially replaced regular font")
	}
	if _, err := AddFontFamily(string(family), nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(FontFamilies) != count+1 || !bytes.Equal(fontFaces.Get(regular), second) {
		t.Fatal("replacing the family must reuse its entry and restore the bundled fallback")
	}
}

func TestFontSizeDoesNotSelectFace(t *testing.T) {
	const family FontFamily = "sized-test"
	regular, sized := family.Font(0, FONT_STYLE_REGULAR), family.Font(FONT_SIZE_M, FONT_STYLE_REGULAR)
	t.Cleanup(func() {
		fontFaces.Delete(regular)
		fontEncodings.Delete(regular)
	})
	ttf, _ := LookupFace(SourceSansPro.Font(FONT_SIZE_M, FONT_STYLE_REGULAR))
	if len(ttf) == 0 {
		t.Fatal("bundled face not found at a text size")
	}
	if err := AddFontStyle(sized, sized.Style, ttf); err != nil {
		t.Fatal(err)
	}
	check := func(uri string) {
		t.Helper()
		for _, f := range []Font{regular, sized} {
			if face, ok := LookupFace(f); !ok || !bytes.Equal(face, ttf) {
				t.Errorf("face not found at size %d", f.Size)
			}
			if got, ok := LookupEncoding(f); !ok || got != uri || f.GetEncodedFull() != uri {
				t.Errorf("encoding not found at size %d", f.Size)
			}
			if f.GetEncodedSubset("a") == "" {
				t.Errorf("no subset at size %d", f.Size)
			}
		}
	}
	check(fontEncodings.Get(regular))
	SetFontEncoding(sized, "https://example.com/font.woff")
	check("https://example.com/font.woff")
}
