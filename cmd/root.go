// Package cmd holds the run modes as cobra commands.
package cmd

import (
	"context"
	"os"

	"github.com/spf13/cobra"
)

// Execute runs the command line.
func Execute() {
	root := &cobra.Command{
		Use:           "tickwatch",
		Short:         "Real-time market alert engine on the Twelve Data feed",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.AddCommand(newServeCmd(), newCheckCmd())
	if err := root.ExecuteContext(context.Background()); err != nil {
		os.Exit(1)
	}
}
