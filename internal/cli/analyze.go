package cli

import (
	"fmt"
	"io"
	"log/slog"
	"math"
	"path/filepath"

	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/spf13/cobra"
)

func analyzeCommand() *cobra.Command {
	var image string
	cmd := &cobra.Command{
		Use:   "analyze FILE...",
		Short: "Report the audio location cues noppler's detectors find in a file",
		Long: "analyze extracts a file's audio and reports what noppler's own detectors find:\n" +
			"Doppler passes (a moving source whose pitch bends as it goes by), steady tones,\n" +
			"mains hum, low-band energy and the difference between stereo channels. It\n" +
			"changes nothing. Run it on an original and on its processed copy to compare.\n\n" +
			"Finding nothing means these checks found nothing, not that the audio holds no\n" +
			"location cue. Audio is extracted with the Docker ffmpeg runtime.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var failed int
			for _, in := range args {
				res, err := pipeline.Analyze(cmd.Context(), pipeline.AnalyzeOptions{
					Input:  in,
					Image:  image,
					Logger: slog.Default(),
				})
				if err != nil {
					failed++
					fmt.Fprintf(cmd.ErrOrStderr(), "%s: %v\n", filepath.Base(in), err)
					continue
				}
				printAnalysis(cmd.OutOrStdout(), filepath.Base(res.Input), res.Audio)
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d files failed", failed, len(args))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&image, "image", "", "override Docker runtime image")
	return cmd
}

func printAnalysis(w io.Writer, name string, a dsp.Analysis) {
	fmt.Fprintf(w, "%s: %.1f s, %d Hz, %d channel(s)\n", name, a.Seconds, a.SampleRate, a.Channels)

	printNoise(w, a.Noise)
	printAircraft(w, a.Aircraft)

	if len(a.Passes) == 0 {
		fmt.Fprintln(w, "  Doppler passes: none found (traffic that only rumbles or whooshes has no pitch to follow; see vehicle or aircraft noise)")
	} else {
		possible := 0
		for _, p := range a.Passes {
			if p.Possible {
				possible++
			}
		}
		fmt.Fprintf(w, "  Doppler passes: %d found", len(a.Passes)-possible)
		if possible > 0 {
			fmt.Fprintf(w, ", %d possible (not confirmed, not counted)", possible)
		}
		fmt.Fprintln(w)
		for _, p := range a.Passes {
			fmt.Fprintf(w, "    closest at %.1f s: %s, %s, %d harmonics", p.ClosestSec, passGuess(p), passMotion(p), p.Harmonics)
			if p.FundamentalHz > 0 {
				fmt.Fprintf(w, " of %.0f Hz", p.FundamentalHz)
			}
			fmt.Fprintf(w, ", strength %.0f", p.Z)
			if p.DenseComb {
				fmt.Fprint(w, " (dense rotor comb; processing leaves it in place)")
			}
			fmt.Fprintln(w)
		}
	}

	if len(a.Lines) == 0 {
		fmt.Fprintln(w, "  Steady tones: none found")
	} else {
		fmt.Fprintf(w, "  Steady tones: %d found (rise over neighbouring frequencies, share of ~10 s stretches)\n", len(a.Lines))
		for _, l := range a.Lines {
			fmt.Fprintf(w, "    %7.1f Hz  %4.1f dB  %d of %d\n", l.Hz, l.DB, l.Segments, l.Of)
		}
	}

	if a.Mains.GridHz == 0 {
		fmt.Fprintln(w, "  Mains hum: none found")
	} else {
		fmt.Fprintf(w, "  Mains hum: %.0f Hz grid, harmonics %.1f dB above the gaps between them (%d compared)\n", a.Mains.GridHz, a.Mains.ExcessDB, a.Mains.Harmonics)
	}

	fmt.Fprintf(w, "  Band levels relative to speech (300-3400 Hz): below 40 Hz %s, 60-250 Hz %s, above 3.6 kHz %s\n",
		dbString(a.Bands.Below40DB), dbString(a.Bands.Low60to250DB), dbString(a.Bands.AboveSpeechDB))

	switch s := a.Stereo; {
	case s == nil:
		fmt.Fprintln(w, "  Stereo: single channel")
	case s.Identical:
		fmt.Fprintln(w, "  Stereo: channels identical (no delay or level difference to track)")
	default:
		fmt.Fprintf(w, "  Stereo: channels differ (correlation %.2f, level difference %.1f dB, delay varies by %.0f us); two microphones can give a bearing\n",
			s.Correlation, s.LevelDiffDB, s.LagSpreadUS)
	}
	fmt.Fprintln(w, "  These are noppler's own detectors. Finding nothing does not rule out other cues.")
}

// printNoise lists engine-like noise that has no pitch to follow. Swells
// are counted; rumbles are listed as possible.
func printNoise(w io.Writer, noise []dsp.NoiseFinding) {
	if len(noise) == 0 {
		fmt.Fprintln(w, "  Vehicle or aircraft noise: none found")
		return
	}
	swells := 0
	for _, e := range noise {
		if !e.Slow {
			swells++
		}
	}
	fmt.Fprintf(w, "  Vehicle or aircraft noise: %d found", swells)
	if r := len(noise) - swells; r > 0 {
		fmt.Fprintf(w, ", %d possible (not confirmed, not counted)", r)
	}
	fmt.Fprintln(w)
	for _, e := range noise {
		if e.Whole {
			fmt.Fprintf(w, "    whole recording (%.0f s): possibly an aircraft far off; the whole recording is deep and smooth with its highs faded, with no quieter stretch to compare it to (a fan, an appliance, rain, wind or thunder can sound the same)\n",
				e.ToSec)
			continue
		}
		if e.Slow && e.Distant {
			fmt.Fprintf(w, "    %.1f-%.1f s: possibly an aircraft far off; the low rumble stood %.0f dB over the quietest part for %.0f s, deep and smooth with its highs faded (rain, wind or thunder can sound the same)\n",
				e.FromSec, e.ToSec, e.RiseDB, e.ToSec-e.FromSec)
			continue
		}
		if e.Slow {
			fmt.Fprintf(w, "    %.1f-%.1f s: possible; the low rumble stood %.0f dB over the quietest part for %.0f s (an aircraft far off, traffic, wind or a machine)\n",
				e.FromSec, e.ToSec, e.RiseDB, e.ToSec-e.FromSec)
			continue
		}
		fmt.Fprintf(w, "    %.1f-%.1f s, loudest at %.1f s: vehicle or aircraft noise; rose %.0f dB and faded like something passing close\n",
			e.FromSec, e.ToSec, e.PeakSec, e.RiseDB)
	}
}

// printAircraft lists what the sound classifier hears as an aircraft. It
// judges what the sound is like, not where it came from, so every stretch
// is possible.
func printAircraft(w io.Writer, found []dsp.SoundFinding) {
	if len(found) == 0 {
		fmt.Fprintln(w, "  Sounds like an aircraft: none found")
		return
	}
	fmt.Fprintf(w, "  Sounds like an aircraft: %d possible (not confirmed, not counted)\n", len(found))
	for _, s := range found {
		fmt.Fprintf(w, "    %.1f-%.1f s, strongest at %.1f s: the sound classifier rated it %.0f%% aircraft", s.FromSec, s.ToSec, s.PeakSec, 100*s.Score)
		if s.Traffic {
			fmt.Fprint(w, " and at least as much road traffic")
		}
		fmt.Fprintln(w, " (it also mistakes some cars, trains and fans for aircraft)")
	}
}

func dbString(v float64) string {
	if math.IsInf(v, -1) || v < -90 {
		return "silent"
	}
	return fmt.Sprintf("%+.0f dB", v)
}

// passMotion states a pass's speed and distance as far as the curve pins
// them down.
func passMotion(p dsp.PassFinding) string {
	switch {
	case p.Voice:
		return "speed and distance unclear (its closest moment falls on speech-like syllables)"
	case p.Faint:
		return "speed and distance unclear (heard only below 400 Hz and too faint to tell from a voice)"
	case p.Weak:
		return "speed and distance unclear (a weak curve, under the bar for a confirmed pass; background noise sometimes lines up this well, so it is a best guess)"
	case p.Possible:
		return fmt.Sprintf("speed and distance unclear (pitch fell %.0f%% in %.1f s; a very fast pass, an engine dropping revs or a voice can all do that)", 100*p.PitchDrop, p.BendSec)
	case p.Partial:
		return "closest moment, speed and distance unclear (the recording holds only part of the pitch change)"
	case !p.SpeedClear:
		return "speed and distance unclear (many speeds fit the curve)"
	}
	out := "speed " + spanText(p.SpeedLoMS*3.6, p.SpeedHiMS*3.6, "km/h")
	if p.DistanceClear {
		return out + ", distance " + spanText(p.DistanceLoM, p.DistanceHiM, "m")
	}
	return out + ", distance unclear"
}

// spanText gives a range within 10 % as one "about" figure.
func spanText(lo, hi float64, unit string) string {
	if hi <= 1.1*lo || math.Round(lo) == math.Round(hi) {
		return fmt.Sprintf("about %.0f %s", (lo+hi)/2, unit)
	}
	return fmt.Sprintf("%.0f-%.0f %s", lo, hi, unit)
}

// passGuess names a pass's likely source; the guess comes from speed,
// distance and pitch, so it is hedged.
func passGuess(p dsp.PassFinding) string {
	name := map[dsp.PassKind]string{
		dsp.PassRoad:       "road vehicle",
		dsp.PassPropeller:  "propeller aircraft",
		dsp.PassJet:        "jet aircraft",
		dsp.PassHelicopter: "helicopter",
		dsp.PassAircraft:   "distant aircraft",
	}[p.Kind]
	switch {
	case p.Voice:
		return "probably a voice, not counted"
	case p.Possible:
		return "possible, not confirmed"
	case name == "":
		return "source unclear"
	case p.KindLikely:
		return "likely a " + name
	}
	return "possibly a " + name
}
