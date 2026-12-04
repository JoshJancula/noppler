package dsp

import (
	"fmt"
	"math"
	"slices"
)

// DestroyStrategy selects how low-band continuity is broken.
type DestroyStrategy string

const (
	// StrategyNoise replaces the low band with newly synthesized noise. Nothing
	// of the original fine structure is kept, so there is no keyed transform
	// to invert and no ridge for a tracker to follow. A voice loses its pitch
	// and the bottom of its vowels with it, and sounds rough.
	StrategyNoise DestroyStrategy = "noise"
	// StrategyWarp keeps the low band's non-tonal content but bends it along a
	// slow, off-centre frequency trajectory (seconds long, several percent
	// deep, like a real Doppler shift) over a noise bed. A voice bent that
	// little still sounds like itself, but a steady line the removal missed
	// still peaks in a time average, and a removed pass's refill can leave
	// its curve emptier than its surroundings.
	StrategyWarp DestroyStrategy = "warp"
	// StrategyAuto (the default) keeps the voice's own bins (destroyVoiceKeep)
	// where a learned classifier hears speech and no vehicle, removing only
	// what was detected there (passes, steady lines, ground reflection), and
	// replaces the rest of the band with noise, crossfading over
	// destroyAutoFadeSec. Below voiceFloorHz it is noise throughout. Warp under
	// speech cost the voice 6-9 dB in 80-500 Hz on real speech clips (its
	// random phase per frame partly cancels across overlapping frames); a pass
	// under a voice that detection misses is left in only where it is as loud
	// as the voice.
	StrategyAuto DestroyStrategy = "auto"
)

// The band is kept for destroyAutoHoldSec around any moment the classifier
// hears speech (see speechShare). Its score dips between words and at clip edges; with a
// shorter hold, noise reached voiced audio (up to 42% of one real speech
// clip) and the pauses between sentences. 1.5 s covered every voiced frame
// of 12 real speech clips and left 21% of 36 aircraft clips untreated
// (15% with +-0.5 s).
const (
	destroyAutoHoldSec = 1.5
	destroyAutoFadeSec = 1.0
)

// destroyVoiceKeep: under speech, auto keeps only the bins standing this far
// (12 dB) over the band's ambient level, the voice's own harmonics; the
// quieter bins between them, where a faint pass hides, get the noise. On the
// quick real-clip set, vehicle clips still confirming a pass after auto fell
// from 29 to 23 of 150, and speech kept 0.73 of its 80-500 Hz energy
// (median) instead of 0.81.
const destroyVoiceKeep = 3.98

// Constants below are tuning knobs, not hidden behaviour: see destroy.go docs.
const (
	destroyMinHz    = 40 // tonal-line search starts here
	medianRayleigh  = 1.1774
	decoyRatio      = 6.0 // decoy's strongest harmonic over the band's quiet level
	speedOfSound    = 343.0
	lineMargin      = 2   // bins beyond a removed line excluded from level estimates
	envelopeSeconds = 4.0 // smoothing of the replacement level
	envelopeClipDB  = 4.0 // replacement level stays within ±this of the file median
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
	// depth of the warp trajectory. Where it is replaced, the band is fully
	// replaced, never mixed back with the original.
	Strength float64
	// KeepTonal turns off every detection-driven removal: long steady lines
	// anywhere in the spectrum, the Doppler pass search and removal, and the
	// ground-reflection fill. Without the classifier those need, the noise
	// strategy's fill is synthetic noise, not the recording's own background.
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
		o.Strategy = StrategyAuto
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
// Per channel it (1) removes Doppler passes and long steady spectral lines
// across the whole spectrum, at two resolutions, (2) clears everything below
// LowHz and replaces the low band (Strategy). Passes the search still finds on
// the output are removed in further rounds, then the ground-reflection ripple
// is filled. Wobble, Bed and Decoy (all off by default) bend every frequency
// slightly, lay a noise bed over the band kept above HighHz and add false
// passes.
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
	if opt.Strategy != StrategyNoise && opt.Strategy != StrategyWarp && opt.Strategy != StrategyAuto {
		return PCM{}, fmt.Errorf("dsp: unknown destroy strategy %q", opt.Strategy)
	}
	fftSize, hop := stftGeometry(opt.FFTSize, opt.Hop)
	rate := in.SampleRate
	n := in.frames()
	nbins := fftSize/2 + 1
	loBin := max(1, freqToBin(opt.LowHz, fftSize, rate))
	hiBin := min(nbins-2, freqToBin(opt.HighHz, fftSize, rate))
	if hiBin < loBin {
		return PCM{}, fmt.Errorf("dsp: band is outside the representable range")
	}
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
	var voices *voiceVeto
	top := math.Min(dopDestroyTopHz, float64(rate)/2-100)
	searchLo := math.Min(opt.HighHz, dopDestroyLowHz)

	// The wobble follows removal and comes before the steady-line pass, as
	// in strip: applied to the finished output it bent the steady lines left
	// there into curves the search fits (100 real vehicle clips: a pass
	// still found on 12, 7 without the wobble). Every channel follows one
	// path.
	var wobble *wobblePath
	if opt.Wobble {
		wobble = newWobblePath(master.sub(), opt.WobblePercent)
	}
	process := func(c int, rng source) {
		// Each consumer draws from its own stream. Shared, the warp path and the
		// fills drew differently whenever the removal before them used more or
		// less randomness, so the same background came out differently with and
		// without a source elsewhere in the file.
		fineRNG, texRNG, warpRNG, bedRNG, toneRNG := rng.sub(), rng.sub(), rng.sub(), rng.sub(), rng.sub()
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
			if voices == nil {
				voices = newVoiceVeto(src, rate)
			}
			if rounds == nil {
				passes := findPasses(src, rate, searchLo, top)
				rounds = [][]dopGuess{voices.filter(withSlow(passes, slowPasses(src, rate, passes, false), float64(len(src))/float64(rate)))}
			}
			cleanFine(src, rate, destroyMinHz, float64(rate)/2, opt.TonalSeconds, voices, fineRNG)
			// A found harmonic's approach can rise above the search band.
			for _, r := range rounds {
				removePasses(src, rate, float64(rate)/2-100, r, false)
			}
		}
		if wobble != nil {
			wobble.apply(src, rate)
		}
		if !opt.KeepTonal {
			tm = detectTonal(src, rate, fftSize, hop, freqToBin(destroyMinHz, fftSize, rate), nbins-3, opt.TonalSeconds, shortRules)
			voices.spare(tm, fftSize, hop, rate)
		}
		var share []float64 // warp's share per frame, for StrategyAuto
		if opt.Strategy == StrategyAuto {
			if voices == nil {
				voices = newVoiceVeto(src, rate)
			}
			share = voices.speechShare(frameCount(n, fftSize, hop), fftSize, hop, rate, destroyAutoHoldSec, destroyAutoFadeSec)
			keepLowLines(tm, share, freqToBin(voiceFloorHz, fftSize, rate))
		}
		env, global, shape, band := replacementLevels(src, fftSize, hop, rate, loBin, hiBin, tm)
		var tex *texture
		if opt.Strategy != StrategyWarp && voices != nil {
			frameSec := func(f int) float64 { return float64(f*hop-frameOffset(fftSize, hop)+fftSize/2) / float64(rate) }
			tex = newTexture(band, hiBin-loBin+1, env, shape, func(f int) bool {
				if env[f] > global || (share != nil && share[f] > 0) {
					return false
				}
				speech, vehicle := voices.levels(frameSec(f), voiceFrameSec)
				return speech <= voiceSpeechMin && vehicle < voiceVehicleMax
			}, rate, hop, texRNG)
		}
		fill := make([]float64, hiBin-loBin+1)
		// Random phase per frame adds incoherently on overlap-add, fftSize/hop
		// times weaker in power than the coherent sound it replaces (see
		// fillTonal). Without this the band came out 7 dB under the original
		// on white noise, and warp took that out of a voice's low end.
		ola := math.Sqrt(float64(fftSize) / float64(hop))
		gain := (0.5 + 0.5*opt.Strength) / medianRayleigh * ola
		texGain := (0.5 + 0.5*opt.Strength) * ola
		warp := newWarpPath(warpRNG, opt.Strength)
		// Auto keeps the band under speech only from the lowest voice pitch
		// up; a drone or rumble below it went through untouched.
		voiceBin := freqToBin(voiceFloorHz, fftSize, rate)

		var bed []float64
		if opt.Bed && hiBin+1 <= nbins-2 {
			bed = bedShape(src, fftSize, hop, hiBin+1, nbins-2, rate)
		}

		stftProcess(src, out.Samples, c, in.Channels, fftSize, hop, func(spec []complex128, f int) {
			fillTonal(spec, tm.bins(f), hop, toneRNG)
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
			copy(orig, spec)
			level := env[f] * gain
			noise := func(b int) complex128 {
				return complex(level*shape[b-loBin]*rng.rayleigh(), 0) * rng.phasor()
			}
			if tex != nil {
				tex.frame(f, fill)
				rnd := noise
				noise = func(b int) complex128 {
					if m := fill[b-loBin]; !math.IsNaN(m) {
						return complex(m*texGain, 0) * rng.phasor()
					}
					return rnd(b)
				}
			}
			scale := warp.at(float64(f*hop-frameOffset(fftSize, hop)) / float64(rate))
			bent := func(b int) complex128 {
				w := warped(orig, float64(b)/scale, nbins) * rng.phasor()
				w *= complex(ola*(0.5+0.5*rng.float()), 0) // levels near the band's own
				return w + complex(0.5*level*shape[b-loBin]*rng.rayleigh(), 0)*rng.phasor()
			}
			voiced := func(b int) bool {
				m := math.Hypot(real(orig[b]), imag(orig[b]))
				return m > destroyVoiceKeep*env[f]*shape[b-loBin]
			}
			for b := loBin; b <= hiBin; b++ {
				var v complex128
				switch {
				case opt.Strategy == StrategyNoise:
					v = noise(b)
				case opt.Strategy == StrategyWarp:
					v = bent(b)
				case b < voiceBin || share[f] <= 0 || !voiced(b):
					v = noise(b)
				case share[f] >= 1:
					v = orig[b]
				default:
					v = complex(share[f], 0)*orig[b] + complex(1-share[f], 0)*noise(b)
				}
				spec[b] = v
				spec[len(spec)-b] = complex(real(v), -imag(v))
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
			more := voices.filter(findPasses(ch, rate, searchLo, top))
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
	if !opt.KeepTonal {
		extractChannel(out, 0, src)
		addAll(out, fringeFill(src, rate, opt.LowHz, opt.HighHz, float64(rate)/2, master.sub()))
	}
	if opt.Decoy {
		extractChannel(out, 0, src)
		lo := freqToBin(opt.LowHz, fftSize, rate)
		floor := decoyFloor{quantileLevels(src, fftSize, hop, lo, freqToBin(top, fftSize, rate), 0.5), lo, fftSize, rate}
		addAll(out, decoys(decoyRNG, n, rate, opt.LowHz, top, floor, removedLike(rounds)))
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
	src = min(max(src, 1), float64(nbins-2))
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
// median is 1: the fallback when the recording is too short to measure its
// own shape.
func bandShape(loBin, hiBin, fftSize, rate int) []float64 {
	s := make([]float64, hiBin-loBin+1)
	for i := range s {
		s[i] = 1 / math.Sqrt(math.Max(binFreq(loBin+i, fftSize, rate), 1))
	}
	med := median(slices.Clone(s))
	for i := range s {
		s[i] /= med
	}
	return s
}

// ambientShape is the band's typical spectral shape over the whole file,
// normalised to median 1: per bin, the median over frames of its magnitude
// against the frame's median, then a 5-bin running median and a 3-bin mean
// in log magnitude so a single-bin line the removal missed does not stand out
// in a long average. A fixed 1/sqrt(f) tilt left real outdoor rumble, whose
// energy sits in the lowest bins, 14-20 dB short, the band audibly dropped
// out between voiced stretches and the classifier heard the fill as an
// aircraft. One shape for the whole file carries nothing that moves.
func ambientShape(mags []float32, frames, width, loBin, hiBin, fftSize, rate int) []float64 {
	cols := make([][]float64, width)
	row := make([]float64, 0, width)
	for f := range frames {
		row = row[:0]
		for _, m := range mags[f*width : (f+1)*width] {
			if !math.IsNaN(float64(m)) && m > 0 {
				row = append(row, float64(m))
			}
		}
		if len(row) < width/2 {
			continue
		}
		med := median(row)
		for i, m := range mags[f*width : (f+1)*width] {
			if !math.IsNaN(float64(m)) && m > 0 {
				cols[i] = append(cols[i], math.Log(float64(m)/med))
			}
		}
	}
	lg := make([]float64, width)
	for i, c := range cols {
		if len(c) < ambientShapeMinFrames {
			return bandShape(loBin, hiBin, fftSize, rate)
		}
		lg[i] = median(c)
	}
	sm := make([]float64, width)
	win := make([]float64, 0, 5)
	for i := range lg {
		win = append(win[:0], lg[max(0, i-2):min(width, i+3)]...)
		sm[i] = median(win)
	}
	out := make([]float64, width)
	for i := range sm {
		lo, hi := max(0, i-1), min(width, i+2)
		var a float64
		for _, v := range sm[lo:hi] {
			a += v
		}
		out[i] = math.Exp(a / float64(hi-lo))
	}
	med := median(slices.Clone(out))
	for i := range out {
		out[i] /= med
	}
	return out
}

// ambientShapeMinFrames is the fewest frames (about 1 s) a bin needs before
// its median is trusted.
const ambientShapeMinFrames = 90

// replacementLevels returns, per STFT frame, the median bin magnitude to
// synthesize in the replaced band, the file-wide median, the band's spectral
// shape (ambientShape), and the band's magnitudes per frame, NaN where a
// detected line was. The per-frame median ignores a handful of
// strong bins, so a tone does not set the level, and is taken after dividing
// out the shape. The level is then smoothed over seconds and clamped near the
// global median so the loudness of a pass-by is not carried across.
func replacementLevels(src []float64, fftSize, hop, rate, loBin, hiBin int, tm *tonalMap) ([]float64, float64, []float64, []float32) {
	frames := frameCount(len(src), fftSize, hop)
	width := hiBin - loBin + 1
	// mags holds each frame's band magnitudes, NaN where a detected line
	// was.
	mags := make([]float32, frames*width)
	nbins := fftSize/2 + 1
	stftAnalyze(src, fftSize, hop, func(f int, spec []complex128) {
		var spans [][2]int
		if lines := tm.bins(f); len(lines) > 0 {
			// Bins under a detected line's skirts would make the replacement
			// level follow how loud the line was.
			spans, _ = lineSpans(binMags(spec, nbins), lines)
		}
		row := mags[f*width : (f+1)*width]
	bins:
		for b := loBin; b <= hiBin; b++ {
			for _, sp := range spans {
				if b >= sp[0]-lineMargin && b <= sp[1]+lineMargin {
					row[b-loBin] = float32(math.NaN())
					continue bins
				}
			}
			row[b-loBin] = float32(math.Hypot(real(spec[b]), imag(spec[b])))
		}
	})
	shape := ambientShape(mags, frames, width, loBin, hiBin, fftSize, rate)
	lv := make([]float64, frames)
	buf := make([]float64, 0, width)
	for f := range frames {
		buf = buf[:0]
		for i, m := range mags[f*width : (f+1)*width] {
			if !math.IsNaN(float64(m)) {
				buf = append(buf, float64(m)/shape[i])
			}
		}
		if len(buf) == 0 {
			if f > 0 {
				lv[f] = lv[f-1]
			}
			continue
		}
		lv[f] = median(buf)
	}
	if frames == 0 {
		return lv, 0, shape, mags
	}
	global := median(slices.Clone(lv))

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
	return lv, global, shape, mags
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

// keepLowLines limits tm, in frames where auto keeps the band for speech, to
// lines below the lowest voice pitch. The classifier often hears a vehicle
// with the voice, so spare does not apply, and at this resolution (23 Hz) a
// 102 Hz drone shares bins with a voice's fundamental: refilling them left
// 50-100 ms holes 8-16 dB deep that sounded choppy. cleanFine, finer and
// voice-aware, still takes the drones out there.
func keepLowLines(tm *tonalMap, share []float64, floor int) {
	if tm == nil {
		return
	}
	for f, bins := range tm.frames {
		if f >= len(share) || share[f] <= 0 {
			continue
		}
		kept := bins[:0:0]
		for _, b := range bins {
			if b < floor {
				kept = append(kept, b)
			}
		}
		if len(kept) == 0 {
			delete(tm.frames, f)
		} else {
			tm.frames[f] = kept
		}
	}
}
