package svgposter

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestImagesCarryIndependentMotionAndStillAssets(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><defs><path id="route" d="M0 0L3 3"/></defs><circle r="3" opacity="0"><animate attributeName="opacity" to="1" dur="1s" fill="freeze"/><animateMotion dur="1s"><mpath href="#route"/></animateMotion></circle></svg>`
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))
	const geometry = `" x="5" width="40" height="20"/>`
	document := []byte(`<svg><image href="` + uri + geometry + `</svg>`)
	out, err := Images(t.Context(), document, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	poster, err := Static(t.Context(), []byte(icon))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(poster, []byte("<animate")) || !bytes.Contains(poster, []byte(`opacity="1"`)) || !bytes.Contains(poster, []byte(`id="route"`)) {
		t.Fatalf("poster %s", poster)
	}
	if bytes.Count(out, []byte(geometry)) != 2 || !bytes.Contains(out, []byte(uri)) || !bytes.Contains(out, []byte(base64.StdEncoding.EncodeToString(poster))) {
		t.Fatal("missing authored art, its poster or geometry")
	}
	again, err := Images(t.Context(), out, 1<<20)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatal("duplicated poster on repeated bundling")
	}
	if _, err := Images(t.Context(), document, int64(len(out)-1)); err == nil {
		t.Fatal("poster ignored output limit")
	}
}

func TestStaticLeavesEventDrivenRevealsAtTheirBase(t *testing.T) {
	s := `<svg><rect opacity="0"><set attributeName="opacity" to="1" begin="click"/></rect><style>@keyframes pulse{to{opacity:1}}</style></svg>`
	got, err := Static(t.Context(), []byte(s))
	if err != nil || strings.Contains(string(got), "opacity:1;") || !strings.Contains(string(got), "animation:none!important") {
		t.Fatalf("%s %v", got, err)
	}
}
