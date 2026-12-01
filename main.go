package main

import (
	"github.com/d2lang/d2/internal/d2cli"
	"github.com/d2lang/util-go/xmain"
)

func main() {
	xmain.Main(d2cli.Run)
}
