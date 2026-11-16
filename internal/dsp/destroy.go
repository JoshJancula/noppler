package dsp

import (
	"fmt"
	"math"
	"sort"
)

// DestroyStrategy selects how low-band continuity is broken.
type DestroyStrategy string

const (
	// StrategyNoise replaces the low band with newly synthesized noise. Nothing
	// of the original fine structure is kept, so there is no keyed transform
	// to invert and no ridge for a tracker to follow.
	StrategyNoise DestroyStrategy = "noise"
	// StrategyWarp keeps the low band's non-tonal content but bends it along a
	// slow, off-centre frequency trajectory (seconds long, several percent
	// deep, like a real Doppler shift) over a noise bed.
	StrategyWarp DestroyStrategy = "warp"
)

// Constants below are tuning knobs, not hidden behaviour: see destroy.go docs.
const (
	envelopeSeconds = 4.0 // smoothing of the replacement level
	envelopeClipDB  = 4.0 // replacement level stays within ±this of the file median
	destroyMinHz    = 40  // tonal-line search starts here
	medianRayleigh  = 1.1774
	decoyRatio      = 6.0 // decoy's strongest harmonic over the band's quiet level
	speedOfSound    = 343.0
	lineMargin      = 2 // bins beyond a removed line excluded from level estimates
)

// destroyRecheckRounds is how many times destroy searches its own output
// again and redoes the removal with the passes still found there. On 100
// real vehicle clips one removal left a confirmable pass in 25 (11 at the
// pass's own time), these rounds 8 (5). Searching again before the band is
// replaced, as strip does, barely helped (22, 10): the replacement changes
// what the search sees (local/planning/2026-11-12-real-clips.md, destroy
// check).
const destroyRecheckRounds = 3

// DestroyOptions configures low-band curve destruction.
type DestroyOptions struct {
	Strategy DestroyStrategy
	// LowHz / HighHz bound the replaced band (default 50–500). Content below
	// LowHz is hard-zeroed.
	LowHz   float64
	HighHz  float64
	FFTSize int
	Hop     int
	// Strength in (0, 1] (default 0.85) scales the replacement level and the
	// depth of the warp trajectory. The band is always fully replaced; it is
	// never mixed back with the original.
	Strength float64
	// KeepTonal disables removal of long steady lines anywhere in the spectrum.
	KeepTonal bool
	// TonalSeconds is how long a line must persist to be removed (default 1).
	TonalSeconds float64
	// Downmix averages channels to mono first (removes inter-channel cues).
	Downmix bool
	// Decoy adds false passes (decoy.go): cars, propellers and helicopters
	// at random moments and near each removed pass.
	Decoy bool
	// Bed adds the noise bed over the band kept above HighHz (see
	// StripOptions.Bed).
	Bed bool
	// BedDB is the bed's level against the recording's quiet level (default 0).
	BedDB float64
	// Wobble and WobblePercent: see StripOptions. Decoys are added after
	// it, so they follow clean Doppler curves.
	Wobble        bool
	WobblePercent float64
	// Seed 0 (the default) draws fresh randomness from crypto/rand for every
	// run. A non-zero seed is 64 bits at most and is for reproducible tests;
	// never log, store or reuse it for real output.
	Seed int64
}

func (o *DestroyOptions) defaults() {
	if o.Strategy == "" {
		o.Strategy = StrategyNoise
	}
	if o.LowHz <= 0 {
		o.LowHz = 50
	}
	if o.HighHz <= 0 {
		o.HighHz = 500
	}
	if o.FFTSize <= 0 {
		o.FFTSize = 2048
	}
	if o.Hop <= 0 {
		o.Hop = o.FFTSize / 4
	}
	if o.Strength <= 0 {
		o.Strength = 0.85
	}
	if o.Strength > 1 {
		o.Strength = 1
	}
	if o.WobblePercent <= 0 {
		o.WobblePercent = wobbleDefaultPercent
	}
}

// Destroy breaks the continuity of low-frequency curves.
//
// Per channel it (1) removes Doppler passes, bends every frequency slightly
// (the wobble) and removes long steady spectral lines across the whole
// spectrum, at two resolutions, (2) clears everything below LowHz and replaces
// the low band, (3) lays a noise bed over the band kept above HighHz.
// Passes the search still finds on the output are removed in a further
// round; then, with Decoy, false passes are added.
// Channels are treated independently, so the replaced band is decorrelated
// between channels.
func Destroy(in PCM, opt DestroyOptions) (PCM, error) {
	if err := in.validate(); err != nil {
		return PCM{}, err
	}
	opt.defaults()
	if opt.HighHz <= opt.LowHz {
		return PCM{}, fmt.Errorf("dsp: HighHz must be greater than LowHz")
	}
	if opt.Strategy != StrategyNoise && opt.Strategy != StrategyWarp {
		return PCM{}, fmt.Errorf("dsp: unknown destroy strategy %q", opt.Strategy)
	}
	fftSize, hop := stftGeometry(opt.FFTSize, opt.Hop)
	rate := in.SampleRate
	n := in.frames()
	loBin := freqToBin(opt.LowHz, fftSize, rate)
	hiBin := freqToBin(opt.HighHz, fftSize, rate)
	if loBin < 1 {
		loBin = 1
	}
	nbins := fftSize/2 + 1
	if hiBin >= nbins-1 {
		hiBin = nbins - 2
	}
	if hiBin < loBin {
		return PCM{}, fmt.Errorf("dsp: band is outside the representable range")
	}
	shape := bandShape(loBin, hiBin, fftSize, rate)
	master := source{newRNG(opt.Seed)}
	// The decoy has its own stream so its parameters do not depend on how
	// much randomness the line removal consumed.
	decoyRNG := master.sub()

	out := PCM{SampleRate: rate, Channels: in.Channels, Samples: make([]float64, len(in.Samples))}
	src := make([]float64, n)
	orig := make([]complex128, fftSize)
	// rounds holds the passes removed: the first search's, then those found
	// again on channel 0's output. Every channel removes them all.
	var rounds [][]dopGuess
	top := math.Min(dopDestroyTopHz, float64(rate)/2-100)
	searchLo := math.Min(opt.HighHz, dopDestroyLowHz)

	// The wobble follows removal and comes before the steady-line pass, as
	// in strip: applied to the finished output it bent the steady lines left
	// there into curves the search fits (100 real vehicle clips: a pass
	// still found on 12, 7 without the wobble). Every channel follows one
	// path.
	var wobble *wobblePath
	if opt.Wobble {
		w := newWobblePath(master.sub(), opt.WobblePercent)
		wobble = &w
	}
	process := func(c int, rng source) {
		if opt.Downmix {
			extractMean(in, src)
		} else {
			extractChannel(in, c, src)
		}
		var tm *tonalMap
		if !opt.KeepTonal {
			// The search runs before the steady-line pass here. That pass
			// starts at 40 Hz, sees an engine's low harmonics and completes
			// its family at the fixed rest pitches, which notches every
			// curve exactly at closest approach and can sink the pass below
			// the search's threshold. Steady lines do not bend, so the
			// search passes over them. It starts where strip's does even
			// though destroy replaces the band below HighHz: a car's lower
			// harmonics are what make its pass stand out, and its upper ones,
			// which destroy keeps, are too few at the band edge to find
			// alone. One search serves every channel.
			if rounds == nil {
				passes := findPasses(src, rate, searchLo, top)
				rounds = [][]dopGuess{withSlow(passes, slowPasses(src, rate, passes, false), float64(len(src))/float64(rate))}
			}
			cleanFine(src, rate, destroyMinHz, float64(rate)/2, opt.TonalSeconds, rng)
			// A found harmonic's approach can rise above the search band.
			for _, r := range rounds {
				removePasses(src, rate, float64(rate)/2-100, r)
			}
		}
		if wobble != nil {
			wobble.apply(src, rate)
		}
		if !opt.KeepTonal {
			tm = detectTonal(src, rate, fftSize, hop, freqToBin(destroyMinHz, fftSize, rate), nbins-3, opt.TonalSeconds, shortRules)
		}
		env, _ := replacementLevels(src, fftSize, hop, rate, loBin, hiBin, tm)
		gain := (0.5 + 0.5*opt.Strength) / medianRayleigh
		warp := newWarpPath(rng, opt.Strength)

		bedRNG := rng.sub()
		var bed []float64
		if opt.Bed && hiBin+1 <= nbins-2 {
			bed = bedShape(src, fftSize, hop, hiBin+1, nbins-2, rate)
		}

		stftProcess(src, out.Samples, c, in.Channels, fftSize, hop, func(spec []complex128, f int) {
			fillTonal(spec, tm.bins(f), hop, rng)
			if bed != nil {
				addBed(spec, bed, hiBin+1, bedGain(opt.BedDB), bedRNG)
			}
			// Below the band is cleared outright: helicopter main rotors and
			// large propellers put their fundamental at 10–40 Hz.
			for b := 0; b < loBin; b++ {
				spec[b] = 0
				if b > 0 {
					spec[len(spec)-b] = 0
				}
			}
			level := env[f] * gain
			switch opt.Strategy {
			case StrategyNoise:
				for b := loBin; b <= hiBin; b++ {
					v := complex(level*shape[b-loBin]*rng.rayleigh(), 0) * rng.phasor()
					spec[b] = v
					spec[len(spec)-b] = complex(real(v), -imag(v))
				}
			case StrategyWarp:
				copy(orig, spec)
				scale := warp.at(float64(f*hop-frameOffset(fftSize, hop)) / float64(rate))
				for b := loBin; b <= hiBin; b++ {
					w := warped(orig, float64(b)/scale, nbins) * rng.phasor()
					w *= complex(0.5+0.5*rng.float(), 0) // levels near the band's own
					bed := complex(0.5*level*shape[b-loBin]*rng.rayleigh(), 0) * rng.phasor()
					v := w + bed
					spec[b] = v
					spec[len(spec)-b] = complex(real(v), -imag(v))
				}
			}
		})
	}

	// After a downmix every channel holds the same signal: process one and
	// copy it, which also keeps the channels identical (independent noise
	// fills would differ slightly between them).
	chans := in.Channels
	if opt.Downmix {
		chans = 1
	}
	process(0, master.sub())
	if !opt.KeepTonal {
		// Check and repeat: the search runs again on the finished output
		// (before any decoy) and, while it still finds a pass, channel 0 is
		// redone from the input with those passes removed too.
		ch := make([]float64, n)
		for range destroyRecheckRounds {
			extractChannel(out, 0, ch)
			// Searched as the wobble left it, the voice's harmonics bend
			// like passes and were removed (natural speech kept 0.82 of its
			// level above the band, 1.00 without the wobble).
			if wobble != nil {
				wobble.undo(ch, rate)
			}
			more := findPasses(ch, rate, searchLo, top)
			if len(more) == 0 {
				break
			}
			rounds = append(rounds, more)
			process(0, master.sub())
		}
	}
	for c := 1; c < chans; c++ {
		process(c, master.sub())
	}
	if opt.Decoy {
		extractChannel(out, 0, src)
		lo := freqToBin(opt.LowHz, fftSize, rate)
		floor := decoyFloor{bedLevels(src, fftSize, hop, lo, freqToBin(top, fftSize, rate), 0.5), lo, fftSize, rate}
		decoy := decoys(decoyRNG, n, rate, opt.LowHz, top, floor, removedLike(rounds))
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

// warped returns the magnitude of the spectrum at fractional bin src, keeping
// the nearer bin's phase (linear interpolation of complex values would cancel
// across a phase step).
func warped(spec []complex128, src float64, nbins int) complex128 {
	if src < 1 {
		src = 1
	}
	if src > float64(nbins-2) {
		src = float64(nbins - 2)
	}
	i0 := int(math.Floor(src))
	frac := src - float64(i0)
	a, b := spec[i0], spec[i0+1]
	mag := math.Hypot(real(a), imag(a))*(1-frac) + math.Hypot(real(b), imag(b))*frac
	near := a
	if frac >= 0.5 {
		near = b
	}
	if m := math.Hypot(real(near), imag(near)); m > 0 {
		return complex(real(near)/m*mag, imag(near)/m*mag)
	}
	return complex(mag, 0)
}

// bandShape is a gentle 1/sqrt(f) tilt over [loBin, hiBin], normalised so its
// median is 1; ambient low-frequency noise is pinkish, not flat.
func bandShape(loBin, hiBin, fftSize, rate int) []float64 {
	s := make([]float64, hiBin-loBin+1)
	for i := range s {
		s[i] = 1 / math.Sqrt(math.Max(binFreq(loBin+i, fftSize, rate), 1))
	}
	tmp := append([]float64(nil), s...)
	sort.Float64s(tmp)
	med := tmp[len(tmp)/2]
	for i := range s {
		s[i] /= med
	}
	return s
}

// replacementLevels returns, per STFT frame, the median bin magnitude to
// synthesize in the replaced band, and the file-wide median. The per-frame
// median ignores a handful of strong bins, so a tone does not set the level.
// The level is then smoothed over seconds and clamped near the global median
// so the loudness of a pass-by is not carried across.
func replacementLevels(src []float64, fftSize, hop, rate, loBin, hiBin int, tm *tonalMap) ([]float64, float64) {
	frames := frameCount(len(src), fftSize, hop)
	lv := make([]float64, frames)
	buf := make([]float64, 0, hiBin-loBin+1)
	nbins := fftSize/2 + 1
	stftAnalyze(src, fftSize, hop, func(f int, spec []complex128) {
		buf = buf[:0]
		var spans [][2]int
		if lines := tm.bins(f); len(lines) > 0 {
			// Bins under a detected line's skirts would make the replacement
			// level follow how loud the line was.
			spans, _ = lineSpans(binMags(spec, nbins), lines)
		}
	bins:
		for b := loBin; b <= hiBin; b++ {
			for _, sp := range spans {
				if b >= sp[0]-lineMargin && b <= sp[1]+lineMargin {
					continue bins
				}
			}
			buf = append(buf, math.Hypot(real(spec[b]), imag(spec[b])))
		}
		if len(buf) == 0 {
			if f > 0 {
				lv[f] = lv[f-1]
			}
			return
		}
		sort.Float64s(buf)
		lv[f] = buf[len(buf)/2]
	})
	if frames == 0 {
		return lv, 0
	}
	sorted := append([]float64(nil), lv...)
	sort.Float64s(sorted)
	global := sorted[len(sorted)/2]

	alpha := 1 - math.Exp(-float64(hop)/(envelopeSeconds*float64(rate)))
	fwd := make([]float64, frames)
	// Seed both smoothing passes with the file median, not the first and last
	// frames: those are mostly padding, or hold the splatter of a sound cut off
	// by the start or end of the recording, and would set the level of a whole
	// short clip.
	acc := global
	for i, v := range lv {
		acc += alpha * (v - acc)
		fwd[i] = acc
	}
	acc = global
	lim := math.Pow(10, envelopeClipDB/20)
	for i := frames - 1; i >= 0; i-- {
		acc += alpha * (lv[i] - acc)
		lv[i] = math.Min(math.Max((fwd[i]+acc)/2, global/lim), global*lim)
	}
	return lv, global
}

// warpPath is a slow, random, off-centre frequency scale trajectory.
type warpPath struct {
	offset float64
	amp    [3]float64
	freq   [3]float64 // Hz (cycles per second)
	phase  [3]float64
}

func newWarpPath(rng source, strength float64) warpPath {
	w := warpPath{offset: rng.signed() * 0.03 * strength}
	for i := range w.amp {
		w.amp[i] = (0.5 + 0.5*rng.float()) * 0.035 * strength
		period := 0.3 + 2.2*rng.float() // 0.3–2.5 s
		w.freq[i] = 1 / period
		w.phase[i] = rng.float() * 2 * math.Pi
	}
	return w
}

func (w warpPath) at(t float64) float64 {
	s := 1 + w.offset
	for i := range w.amp {
		s += w.amp[i] * math.Sin(2*math.Pi*w.freq[i]*t+w.phase[i])
	}
	return s
}
