package d2cli

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/util-go/xmain"
)

const talaShortHelp = "TALA is D2's native layout and edge-routing engine."
const talaLongHelp = `TALA is D2's native layout and edge-routing engine for software architecture diagrams.

Use "layout: hierarchical" on the board to arrange nodes in ranks. Set "direction: right"
for a left-to-right flow. Use "layers.*.layout: hierarchical" to rank the immediate layers.

Use "layout: cycle" on the board or a container to arrange its children clockwise.
Set "layout.center: hub" to put the child named hub in the middle. Set "layout.start: left"
to keep the first peer on the left, or let TALA rotate the ring toward its callers.

Diagram data under tala-seeds takes precedence over --tala-seeds, which overrides D2_TALA_SEEDS.
`

func registerTALAFlags(opts *xmain.Opts) {
	opts.Int64Slice("", "tala-seeds", "", d2talalayout.DefaultOptions().Seeds, "seeds for TALA placement search. Explicit hierarchies can be drawn in one attempt.")
}

func talaLayout(ms *xmain.State) (d2graph.LayoutGraph, error) {
	var opts d2talalayout.Options
	flagSet := false
	if hasLayoutFlag(ms, "tala-seeds") {
		var err error
		opts.Seeds, err = ms.Opts.Flags.GetInt64Slice("tala-seeds")
		if err != nil {
			return nil, err
		}
		flagSet = ms.Opts.Flags.Changed("tala-seeds")
	}
	if !flagSet && ms != nil && ms.Env != nil && ms.Env.Getenv("D2_TALA_SEEDS") != "" {
		// Parse the environment with the same list parser as other CLI settings.
		// Do this after flags are parsed so an explicit flag wins.
		envOpts := xmain.NewOpts(ms.Env, nil)
		seeds, err := envOpts.Int64Slice("D2_TALA_SEEDS", "tala-seeds", "", nil, "")
		if err != nil {
			return nil, err
		}
		opts.Seeds = *seeds
	}
	return func(ctx context.Context, g *d2graph.Graph) error {
		return d2talalayout.Layout(ctx, g, &opts)
	}, nil
}
