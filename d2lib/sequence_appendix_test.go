package d2lib

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/util-go/go2"
)

func TestSequenceWidthPrintedAppendix(t *testing.T) {
	const link = "https://example.org/this-is-a-long-unbreakable-link-that-will-overflow"
	const src = "shape: sequence-diagram\nClient: {link: " + link + "}\nClient -> API: Pay"
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(280))}
	for _, tc := range []struct {
		config string
		print  *bool
		want   bool
	}{
		{"", nil, false},
		{"", go2.Pointer(true), true},
		{"vars.d2-config.force-appendix: true\n", nil, true},
		{"vars.d2-config.force-appendix: true\n", go2.Pointer(false), false},
	} {
		opts.SequenceAppendix.Enabled = tc.print
		d, _, warnings := sequenceAtWidth(t, tc.config+src, opts)
		if d.SequenceWidth != 280 || d.Shapes[0].Link != link {
			t.Fatal("lost the original link or the requested width")
		}
		if !tc.want {
			if len(warnings) > 0 {
				t.Fatalf("unexpected warning for a nonprinted footnote: %v", warnings)
			}
			continue
		}
		if len(warnings) != 1 || warnings[0].Code != "sequence-width-overflow" || !strings.Contains(warnings[0].Message, fmt.Sprintf("requested %d px", d.SequenceWidth)) {
			t.Fatalf("expected a single warning for the unbreakable link, got %v", warnings)
		}
	}
	// A connection tooltip is interactive in SVG, but prints as a row in PNG.
	opts.SequenceAppendix.Enabled = go2.Pointer(true)
	for _, native := range []bool{false, true} {
		opts.SequenceAppendix.Native = native
		_, _, warnings := sequenceAtWidth(t, "shape: sequence-diagram\nClient -> API: Pay {tooltip: "+link+"}", opts)
		if native != (len(warnings) == 1 && warnings[0].Code == "sequence-width-overflow") {
			t.Fatalf("native %t, warnings %v", native, warnings)
		}
	}
}

func TestSequenceWidthMarkdownLinkTitle(t *testing.T) {
	const src = `shape: sequence-diagram
Client -> API: |md
  [Pay](https://example.org "unbreakable-link-title-is-too-long-to-fit-in-the-printed-footnotes")
| {style.opacity: %d}`
	enabled := true
	opts := CompileOptions{
		SequenceWidth:    go2.Pointer(int64(280)),
		SequenceAppendix: SequenceAppendix{Enabled: &enabled, Native: true},
	}
	for _, opacity := range []int{0, 1} {
		_, _, warnings := sequenceAtWidth(t, fmt.Sprintf(src, opacity), opts)
		if len(warnings) != opacity || len(warnings) == 1 && warnings[0].Code != "sequence-width-overflow" {
			t.Fatalf("opacity %d, warnings %v", opacity, warnings)
		}
	}
}
