package cli

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/spf13/cobra"
)

func processCommand() *cobra.Command {
	var (
		mode     string
		strategy string
		input    string
		output   string
		image    string
		seed     int64
		strength float64
		decoy    bool
		mono     bool
	)
	cmd := &cobra.Command{
		Use:   "process",
		Short: "Process a video or audio file (strip or destroy modes)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if input == "" {
				return fmt.Errorf("--input is required")
			}
			var pmode pipeline.Mode
			switch mode {
			case "strip":
				pmode = pipeline.ModeStrip
			case "destroy":
				pmode = pipeline.ModeDestroy
			default:
				return fmt.Errorf("--mode must be strip or destroy")
			}
			if strength < 0 || strength > 1 {
				return fmt.Errorf("--strength must be between 0 and 1")
			}
			var strat dsp.DestroyStrategy
			if pmode == pipeline.ModeDestroy {
				switch strategy {
				case "auto":
					strat = dsp.StrategyAuto
				case "noise":
					strat = dsp.StrategyNoise
				case "warp":
					strat = dsp.StrategyWarp
				default:
					return fmt.Errorf("--strategy must be auto, warp or noise")
				}
			}
			res, err := pipeline.Process(cmd.Context(), pipeline.Options{
				Input:    input,
				Output:   output,
				Mode:     pmode,
				Strategy: strat,
				Image:    image,
				Seed:     seed,
				Strength: strength,
				Decoy:    decoy,
				Mono:     mono,
				Logger:   slog.Default(),
				OnProgress: func(p pipeline.Progress) {
					fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s: %s\n", p.Percent, p.Stage, p.Message)
				},
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s in %s\n", res.Output, res.Duration.Round(time.Millisecond))
			return err
		},
	}
	cmd.Flags().StringVarP(&input, "input", "i", "", "input video or audio path")
	cmd.Flags().StringVarP(&output, "output", "o", "", "output path (default: <input>_noppler.<ext>)")
	cmd.Flags().StringVar(&mode, "mode", "strip", "strip|destroy")
	cmd.Flags().StringVar(&strategy, "strategy", "auto", "destroy strategy: auto (speech kept, noise elsewhere) | warp | noise")
	cmd.Flags().StringVar(&image, "image", "", "override Docker runtime image")
	cmd.Flags().Int64Var(&seed, "seed", 0, "RNG seed for reproducible tests only (0 = fresh cryptographic randomness; a fixed seed makes output easier to analyse)")
	cmd.Flags().BoolVar(&decoy, "decoy", false, "add quiet, plausible but false Doppler passes (cars, propellers, helicopters)")
	cmd.Flags().BoolVar(&mono, "mono", true, "average channels to mono first so stereo time and level differences cannot give a bearing (--mono=false keeps stereo)")
	cmd.Flags().Float64Var(&strength, "strength", 0, "destroy strength 0-1 (0 = default 0.85)")
	_ = cmd.MarkFlagRequired("input")
	return cmd
}
