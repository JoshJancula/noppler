package dsp

import (
	"fmt"
	"math"
	"slices"
)

// stripRecheckRounds is how many times strip searches its own output again
// and removes the passes still found there. On 100 real vehicle clips the
// search still confirmed a pass on the output of 22 after one removal (14 at
// the pass's own time), 16 (9) with these rounds. Removing wider, 2 bins
// either side or 2 s past the window, left less on real clips but a trough
// or a refilled line the matrix attackers found
// (local/planning/2026-11-12-real-clips.md, strip and destroy checks).
const stripRecheckRounds = 3

// StripOptions configures hard speech-band isolation.
type StripOptions struct {
	// LowHz is the lower edge of the kept band (default 300).
	LowHz float64
	// HighHz is the upper edge of the kept band (default 3400).
	HighHz  float64
	FFTSize int
	Hop     int
	// KeepTonal turns off every detection-driven removal inside the kept band:
	// long steady lines (propeller, rotor, mains harmonics) at both
	// resolutions, the Doppler pass search and removal, and the
	// ground-reflection fill. Removal is on by default.
	KeepTonal bool
	// TonalSeconds is how long a line must persist to be removed (default 1).
	TonalSeconds float64
	// Downmix averages all channels to mono first, removing inter-channel
	// time/level cues that can indicate bearing.
	Downmix bool
	// Bed adds the noise bed: steady noise over the kept band at the
	// recording's own quiet level, to bury what removal leaves. Off by
	// default: on 100 real vehicle clips it made no difference to what the
	// search still finds, and on a quiet recorded clip it raised the
	// floor 2 dB and the report then confirmed two passes that were not
	// there.
	Bed bool
	// BedDB is the bed's level against that quiet level (default 0).
	BedDB float64
	// Wobble bends every frequency slowly and randomly by about
	// WobblePercent after removal, to move what removal leaves off a pass's
	// curve. Off by default: before the steady-line pass it hid steady lines
	// from it (a short car scene's receding harmonic stayed 7.6 dB over the
	// floor), and after it, it bent leftover lines into curves the search
	// fits (wobble.go).
	Wobble bool
	// WobblePercent is the wobble's peak frequency deviation (default 1.5).
	WobblePercent float64
	// Decoy adds false passes inside the kept band (see DestroyOptions).
	Decoy bool
	// Seed is for reproducible tests only; 0 uses crypto/rand.
	Seed int64
}

func (o *StripOptions) defaults() {
	if o.LowHz <= 0 {
		o.LowHz = 300
	}
	if o.HighHz <= 0 {
		o.HighHz = 3400
	}
	if o.FFTSize <= 0 {
		o.FFTSize = 2048
	}
	if o.Hop <= 0 {
		o.Hop = o.FFTSize / 4
	}
	if o.WobblePercent <= 0 {
		o.WobblePercent = wobbleDefaultPercent
	}
}

// Strip hard-zeros spectral content outside [LowHz, HighHz], after removing
// Doppler passes and long steady lines inside it, then fills the
// ground-reflection ripple. Soft attenuation is intentionally avoided so muted
// bands cannot be boosted back. Wobble, Bed and Decoy (all off by default)
// bend every frequency slightly, lay a noise bed over the kept band and add
// false passes.
func Strip(in PCM, opt StripOptions) (PCM, error) {
	if err := in.validate(); err != nil {
		return PCM{}, err
	}
	opt.defaults()
	if opt.HighHz <= opt.LowHz {
		return PCM{}, fmt.Errorf("dsp: HighHz must be greater than LowHz")
	}
	fftSize, hop := stftGeometry(opt.FFTSize, opt.Hop)
	rate := in.SampleRate
	loBin := freqToBin(opt.LowHz, fftSize, rate)
	hiBin := freqToBin(opt.HighHz, fftSize, rate)
	master := source{newRNG(opt.Seed)}
	// The decoys have their own stream, so they do not shift the others.
	decoyRNG := master.sub()

	out := PCM{SampleRate: rate, Channels: in.Channels, Samples: make([]float64, len(in.Samples))}
	src := make([]float64, in.frames())
	// rounds holds the passes removed in each round, found on the first
	// channel and removed in the same order from every channel.
	var rounds [][]dopGuess
	var voices *voiceVeto
	// After a downmix every channel holds the same signal: process one and
	// copy it, which also keeps the channels identical (independent noise
	// fills would differ slightly between them).
	chans := in.Channels
	if opt.Downmix {
		chans = 1
	}
	// The wobble is applied after removal (it would hide passes from the
	// search too) and before the band edges are cut, which it would
	// otherwise move. Every channel follows the same path.
	var wobble *wobblePath
	if opt.Wobble {
		w := newWobblePath(master.sub(), opt.WobblePercent)
		wobble = &w
	}
	for c := 0; c < chans; c++ {
		if opt.Downmix {
			extractMean(in, src)
		} else {
			extractChannel(in, c, src)
		}
		rng := master.sub()
		var tm *tonalMap
		if !opt.KeepTonal {
			if voices == nil {
				voices = newVoiceVeto(src, rate)
			}
			cleanFine(src, rate, opt.LowHz, opt.HighHz, opt.TonalSeconds, voices, rng)
			// One search serves every channel: they hear the same sources,
			// and with Downmix they are identical.
			if c == 0 {
				passes := findPasses(src, rate, opt.LowHz, opt.HighHz)
				passes = append(passes, rotorPasses(src, rate, opt.HighHz, passes)...)
				passes = withSlow(passes, slowPasses(src, rate, passes, false), float64(len(src))/float64(rate))
				passes = voices.filter(passes)
				removePasses(src, rate, opt.HighHz, passes, true)
				rounds = append(rounds, passes)
				// Check and repeat: one removal can leave part of a curve (a
				// fit slightly off, a harmonic it missed) that the search
				// still confirms on the output.
				for range stripRecheckRounds {
					more := voices.filter(findPasses(src, rate, opt.LowHz, opt.HighHz))
					if len(more) == 0 {
						break
					}
					removePasses(src, rate, opt.HighHz, more, true)
					rounds = append(rounds, more)
				}
			} else {
				for _, passes := range rounds {
					removePasses(src, rate, opt.HighHz, passes, true)
				}
			}
		}
		if wobble != nil {
			wobble.apply(src, rate)
		}
		if !opt.KeepTonal {
			tm = detectTonal(src, rate, fftSize, hop, loBin, hiBin, opt.TonalSeconds, shortRules)
			voices.spare(tm, fftSize, hop, rate)
		}
		bedRNG := master.sub()
		var bed []float64
		if opt.Bed {
			bed = bedShape(src, fftSize, hop, loBin, hiBin, rate)
		}
		stftProcess(src, out.Samples, c, in.Channels, fftSize, hop, func(spec []complex128, f int) {
			nyq := len(spec) / 2
			fillTonal(spec, tm.bins(f), hop, rng)
			if bed != nil {
				addBed(spec, bed, loBin, bedGain(opt.BedDB), bedRNG)
			}
			for b := 0; b <= nyq; b++ {
				if b >= loBin && b <= hiBin {
					continue
				}
				spec[b] = 0
				if b > 0 && b < nyq {
					spec[len(spec)-b] = 0
				}
			}
		})
	}
	if !opt.KeepTonal {
		addAll(out, fringeFill(channel(out, 0), rate, opt.LowHz, opt.LowHz, opt.HighHz, master.sub()))
	}
	if opt.Decoy {
		ch := channel(out, 0)
		floor := decoyFloor{bedLevels(ch, fftSize, hop, loBin, hiBin, 0.5), loBin, fftSize, rate}
		decoy := decoys(decoyRNG, len(ch), rate, opt.LowHz, opt.HighHz, floor, removedLike(rounds))
		for c := range chans {
			for i, d := range decoy {
				out.Samples[i*in.Channels+c] += d
			}
		}
	}
	if opt.Downmix {
		copyFirstChannel(out)
	}
	return out, nil
}

// rotorPasses are the dense combs (a helicopter's rotor) a search from
// dopSearchLowHz to hiHz finds. Strip's own search starts at its band edge:
// only a rotor's faint top harmonics reach the kept band, and from 300 Hz no
// search found the matrix helicopter. Starting every search there instead
// let the loud low band drown the passes above it (a matrix jet's true
// curve scored 0.76 against 0.29 on the control after strip, 0.32 from
// 300 Hz), so only the combs are taken from it, and none that the main
// search found already (found): a car can read as a comb at half its rate,
// and removing it twice put two refills on its curve.
func rotorPasses(src []float64, rate int, hiHz float64, found []dopGuess) []dopGuess {
	var out []dopGuess
	for _, g := range findPasses(src, rate, dopSearchLowHz, hiHz) {
		known := slices.ContainsFunc(found, func(f dopGuess) bool {
			return math.Abs(g.t0-f.t0) < 1.5 && math.Abs(math.Log(g.beta/f.beta)) < 0.3
		})
		if g.denseComb() && !known {
			out = append(out, g)
		}
	}
	return out
}
