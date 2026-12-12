//go:build noelk

package d2lib

import (
	"errors"

	"github.com/d2lang/d2/d2graph"
)

func builtinELKLayout() (d2graph.LayoutGraph, error) {
	return nil, errors.New(`layout engine "elk" is unavailable in this build; use "tala"`)
}
