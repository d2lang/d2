//go:build !noelk

package d2lib

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2elklayout"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
)

func TestCompileBuiltinELK(t *testing.T) {
	src := "vars.d2-config.layout-engine: elk\na -> b"
	auto, _, err := Compile(context.Background(), src, nil)
	if err != nil {
		t.Fatal(err)
	}
	explicit, _, err := Compile(context.Background(), src, &CompileOptions{LayoutFunc: d2elklayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(auto.Shapes, explicit.Shapes) || !reflect.DeepEqual(auto.Connections, explicit.Connections) {
		t.Fatal("configured ELK did not match the explicit ELK layout")
	}
}

func TestBuiltinELKChecksUnsupportedFeaturesOnAuthoredBoards(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"pin: {top: 60; left: 90}", "does not support locked positions"},
		{"a; b.near: a", "only supports constant values"},
		{"layers: {detail: {pin.top: 100}}", `board "detail"`},
	} {
		if _, _, err := Compile(t.Context(), tc.src, &CompileOptions{Layout: new("elk")}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Compile(%q, elk) = %v, want %q", tc.src, err, tc.want)
		}
	}
	// LayoutFunc implements its own constraints even with an ELK source default.
	const overridden = "vars.d2-config.layout-engine: elk\na: {top: 60; left: 90}"
	if _, _, err := Compile(t.Context(), overridden, &CompileOptions{LayoutFunc: d2talalayout.DefaultLayout}); err != nil {
		t.Fatal(err)
	}
}
