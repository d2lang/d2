package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
)

func TestBackgroundConfig(t *testing.T) {
	_, config, err := d2compiler.Compile("bg.d2", strings.NewReader("vars.d2-config.background: transparent\na -> b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if config == nil || config.Background != "transparent" {
		t.Fatalf("unexpected background config: %#v", config)
	}

	_, _, err = d2compiler.Compile("bad.d2", strings.NewReader("vars.d2-config.background: red\na -> b"), nil)
	if err == nil || !strings.Contains(err.Error(), "background") {
		t.Fatalf("expected background diagnostic, got %v", err)
	}
}
