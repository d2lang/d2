package d2fonts

import (
	"encoding/base64"
	"strings"

	"github.com/d2lang/d2/internal/syncmap"
)

func registerBundledFonts(readTTF func(filename, woff string) ([]byte, error)) {
	fontFaces = syncmap.New[Font, []byte]()
	fontEncodings = syncmap.New[Font, string]()

	for _, face := range []struct {
		filename string
		family   FontFamily
		style    FontStyle
		woff     string
	}{
		{"SourceSansPro-Regular.ttf", SourceSansPro, FONT_STYLE_REGULAR, ""},
		{"SourceSansPro-Bold.ttf", SourceSansPro, FONT_STYLE_BOLD, ""},
		{"SourceSansPro-Semibold.ttf", SourceSansPro, FONT_STYLE_SEMIBOLD, sourceSansProSemiboldBase64},
		{"SourceSansPro-Italic.ttf", SourceSansPro, FONT_STYLE_ITALIC, ""},
		{"SourceCodePro-Regular.ttf", SourceCodePro, FONT_STYLE_REGULAR, ""},
		{"SourceCodePro-Bold.ttf", SourceCodePro, FONT_STYLE_BOLD, sourceCodeProBoldBase64},
		{"SourceCodePro-Semibold.ttf", SourceCodePro, FONT_STYLE_SEMIBOLD, sourceCodeProSemiboldBase64},
		{"SourceCodePro-Italic.ttf", SourceCodePro, FONT_STYLE_ITALIC, sourceCodeProItalicBase64},
		{"FuzzyBubbles-Regular.ttf", HandDrawn, FONT_STYLE_REGULAR, ""},
		{"FuzzyBubbles-Bold.ttf", HandDrawn, FONT_STYLE_BOLD, ""},
	} {
		uri := strings.TrimSuffix(face.woff, "\n")
		ttf, err := readTTF(face.filename, uri)
		if err != nil {
			panic(err)
		}
		if uri == "" {
			// Encode directly into the data URL to avoid another full-font allocation.
			var encoded strings.Builder
			encoded.Grow(len(woffDataPrefix) + base64.StdEncoding.EncodedLen(len(ttf)))
			encoded.WriteString(woffDataPrefix)
			encoder := base64.NewEncoder(base64.StdEncoding, &encoded)
			_, _ = encoder.Write(ttf)
			_ = encoder.Close()
			uri = encoded.String()
		}
		font := Font{Family: face.family, Style: face.style}
		fontFaces.Set(font, ttf)
		fontEncodings.Set(font, uri)
	}

	// HandDrawn uses its regular and bold faces for italic and semibold.
	for _, pair := range []struct{ alias, source FontStyle }{
		{FONT_STYLE_ITALIC, FONT_STYLE_REGULAR},
		{FONT_STYLE_SEMIBOLD, FONT_STYLE_BOLD},
	} {
		alias := Font{Family: HandDrawn, Style: pair.alias}
		source := Font{Family: HandDrawn, Style: pair.source}
		fontFaces.Set(alias, fontFaces.Get(source))
		fontEncodings.Set(alias, fontEncodings.Get(source))
	}
	registerAppendixFaces()
	if err := registerBundledfontFaces(); err != nil {
		panic(err)
	}
}
