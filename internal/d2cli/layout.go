package d2cli

import (
	"context"
	"strings"

	"github.com/spf13/pflag"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/util-go/xmain"
)

func builtinLayoutNames() []string {
	return []string{"tala"}
}

func isBuiltinLayout(name string) bool {
	return strings.EqualFold(name, "tala")
}

// LayoutResolver captures TALA's options for one compilation.
// Custom Go layouts can be supplied directly to d2lib.CompileOptions.LayoutResolver.
func LayoutResolver(_ context.Context, ms *xmain.State) func(string) (d2graph.LayoutGraph, error) {
	layout, err := talaLayout(ms)
	return func(name string) (d2graph.LayoutGraph, error) {
		if !isBuiltinLayout(name) {
			return nil, layoutNotFound(name)
		}
		return layout, err
	}
}

// RouterResolver selects TALA's edge router.
func RouterResolver(_ context.Context, _ *xmain.State) func(string) (d2graph.RouteEdges, error) {
	return func(name string) (d2graph.RouteEdges, error) {
		if !isBuiltinLayout(name) {
			return nil, layoutNotFound(name)
		}
		return d2talalayout.RouteEdges, nil
	}
}

func populateLayoutOpts(ms *xmain.State) {
	opts := xmain.NewOpts(nil, nil)
	registerTALAFlags(opts)
	opts.Flags.VisitAll(func(flag *pflag.Flag) {
		// Engine options are documented by "d2 layout <name>".
		flag.Hidden = true
		ms.Opts.Flags.AddFlag(flag)
	})
}

func hasLayoutFlag(ms *xmain.State, name string) bool {
	return ms != nil && ms.Opts != nil && ms.Opts.Flags != nil && ms.Opts.Flags.Lookup(name) != nil
}
