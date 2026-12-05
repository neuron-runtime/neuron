package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/neuron-runtime/neuron/application/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// The root command never prints errors itself (cobra's SilenceErrors and
	// SilenceUsage are set in cli.go); this is the single, uniform error
	// surface for every command.
	if err := cli.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "\u2717 %s\n", err)
		os.Exit(1)
	}
}
