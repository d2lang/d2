// Package patternassets owns the canonical built-in texture definitions shared
// by D2's SVG and scene renderers.
package patternassets

import (
	_ "embed"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"

	"github.com/d2lang/d2/internal/compression"
)

//go:embed paper.delta.br
var paperBrotli []byte

//go:embed grain.png
var grainPNG []byte

//go:embed streak_path.txt
var streakPathData string

const grainSVGPrefix = `<pattern id="grain-%[1]s" x="0" y="0" width="300" height="300" patternUnits="userSpaceOnUse">
<g opacity="0.8" clip-path="url(#clip0_3943_51420-%[1]s)">
<path d="M300 0H0V300H300V0Z" fill="url(#pattern0-%[1]s)" fill-opacity="0.9"/>
</g>
<defs>
<pattern id="pattern0-%[1]s" patternContentUnits="objectBoundingBox" width="1" height="1">
<use xlink:href="#image0_3943_51420-%[1]s" transform="scale(0.00214592 0.00286533)"/>
</pattern>
<clipPath id="clip0_3943_51420-%[1]s">
<rect width="300" height="300" fill="white"/>
</clipPath>
<image id="image0_3943_51420-%[1]s" width="466" height="349" xlink:href="data:image/png;base64,`

const grainSVGSuffix = `"/>
</defs>
</pattern>
`

var (
	paperSVG = sync.OnceValue(func() string {
		value, err := compression.DecompressBrotli(paperBrotli)
		if err != nil {
			panic("patternassets: decompress canonical paper texture: " + err.Error())
		}
		return expandPaper(value)
	})
	grainSVG = sync.OnceValue(func() string {
		return grainSVGPrefix + base64.StdEncoding.EncodeToString(grainPNG) + grainSVGSuffix
	})
)

// PaperSVG returns the canonical paper pattern definition.
func PaperSVG() string { return paperSVG() }

// GrainPNG returns the canonical grain texture. Callers must treat the returned
// bytes as immutable.
func GrainPNG() []byte { return grainPNG }

// GrainSVG returns the SVG wrapper used by the SVG renderer.
func GrainSVG() string { return grainSVG() }

// StreakPathData returns the canonical sketch streak path data.
func StreakPathData() string { return streakPathData }

// expandPaper reverses encode_paper.go. The embedded stream stores decimal
// coordinates as integer differences in units of 1/100000. The result must
// preserve the exact text used by SVG, including all fractional digits.
func expandPaper(packed string) string {
	var out strings.Builder
	out.Grow(len(packed))
	var digits [24]byte
	var prev, last int
	for {
		text, rest, found := strings.Cut(packed, "~")
		out.WriteString(text)
		if !found {
			return out.String()
		}
		token, rest, ok := strings.Cut(rest, "~")
		delta, err := strconv.Atoi(token)
		v := prev + delta
		if !ok || err != nil || v < 0 || v >= 10000000 {
			panic("patternassets: invalid paper coordinate")
		}
		prev, last = last, v
		out.Write(strconv.AppendInt(digits[:0], int64(v/100000), 10))
		out.WriteByte('.')
		// The leading 1 retains any zeros after the decimal point.
		frac := strconv.AppendInt(digits[:0], int64(100000+v%100000), 10)[1:]
		for len(frac) > 0 && frac[len(frac)-1] == '0' {
			frac = frac[:len(frac)-1]
		}
		out.Write(frac)
		packed = rest
	}
}
