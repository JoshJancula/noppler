// Package cli defines the noppler command interface.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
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
		Long:          "Noppler processes video audio to disrupt Doppler-style geolocation from background aircraft or propeller hums.\n\nProcessing needs ffmpeg: the copy shipped with Noppler, one on PATH, or the Docker runtime image. It does not claim undetectable or guaranteed anti-geolocation output.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Name() == "help" || cmd.Name() == "completion" {
				return nil
			}
			// cobra checks flags after this hook but before RunE, which is what
			// closes the log, so a flag error found then would leave it open.
			if err := cmd.ValidateRequiredFlags(); err != nil {
				return err
			}
			if err := cmd.ValidateFlagGroups(); err != nil {
				return err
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
	root.AddCommand(redactCommand())
	root.AddCommand(analyzeCommand())
	root.AddCommand(logsCommand())
	root.AddCommand(uiCommand())
	// cobra skips PersistentPostRun when a command fails, which would leave the
	// log file open, so every command closes it on the way out instead.
	closeAfter(root, func() { _ = logSetup.Close() })
	return root
}

// closeAfter wraps the RunE of c and its subcommands so done runs after each.
func closeAfter(c *cobra.Command, done func()) {
	if run := c.RunE; run != nil {
		c.RunE = func(cmd *cobra.Command, args []string) error {
			defer done()
			return run(cmd, args)
		}
	}
	for _, sub := range c.Commands() {
		closeAfter(sub, done)
	}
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

func doctorCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check that ffmpeg is available (bundled, on PATH, or through Docker) and show log paths",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "log_dir\t%s\n", paths.LogDir(os.Getenv, ""))
			fmt.Fprintf(out, "state_dir\t%s\n", paths.StateDir(os.Getenv, ""))

			report := ffmpeg.DefaultDoctor(cmd.Context(), os.Getenv)
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(report); err != nil {
					return err
				}
			} else {
				fmt.Fprintf(out, "mode\t%s\n", report.Mode)
				if report.Mode == "docker" {
					fmt.Fprintf(out, "docker\t%v\t%s\n", report.DockerOK, report.DockerPath)
					fmt.Fprintf(out, "image\t%v\t%s\n", report.ImageOK, report.Image)
				} else {
					fmt.Fprintf(out, "ffmpeg_path\t%s\n", report.FFmpegPath)
				}
				fmt.Fprintf(out, "ffmpeg\t%v\t%s\n", report.FFmpegOK, report.FFmpegVer)
				for _, n := range report.Notes {
					fmt.Fprintf(out, "note\t%s\n", n)
				}
			}
			if !report.OK {
				return fmt.Errorf("doctor found problems")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print machine-readable JSON report")
	return cmd
}
