// Command lazydb opens the interactive browser or runs a single CLI command.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/lealencar/lazydb/internal/cli"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, version, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
