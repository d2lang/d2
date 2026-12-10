package d2fonts

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d2lang/d2/internal/font"
	"github.com/d2lang/util-go/assert"
	"github.com/d2lang/util-go/diff"
)

func TestCutFont(t *testing.T) {
	f := Font{
		Family: SourceCodePro,
		Style:  FONT_STYLE_BOLD,
	}
	face := fontFaces.Get(f)
	fontBuf := make([]byte, len(face))
	copy(fontBuf, face)
	fontBuf = font.UTF8CutFont(fontBuf, " 1")
	err := diff.Testdata(filepath.Join("testdata", "d2fonts", "cut"), ".txt", fontBuf)
	assert.Success(t, err)
}

// The bundled SVG encodings are public. Embedding TTF bytes and constructing
// the URI at startup must preserve the original media type and Base64 bytes.
func TestBundledTTFEncodings(t *testing.T) {
	for _, tc := range []struct {
		font Font
		file string
	}{
		{Font{Family: SourceSansPro, Style: FONT_STYLE_REGULAR}, "SourceSansPro-Regular.txt"},
		{Font{Family: SourceSansPro, Style: FONT_STYLE_BOLD}, "SourceSansPro-Bold.txt"},
		{Font{Family: SourceSansPro, Style: FONT_STYLE_ITALIC}, "SourceSansPro-Italic.txt"},
		{Font{Family: SourceCodePro, Style: FONT_STYLE_REGULAR}, "SourceCodePro-Regular.txt"},
		{Font{Family: HandDrawn, Style: FONT_STYLE_REGULAR}, "FuzzyBubbles-Regular.txt"},
		{Font{Family: HandDrawn, Style: FONT_STYLE_BOLD}, "FuzzyBubbles-Bold.txt"},
		{Font{Family: HandDrawn, Style: FONT_STYLE_ITALIC}, "FuzzyBubbles-Regular.txt"},
		{Font{Family: HandDrawn, Style: FONT_STYLE_SEMIBOLD}, "FuzzyBubbles-Bold.txt"},
	} {
		checkBundledFont(t, tc.font, tc.file)
	}
}

func checkBundledFont(t *testing.T, font Font, file string) {
	t.Helper()
	checkBundledTTF(t, font, strings.TrimSuffix(file, ".txt")+".ttf")
	want, err := os.ReadFile(filepath.Join("encoded", file))
	if err != nil {
		t.Fatal(err)
	}
	if got := fontEncodings.Get(font); got != strings.TrimSuffix(string(want), "\n") {
		t.Errorf("encoding for %v differs from %s", font, file)
	}
}

func checkBundledTTF(t *testing.T, font Font, ttfFile string) {
	t.Helper()
	ttf, err := os.ReadFile(filepath.Join("ttf", ttfFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fontFaces.Get(font), ttf) {
		t.Errorf("TrueType face for %v differs from %s", font, ttfFile)
	}
}
