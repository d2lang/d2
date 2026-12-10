//go:build js && wasm

package d2fonts

import (
	_ "embed"
	"fmt"
)

// WebAssembly uses the TTF data URL as the full-font fallback for every face.
var (
	sourceSansProSemiboldWOFF []byte
	sourceCodeProBoldWOFF     []byte
	sourceCodeProSemiboldWOFF []byte
	sourceCodeProItalicWOFF   []byte
)

//go:embed ttf_stream.br
var bundledTTFStream []byte

func init() {
	faces, err := decodeBundledTTFStream(bundledTTFStream)
	if err != nil {
		panic(err)
	}
	registerBundledFonts(func(filename string, _ []byte) ([]byte, error) {
		ttf, ok := faces[filename]
		if !ok {
			return nil, fmt.Errorf("d2fonts: %s is not in ttf_stream.br", filename)
		}
		return ttf, nil
	})
}
