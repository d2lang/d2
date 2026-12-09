//go:build noelk

package d2lib

import (
	"strings"
	"testing"
)

func TestTALAOnlyBuiltinLayouts(t *testing.T) {
	if _, _, err := Compile(t.Context(), "a -> b", nil); err != nil {
		t.Fatal(err)
	}
	const src = "vars.d2-config.layout-engine: elk"
	if _, _, err := Compile(t.Context(), src, nil); err == nil || !strings.Contains(err.Error(), `"elk" is unavailable in this build`) {
		t.Fatalf("explicit ELK: got %v", err)
	}
}
