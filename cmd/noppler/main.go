// Command noppler is the noppler CLI entrypoint.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/JoshJancula/noppler/internal/cli"
)

// version is stamped at build time through -ldflags.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string) int {
	cmd := cli.NewCommand(version, os.Stdin, os.Stdout, os.Stderr)
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err.Error())
		return 1
	}
	return 0
}
