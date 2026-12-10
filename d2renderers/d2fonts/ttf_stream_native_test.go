//go:build !js || !wasm

package d2fonts

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The WebAssembly build registers its faces from ttf_stream.br instead of the
// files in ttf/. A face that is added, removed or changed without running
// go generate fails here.
func TestBundledTTFStream(t *testing.T) {
	stream, err := os.ReadFile("ttf_stream.br")
	if err != nil {
		t.Fatal(err)
	}
	faces, err := decodeBundledTTFStream(stream)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob("ttf/*.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 || len(paths) != len(faces) || len(paths) != len(bundledTTFStreamFaces) {
		t.Fatalf("ttf/ has %d faces, the stream table %d (%d distinct names); run go generate", len(paths), len(bundledTTFStreamFaces), len(faces))
	}
	for _, path := range paths {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := faces[filepath.Base(path)]
		if !ok {
			t.Errorf("%s is not in ttf_stream.br; run go generate", path)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from its copy in ttf_stream.br; run go generate", path)
		}
		if cap(got) != len(got) {
			t.Errorf("%s: the stream's face has room to grow into the next one", path)
		}
	}
}

func TestBundledTTFStreamRejectsOtherLengths(t *testing.T) {
	stream, err := os.ReadFile("ttf_stream.br")
	if err != nil {
		t.Fatal(err)
	}
	last := &bundledTTFStreamFaces[len(bundledTTFStreamFaces)-1]
	size := last.size
	defer func() { last.size = size }()
	for _, delta := range []int{-1, 1} {
		last.size = size + delta
		if _, err := decodeBundledTTFStream(stream); err == nil {
			t.Errorf("a table %+d byte off the stream's length was accepted", delta)
		}
	}
	last.size = size
	if _, err := decodeBundledTTFStream(stream[:len(stream)/2]); err == nil {
		t.Error("a truncated stream was accepted")
	}
}

// Native builds historically register four WOFF data URLs alongside the faces
// encoded as TTFs. fontEncodings exposes those bytes directly to callers.
func TestNativeBundledWOFFEncodings(t *testing.T) {
	for _, tc := range []struct {
		font            Font
		file, uriSHA256 string
	}{
		{Font{Family: SourceSansPro, Style: FONT_STYLE_SEMIBOLD}, "SourceSansPro-Semibold.ttf", "42f1adcf985750c625c7745000182f01c9e31d49045a785de3cd57267951ead9"},
		{Font{Family: SourceCodePro, Style: FONT_STYLE_BOLD}, "SourceCodePro-Bold.ttf", "ac6848b8885d0bac5fa1615940d330d4709183324b30c4b467100c08d1df353e"},
		{Font{Family: SourceCodePro, Style: FONT_STYLE_SEMIBOLD}, "SourceCodePro-Semibold.ttf", "10419913ae992638aaf2da85a08dc0aab214110046bde4cc48ff17bf7759da17"},
		{Font{Family: SourceCodePro, Style: FONT_STYLE_ITALIC}, "SourceCodePro-Italic.ttf", "d204aed9b79cb0c1d8cc0d926ed8a56008ee9c86c5c503aa7ae9f15a96dd2891"},
	} {
		checkBundledTTF(t, tc.font, tc.file)
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.font.GetEncodedFull()))); got != tc.uriSHA256 {
			t.Errorf("full WOFF data URL for %s has SHA-256 %s, want %s", tc.file, got, tc.uriSHA256)
		}
	}
}
