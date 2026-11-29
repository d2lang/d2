//go:build !js || !wasm

package d2fonts

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math/bits"
	"sort"
	"strings"

	"github.com/go-text/typesetting/font/opentype"
)

// These four native SVG data URLs retain their historical WOFF bytes.

//go:embed encoded/SourceSansPro-Semibold.txt
var sourceSansProSemiboldBase64 string

//go:embed encoded/SourceCodePro-Bold.txt
var sourceCodeProBoldBase64 string

//go:embed encoded/SourceCodePro-Semibold.txt
var sourceCodeProSemiboldBase64 string

//go:embed encoded/SourceCodePro-Italic.txt
var sourceCodeProItalicBase64 string

// Both semibold WOFFs contain the exact tables of their corresponding TTFs.
// The bold and italic WOFFs are different fonts and retain separate TTFs.
//
//go:embed ttf/*-Regular.ttf ttf/*-Bold.ttf ttf/*-Italic.ttf
var nativeTTFs embed.FS

func init() {
	registerBundledFonts(func(filename, uri string) ([]byte, error) {
		switch filename {
		case "SourceSansPro-Semibold.ttf", "SourceCodePro-Semibold.ttf":
			return bundledWOFFToTTF(uri)
		}
		return nativeTTFs.ReadFile("ttf/" + filename)
	})
}

// The bundled WOFFs preserve the original table order in their payloads and
// list the original checksums and lengths in their directories. Restoring
// both the directory and the padding reproduces the complete public TTF.
func bundledWOFFToTTF(uri string) ([]byte, error) {
	woff, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, woffDataPrefix))
	if err != nil {
		return nil, err
	}
	loader, err := opentype.NewLoader(bytes.NewReader(woff))
	if err != nil {
		return nil, err
	}

	be := binary.BigEndian
	count := int(be.Uint16(woff[12:]))
	ttf := make([]byte, be.Uint32(woff[16:]))
	copy(ttf[:4], woff[4:8])
	be.PutUint16(ttf[4:], uint16(count))
	selector := bits.Len(uint(count)) - 1
	searchRange := 16 << selector
	be.PutUint16(ttf[6:], uint16(searchRange))
	be.PutUint16(ttf[8:], uint16(selector))
	be.PutUint16(ttf[10:], uint16(16*count-searchRange))

	// Directory indices are in tag order. Rebuild the payload in file order.
	entry := func(i int) []byte { return woff[44+i*20:][:20] }
	order := make([]int, count)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return be.Uint32(entry(order[i])[4:]) < be.Uint32(entry(order[j])[4:])
	})
	offset := 12 + count*16
	for _, i := range order {
		source := entry(i)
		target := ttf[12+i*16:][:16]
		size := int(be.Uint32(source[12:]))
		if size > len(ttf)-offset {
			return nil, fmt.Errorf("d2fonts: bundled WOFF table %q exceeds TTF size", source[:4])
		}
		copy(target[:4], source[:4])
		copy(target[4:8], source[16:20])
		be.PutUint32(target[8:], uint32(offset))
		copy(target[12:16], source[12:16])
		if _, err := loader.RawTableTo(opentype.Tag(be.Uint32(source)), ttf[offset:offset+size:offset+size]); err != nil {
			return nil, err
		}
		offset += (size + 3) &^ 3
	}
	return ttf, nil
}
