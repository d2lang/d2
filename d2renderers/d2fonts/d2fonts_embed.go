package d2fonts

import (
	"encoding/base64"
	"strings"

	"github.com/d2lang/d2/internal/syncmap"
)

func registerBundledFonts(readTTF func(filename string, woff []byte) ([]byte, error)) {
	fontFaces = syncmap.New[Font, []byte]()
	fontEncodings = syncmap.New[Font, string]()

	for _, face := range []struct {
		filename string
		family   FontFamily
		style    FontStyle
		woff     []byte
	}{
		{"SourceSansPro-Regular.ttf", SourceSansPro, FONT_STYLE_REGULAR, nil},
		{"SourceSansPro-Bold.ttf", SourceSansPro, FONT_STYLE_BOLD, nil},
		{"SourceSansPro-Semibold.ttf", SourceSansPro, FONT_STYLE_SEMIBOLD, sourceSansProSemiboldWOFF},
		{"SourceSansPro-Italic.ttf", SourceSansPro, FONT_STYLE_ITALIC, nil},
		{"SourceCodePro-Regular.ttf", SourceCodePro, FONT_STYLE_REGULAR, nil},
		{"SourceCodePro-Bold.ttf", SourceCodePro, FONT_STYLE_BOLD, sourceCodeProBoldWOFF},
		{"SourceCodePro-Semibold.ttf", SourceCodePro, FONT_STYLE_SEMIBOLD, sourceCodeProSemiboldWOFF},
		{"SourceCodePro-Italic.ttf", SourceCodePro, FONT_STYLE_ITALIC, sourceCodeProItalicWOFF},
		{"FuzzyBubbles-Regular.ttf", HandDrawn, FONT_STYLE_REGULAR, nil},
		{"FuzzyBubbles-Bold.ttf", HandDrawn, FONT_STYLE_BOLD, nil},
	} {
		ttf, err := readTTF(face.filename, face.woff)
		if err != nil {
			panic(err)
		}
		source := face.woff
		if source == nil {
			source = ttf
		}
		// Encode directly into the data URL to avoid another full-font allocation.
		var encoded strings.Builder
		encoded.Grow(len(woffDataPrefix) + base64.StdEncoding.EncodedLen(len(source)))
		encoded.WriteString(woffDataPrefix)
		encoder := base64.NewEncoder(base64.StdEncoding, &encoded)
		_, _ = encoder.Write(source)
		_ = encoder.Close()
		font := Font{Family: face.family, Style: face.style}
		fontFaces.Set(font, ttf)
		fontEncodings.Set(font, encoded.String())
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
	if err := registerBundledFontFaces(); err != nil {
		panic(err)
	}
}
