//go:build ignore

// Run go run encode_paper.go < paper.svg to pack a new canonical texture.
// Keep the SVG digest in assets_test.go pinned to the unmodified input.
package main

import (
	"bytes"
	"io"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/d2lang/brotli"
)

func main() {
	src, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	if len(src) == 0 || bytes.ContainsRune(src, '~') {
		log.Fatal("expected a nonempty SVG without the reserved ~ delimiter")
	}
	// Neighboring points have similar coordinates. Delta-code decimal
	// literals against the value two positions back (usually the same
	// axis). Preserve signs, punctuation and unusual spellings verbatim.
	var prev, last int
	packed := regexp.MustCompile(`[0-9]+\.[0-9]+`).ReplaceAllStringFunc(string(src), func(s string) string {
		whole, frac, _ := strings.Cut(s, ".")
		if len(frac) > 5 || len(whole) > 2 || len(whole) > 1 && whole[0] == '0' || strings.HasSuffix(frac, "0") {
			return s
		}
		v, _ := strconv.Atoi(whole + frac + strings.Repeat("0", 5-len(frac)))
		delta := v - prev
		prev, last = last, v
		return "~" + strconv.Itoa(delta) + "~"
	})
	var buf bytes.Buffer
	w := brotli.NewWriterLevel(&buf, 11)
	if _, err := io.WriteString(w, packed); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("paper.delta.br", buf.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}
