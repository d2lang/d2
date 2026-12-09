//go:build !noelk

package d2lib

import (
	"context"
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2elklayout"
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
