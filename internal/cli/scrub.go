package cli

import (
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/JoshJancula/noppler/internal/scrub"
	"github.com/spf13/cobra"
)

func scrubCommand() *cobra.Command {
	var (
		output          string
		inspect         bool
		dropOrientation bool
		showValues      bool
		image           string
	)
	cmd := &cobra.Command{
		Use:   "scrub FILE...",
		Short: "Scrub location, device, and time metadata from images, video, and audio",
		Long: "scrub rewrites photos (JPEG, PNG, WebP, HEIC/AVIF) and video/audio files without\n" +
			"embedded metadata such as GPS location, camera make/model, serial numbers, and\n" +
			"capture time. Image data and media streams are copied, not re-encoded.\n\n" +
			"Images are handled locally in Go. Video and audio use the Docker ffmpeg runtime.\n" +
			"Each output is re-checked after writing. This removes embedded metadata only;\n" +
			"what is visible or audible in the content itself can still reveal a location.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if output != "" && len(args) > 1 {
				return fmt.Errorf("--output can only be used with a single file")
			}
			var failed int
			for _, in := range args {
				res, err := scrub.Run(cmd.Context(), scrub.Options{
					Input:           in,
					Output:          output,
					InspectOnly:     inspect,
					DropOrientation: dropOrientation,
					Image:           image,
					Logger:          slog.Default(),
				})
				if err != nil {
					failed++
					fmt.Fprintf(cmd.ErrOrStderr(), "%s: %v\n", filepath.Base(in), err)
					continue
				}
				printScrubResult(cmd.OutOrStdout(), res, inspect, showValues)
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d files failed", failed, len(args))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "output path for a single file (default: <input>_clean.<ext>)")
	cmd.Flags().BoolVar(&inspect, "inspect", false, "list metadata found without writing any file")
	cmd.Flags().BoolVar(&dropOrientation, "drop-orientation", false, "also remove the image orientation flag (photos may display rotated)")
	cmd.Flags().BoolVar(&showValues, "show-values", false, "print the actual values found (coordinates, camera, dates)")
	cmd.Flags().StringVar(&image, "image", "", "override Docker runtime image (video/audio only)")
	return cmd
}

func printScrubResult(w io.Writer, res scrub.Result, inspect, showValues bool) {
	name := filepath.Base(res.Input)
	verb := "removed"
	if inspect {
		verb = "found"
	}
	if len(res.Found) == 0 {
		fmt.Fprintf(w, "%s: no embedded metadata %s\n", name, verb)
	} else {
		fmt.Fprintf(w, "%s: %s %d metadata items\n", name, verb, len(res.Found))
		for _, g := range scrub.Grouped(res.Found) {
			if !showValues {
				labels := make([]string, 0, len(g.Items))
				for _, it := range g.Items {
					labels = append(labels, it.Label)
				}
				fmt.Fprintf(w, "  %-9s %s\n", string(g.Category)+":", strings.Join(labels, ", "))
				continue
			}
			fmt.Fprintf(w, "  %s:\n", g.Category)
			for _, it := range g.Items {
				if it.Value == "" {
					fmt.Fprintf(w, "    %s\n", it.Label)
				} else {
					fmt.Fprintf(w, "    %s: %s\n", it.Label, it.Value)
				}
			}
		}
	}
	if !inspect {
		fmt.Fprintf(w, "  wrote %s (re-checked clean) in %s\n", res.Output, res.Duration.Round(time.Millisecond))
	}
}
