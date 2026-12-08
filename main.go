package main

import (
	"context"

	"github.com/d2lang/d2/internal/d2cli"
	"github.com/d2lang/util-go/xmain"
)

func main() {
	xmain.Main(func(ctx context.Context, ms *xmain.State) error {
		return d2cli.RunWithCrashReport(ctx, ms, d2cli.Run)
	})
}
