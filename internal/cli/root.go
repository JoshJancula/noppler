// Package cli defines the noppler command interface.
package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/spf13/cobra"
)

// NewCommand constructs the root command tree with explicit I/O.
func NewCommand(version string, stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	var (
		logJSON  bool
		logLevel string
		logSetup *applog.Logger
	)

	root := &cobra.Command{
		Use:           "noppler",
		Short:         "Disrupt Doppler-style audio geolocation in video files",
		Long:          "noppler processes video audio to disrupt Doppler-style geolocation from background aircraft or propeller hums.\n\nProcessing uses a Docker runtime image that includes ffmpeg. It does not claim undetectable or guaranteed anti-geolocation output.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Name() == "help" || cmd.Name() == "completion" {
				return nil
			}
			level, err := parseLevel(logLevel)
			if err != nil {
				return err
			}
			dir := paths.LogDir(os.Getenv, "")
			logSetup, err = applog.Setup(applog.Options{
				Dir:    dir,
				Level:  level,
				JSON:   logJSON,
				Policy: applog.LoadPolicy(paths.ConfigDir(os.Getenv)),
				Stderr: cmd.ErrOrStderr(),
			})
			return err
		},
		PersistentPostRun: func(*cobra.Command, []string) {
			if logSetup != nil {
				_ = logSetup.Close()
			}
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().BoolVar(&logJSON, "log-json", false, "emit JSON logs")
	root.PersistentFlags().StringVar(&logLevel, "log-level", "info", "log level: debug, info, warn, error")

	root.AddCommand(versionCommand(version))
	root.AddCommand(doctorCommand())
	root.AddCommand(processCommand())
	root.AddCommand(scrubCommand())
	root.AddCommand(analyzeCommand())
	root.AddCommand(logsCommand())
	root.AddCommand(uiCommand())
	return root
}

func versionCommand(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the build version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "noppler %s\n", version)
			return err
		},
	}
}

func parseLevel(s string) (slog.Level, error) {
	switch s {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unknown log level %q", s)
	}
}
