package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/spf13/cobra"
)

func doctorCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check Docker, runtime image readiness, and log paths",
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
				if report.DockerPath != "" {
					fmt.Fprintf(out, "docker\t%v\t%s\n", report.DockerOK, report.DockerPath)
				} else {
					fmt.Fprintf(out, "docker\t%v\n", report.DockerOK)
				}
				if report.Image != "" {
					fmt.Fprintf(out, "image\t%v\t%s\n", report.ImageOK, report.Image)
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
