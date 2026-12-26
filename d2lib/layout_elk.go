//go:build !noelk

package d2lib

import (
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
)

func builtinELKLayout() (d2graph.LayoutGraph, error) {
	return d2elklayout.DefaultLayout, nil
}
