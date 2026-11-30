//go:build (!js || !wasm) && !d2release

package codestyle

import (
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/styles"
)

// Go applications can customize Chroma's registry before rendering.
func Get(name string) *chroma.Style {
	return styles.Get(name)
}
