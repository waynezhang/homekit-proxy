package cmd

import (
	"log/slog"
	"os"

	"github.com/phsym/console-slog"
	"github.com/spf13/cobra"
)

var RootCmd = func() *cobra.Command {
	updateLogger(slog.LevelWarn)

	var verbose int
	var rootCmd = &cobra.Command{
		Use:   "homekit-proxy",
		Short: "Homekit Proxy",
		Run: func(cmd *cobra.Command, args []string) {
			_ = cmd.Help()
		},
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			switch {
			case verbose >= 2:
				updateLogger(slog.LevelDebug)
			case verbose == 1:
				updateLogger(slog.LevelInfo)
			}
		},
	}
	rootCmd.PersistentFlags().CountVarP(&verbose, "verbose", "v", "verbose output: -v logs changes and actions, -vv also every poll and command")

	return rootCmd
}()

func updateLogger(level slog.Leveler) {
	slog.SetDefault(slog.New(console.NewHandler(os.Stderr, &console.HandlerOptions{Level: level})))
}
