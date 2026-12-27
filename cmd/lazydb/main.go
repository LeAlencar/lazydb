// Command lazydb opens the interactive browser or runs a single CLI command.
package main

import (
	"context"
	"os"
	"runtime/debug"

	"github.com/lealencar/lazydb/internal/cli"
)

var version = "dev"

func main() {
	if version == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
	}
	os.Exit(cli.Run(context.Background(), version, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
