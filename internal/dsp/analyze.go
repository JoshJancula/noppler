package dsp

import (
	"context"
	"math"
	"slices"
	"sort"
)

// Analysis is what Noppler's own detectors find in a recording: the cues an
// analyst could use to place it, measured the way the defence measures them.
// It does not change the audio. Finding nothing means these checks found
// nothing, not that the recording holds no location cue.
type Analysis struct {
	Seconds    float64
	SampleRate int
	Channels   int
	// Passes are Doppler passes: a moving source whose pitch bends as it goes
	// by. Their curve gives speed, distance and the moment of closest approach.
	Passes []PassFinding
	// Noise lists engine-like noise without a pitch to follow (noise.go),
	// except swells that hold a confirmed pass and rumbles that hold a
	// confirmed distant one: those are already in Passes.
	Noise []NoiseFinding
	// Aircraft lists stretches a learned sound classifier hears as an
	// aircraft (aircraft.go). Possible only.
	Aircraft []SoundFinding
	// Lines are steady tones that stand out over ~10 s stretches (engines,
	// fans, rotors, appliances), strongest first.
	Lines []LineFinding
	// Mains is the electrical grid's hum comb, if present. Its slow drift can
	// be matched against grid frequency logs to place and date a recording.
	Mains MainsFinding
	Bands BandLevels
	// Stereo is nil for a single channel.
	Stereo *StereoFinding
	// Spectrum and Spectrogram are for drawing the report.
	Spectrum    Spectrum
	Spectrogram Spectrogram
}

// ConfirmedPasses counts the passes that are not merely possible.
func (a Analysis) ConfirmedPasses() int {
	n := 0
	for _, p := range a.Passes {
		if !p.Possible {
			n++
		}
	}
	return n
}

// PassFinding is one Doppler pass. Speed and distance trade off against each
// other in the curve's shape, so both are estimates.
type PassFinding struct {
	ClosestSec float64 // time of closest approach
	SpeedMS    float64 // metres per second, best fit
	DistanceM  float64 // best fit
	// The ranges hold every speed and distance whose curve fits nearly as
	// well as the best one.
	SpeedLoMS, SpeedHiMS     float64
	DistanceLoM, DistanceHiM float64
	// SpeedClear is false when the speed is not worth stating: the range is
	// wide, or the pitch bends so fast that an engine dropping revs would
	// look the same. DistanceClear also needs SpeedClear.
	SpeedClear, DistanceClear bool
	// BendSec is how long the pitch takes to make most of its change, and
	// PitchDrop the fraction it falls from approach to departure.
	// Possible marks a pass that is not confirmed: its pitch steps down so
	// fast that an engine changing revs or a voice ending a phrase (measured:
	// a flat synthetic voice at ~105 Hz) fits as well as a close, fast pass.
	// Processing still removes it; the report does not count it as a vehicle.
	BendSec, PitchDrop float64
	Possible           bool
	// Faint marks a possible pass seen only below the speech band, under
	// lowConfirmZ: too weak there to tell from a voice.
	Faint bool
	// Voice marks a possible pass whose closest moment falls in a stretch
	// the voice mask (voice.go) marks: most likely a voice, not a vehicle.
	Voice bool
	// Weak marks a possible pass the processing search would not find: its
	// curve stood under the search's bar (by at most analyzeSlackZ), or it
	// surfaced only after such a curve was set aside. A best guess, as often
	// noise as a vehicle.
	Weak bool
	// Partial marks a pass whose bend runs past either end of the clip: a
	// distant aircraft's takes a minute or more. Its speed, distance and
	// even its closest moment then fit many values.
	Partial bool
	// Slow marks a pass found by the long-window search (a distant source).
	Slow          bool
	Harmonics     int     // separate lines that follow the curve
	FundamentalHz float64 // shared fundamental of the lines, 0 if none
	Z             float64 // how far the curve stood out from chance
	// DenseComb marks a comb of closely spaced harmonics (a helicopter
	// rotor), which processing leaves in place: clearing it would leave a
	// cleared band that follows the curve, which is easier to fit.
	DenseComb bool
	// Kind is a best guess at the source; KindLikely is false when the cues
	// only loosely agree.
	Kind       PassKind
	KindLikely bool
	// For drawing: the lines' rest frequencies, and the Doppler scale at each
	// spectrogram column (heard frequency = line * scale) between
	// CurveFromSec and CurveToSec, the stretch the search examined.
	Lines                    []float64
	CurveFromSec, CurveToSec float64
	Scale                    []float64
	// Detail is a close-up of the pass (nil when there is nothing to show).
	Detail *PassDetail
}

// LineFinding is one steady line.
type LineFinding struct {
	Hz float64
	DB float64 // rise over the neighbouring bins in the averaged spectrum
	// Segments of Of overlapping ~10 s stretches hold the line.
	Segments, Of int
}

// MainsFinding is the grid hum comb; GridHz is 0 when none was found.
type MainsFinding struct {
	GridHz float64
	// ExcessDB is how much more the grid's harmonics rise over their
	// neighbours than points halfway between them do, on average.
	ExcessDB  float64
	Harmonics int // harmonics compared
}

// BandLevels are band energies relative to the speech band (300-3400 Hz), in
// dB, kept clear of the processing's own band edges. Strip leaves nothing
// outside the speech band; destroy replaces 50-500 Hz with noise and clears
// below 50 Hz, though the replacement noise's skirt reaches a little lower.
type BandLevels struct {
	Below40DB     float64 // helicopter and large propeller fundamentals
	Low60to250DB  float64
	AboveSpeechDB float64 // above 3600 Hz
}

// StereoFinding compares the first two channels. Two microphones a few
// centimetres apart hear a source at slightly different times, and the change
// of that delay over a pass is a bearing track.
type StereoFinding struct {
	Identical   bool
	Correlation float64
	LevelDiffDB float64 // first over second channel
	// LagSpreadUS is how much the inter-channel delay of the speech band
	// moves over the clip (standard deviation, microseconds).
	LagSpreadUS float64
}

const (
	stereoSameRatio = 1e-4 // channel difference 40 dB under the sound
	analyzeMaxLines = 12
	analyzeTopHz    = 8000.0
	analyzeLowHz    = 40.0
	speechLoHz      = 300.0
	speechHiHz      = 3400.0
	// A line's flanks must reach analyzeSilenceDB under the speech band's
	// typical level: in a cleared band any stray bin towers over silence.
	analyzeSilenceDB = -40.0
	// The grid comb is reported when its harmonics beat the halfway points
	// by mainsExcessDB on average with a t statistic of mainsT.
	mainsExcessDB = 1.0
	mainsT        = 4.0
)

// Analyze measures in's location cues. It reads the mean of all channels
// for everything but the stereo comparison.
func Analyze(in PCM) (Analysis, error) {
	return AnalyzeProgress(context.Background(), in, nil)
}

// AnalyzeProgress is Analyze with cancellation between phases and optional
// local percent ticks (0–100) for UI progress remapping.
func AnalyzeProgress(ctx context.Context, in PCM, onProgress func(pct int)) (Analysis, error) {
	report := func(pct int) {
		if onProgress != nil {
			onProgress(pct)
		}
	}
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	if err := in.validate(); err != nil {
		return Analysis{}, err
	}
	rate := in.SampleRate
	n := in.frames()
	a := Analysis{Seconds: float64(n) / float64(rate), SampleRate: rate, Channels: in.Channels}
	mono := make([]float64, n)
	extractMean(in, mono)
	report(55)
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	passes, guesses := analyzePasses(mono, rate)
	report(75)
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	sp := analyzeSpectrum(mono, rate)
	a.Lines, a.Mains, a.Bands = sp.lines, sp.mains, sp.bands
	a.Spectrum, a.Spectrogram = sp.spectrum, sp.gram
	for i := range passes {
		passCurve(&passes[i], guesses[i], sp.gram)
		passes[i].Detail = passDetail(mono, rate, guesses[i])
	}
	a.Passes = passes
	a.Noise = reportedNoise(noiseEvents(mono, rate), passes)
	report(85)
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	a.Aircraft = aircraftSounds(mono, rate)
	report(90)
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	if in.Channels >= 2 {
		st := analyzeStereo(channel(in, 0), channel(in, 1), rate)
		a.Stereo = &st
	}
	report(95)
	return a, nil
}

// analyzePasses runs the Doppler search over the band strip keeps, the band
// destroy searches above its replaced band and the low band both replace,
// and merges them.
func analyzePasses(mono []float64, rate int) ([]PassFinding, []dopGuess) {
	nyq := float64(rate) / 2
	found := searchPasses(mono, rate, speechLoHz, math.Min(speechHiHz, nyq-100), true)
	if top := math.Min(dopDestroyTopHz, nyq-100); top > 600 {
		found = append(found, searchPasses(mono, rate, 500, top, true)...)
	}
	// A near engine can carry its fundamental and first harmonics below the
	// speech band with the harmonics above too weak to confirm. Both modes
	// replace this band, but the original's report has to show it. (The two
	// user-clip finds that first argued for this band, z 10-14 at 115-118 Hz,
	// turned out to be voices.)
	for _, g := range searchPasses(mono, rate, analyzeLowHz, analyzeLowTopHz, true) {
		g.lowOnly = true
		found = append(found, g)
	}
	for _, s := range slowPasses(mono, rate, found, true) {
		// Processing removes every slow pass the search finds; the report
		// lists only those that clear slowReportZ. Measured: a flat
		// synthetic voice whose pitch sinks over each phrase reached z 9.1;
		// real flyovers reached 10-26.
		if s.z >= slowReportZ {
			found = append(found, s)
		}
	}
	all := mergePasses(found, 0, float64(len(mono))/float64(rate))
	voice := voiceSpans(mono, rate)
	out := make([]PassFinding, 0, len(all))
	for _, g := range all {
		v := g.beta * speedOfSound
		f0 := g.combF0
		if f0 == 0 {
			f0, _ = familyF0(g.lines)
		}
		p := PassFinding{
			ClosestSec:    g.t0,
			SpeedMS:       v,
			DistanceM:     g.tau * v,
			SpeedLoMS:     g.span.vLo,
			SpeedHiMS:     g.span.vHi,
			DistanceLoM:   g.span.dLo,
			DistanceHiM:   g.span.dHi,
			BendSec:       passBendTaus * g.tau,
			Slow:          g.long,
			PitchDrop:     2 * g.beta / (1 + g.beta),
			Harmonics:     distinctLines(g.lines),
			FundamentalHz: f0,
			Z:             g.z,
			DenseComb:     g.denseComb(),
			Lines:         append([]float64(nil), g.lines...),
		}
		// Measured: a synthetic voice (148 Hz, two harmonics) stood at z 11.1
		// in the low band.
		p.Faint = g.lowOnly && g.z < lowConfirmZ
		p.Weak = !g.long && g.weak
		// A fast pass whose closest moment falls in a voiced stretch is taken
		// as the voice: a syllable's pitch step fits a close, fast pass.
		p.Voice = !g.long && slices.ContainsFunc(voice, func(s timeSpan) bool { return g.t0 >= s.from && g.t0 <= s.to })
		p.Possible = p.BendSec < sharpBendSec || p.Faint || p.Voice || p.Weak
		half := p.BendSec / 2
		p.Partial = g.t0-half < 0 || g.t0+half > float64(len(mono))/float64(rate)
		p.SpeedClear, p.DistanceClear = passClear(p)
		p.Kind, p.KindLikely = passKind(p)
		out = append(out, p)
	}
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return out[order[i]].ClosestSec < out[order[j]].ClosestSec })
	sorted, guesses := make([]PassFinding, len(out)), make([]dopGuess, len(out))
	for i, k := range order {
		sorted[i], guesses[i] = out[k], all[k]
	}
	return sorted, guesses
}

const slowReportZ = 12.0

func reportedNoise(events []NoiseFinding, passes []PassFinding) []NoiseFinding {
	out := []NoiseFinding{}
	for _, e := range events {
		known := slices.ContainsFunc(passes, func(p PassFinding) bool {
			return !p.Possible && (!e.Slow || p.Slow) && p.ClosestSec >= e.FromSec && p.ClosestSec <= e.ToSec
		})
		if !known {
			out = append(out, e)
		}
	}
	return out
}

const (
	analyzeLowTopHz = 400.0
	// lowConfirmZ is the z a pass seen only below the speech band needs to
	// count as found; weaker ones are listed as possible.
	lowConfirmZ = 12.0
	// analyzeSlackZ: the report also lists fast curves this far under the
	// gates, as possible (Weak). Measured on 395 real clips (local/planning/
	// 2026-11-12-real-clips.md, step 4): a curve at most 3 under the gates was
	// found in 64 % of car, 60 % of plane, 96 % of jet and 64 % of train
	// clips (48, 40, 56, 40 % over the gates) and in 16-56 % of clips without
	// vehicles (mean 33 %, against 11 % over the gates).
	analyzeSlackZ = 3.0
)

// mergePasses folds guesses that describe one source: the two band searches
// and the search's separate harmonic groups can each find the same pass. The
// stronger guess keeps its geometry and gains the other's lines.
func mergePasses(found []dopGuess, from, to float64) []dopGuess {
	// One sweep folds each guess into the first match, so a guess that
	// matches two kept ones joins only the first; sweeping again until
	// nothing folds makes the grouping transitive.
	for {
		n := len(found)
		found = mergeOnce(found, from, to)
		if len(found) == n {
			return found
		}
	}
}

// shortOfBar reports whether g alone would be listed only as possible: a
// weak guess, or a low-band one under lowConfirmZ.
func shortOfBar(g dopGuess) bool {
	return g.weak || (g.lowOnly && g.z < lowConfirmZ)
}

func mergeOnce(found []dopGuess, from, to float64) []dopGuess {
	var all []dopGuess
	for _, g := range found {
		dup := false
		for i, h := range all {
			alike := math.Abs(g.t0-h.t0) < 1.5 && math.Abs(math.Log(g.beta/h.beta)) < 0.3 && g.long == h.long
			if alike || sameSource(g, h, from, to) {
				dup = true
				keep, other := h, g
				if prefer(g, h) {
					keep, other = g, h
				}
				// Rest pitches only add up under one geometry; a sliver
				// fitted with another would be drawn and counted wrong.
				if alike {
					keep.lines = append(append([]float64(nil), keep.lines...), other.lines...)
				}
				// Two guesses that each fall short do not confirm a pass
				// together.
				keep.weak = shortOfBar(keep) && shortOfBar(other)
				keep.lowOnly = keep.lowOnly && other.lowOnly
				all[i] = keep
				break
			}
		}
		if !dup {
			all = append(all, g)
		}
	}
	return all
}

// prefer reports whether g describes a source better than h: a slow pass's
// fit over the long window beats a fast pass that caught a sliver of the
// same tones, and otherwise the stronger one wins. Their z come from
// different noise references, so only same-kind z are compared.
func prefer(g, h dopGuess) bool {
	if g.long != h.long {
		return g.long
	}
	return g.z > h.z
}

// sameSource reports whether two passes' heard tones coincide (within
// sourceTolerance) at more than sourceShare of the moments in [from, to]
// (the clip) that both examine. A slow pass seen only in part fits many speeds, rest pitches and
// closest-approach times, and a fast search can catch a sliver of one of its
// harmonics, so their parameters alone do not show that they are one source.
func sameSource(a, b dopGuess, from, to float64) bool {
	from = math.Max(from, math.Max(a.t0-a.halfSpan(), b.t0-b.halfSpan()))
	to = math.Min(to, math.Min(a.t0+a.halfSpan(), b.t0+b.halfSpan()))
	if to <= from || len(a.lines) == 0 || len(b.lines) == 0 {
		return false
	}
	var n, hit int
	for t := from; t <= to; t += 0.25 {
		n++
		sa, sb := a.scale(t), b.scale(t)
	moment:
		for _, la := range a.lines {
			for _, lb := range b.lines {
				if math.Abs(math.Log(la*sa/(lb*sb))) < sourceTolerance {
					hit++
					break moment
				}
			}
		}
	}
	return n > 0 && float64(hit) > sourceShare*float64(n)
}

const (
	sourceTolerance = 0.015
	sourceShare     = 0.6
)

// PassKind is a best guess at what made a pass.
type PassKind string

const (
	PassUnknown    PassKind = "unknown"
	PassRoad       PassKind = "road"
	PassPropeller  PassKind = "propeller"
	PassJet        PassKind = "jet"
	PassHelicopter PassKind = "helicopter"
	PassAircraft   PassKind = "aircraft"
)

// A pass's speed is stated when its range spans at most spanClearRatio and
// the pitch takes at least sharpBendSec to bend (10-90 % of the change, which
// takes passBendTaus times d/v). An engine can drop or gain revs in a few
// tenths of a second as a driver lifts off or shifts, and a step that fast
// fits a pass at almost any high speed. Distance is stated when its range
// spans at most distClearRatio.
const (
	spanClearRatio = 1.7
	distClearRatio = 8.0
	sharpBendSec   = 0.5
	passBendTaus   = 2.67
)

func passClear(p PassFinding) (speed, distance bool) {
	speed = p.SpeedLoMS > 0 && p.SpeedHiMS <= spanClearRatio*p.SpeedLoMS && p.BendSec >= sharpBendSec && !p.Partial
	distance = speed && p.DistanceLoM > 0 && p.DistanceHiM <= distClearRatio*p.DistanceLoM
	return speed, distance
}

// Thresholds for passKind. Road traffic is taken to stay under ~130 km/h; a
// propeller's blade rate sits around 70-300 Hz; a jet's tones are a few
// widely spaced lines above ~800 Hz; a rotor's comb is the dense one.
const (
	kindRoadMaxMS     = 36.0
	kindRoadMaxM      = 60.0
	kindAirMinMS      = 80.0
	kindPropLoHz      = 70.0
	kindPropHiHz      = 300.0
	kindPropMinM      = 30.0
	kindJetLowestHz   = 800.0
	kindJetMaxHarmons = 4
	// kindAircraftBendSec: a pass bending this slowly (d/v over ~11 s) is
	// taken as a distant aircraft.
	kindAircraftBendSec = 30.0
)

// passKind guesses the source from the pass's tones and, when it is clear,
// its speed. Engines vary widely, so this is a guess: likely is true only
// when several cues point the same way. Without a clear speed only the
// tones' own pattern can name a source.
func passKind(p PassFinding) (kind PassKind, likely bool) {
	if p.DenseComb && !p.Possible {
		return PassHelicopter, true
	}
	lowest := math.Inf(1)
	for _, hz := range p.Lines {
		lowest = math.Min(lowest, hz)
	}
	propTone := p.FundamentalHz >= kindPropLoHz && p.FundamentalHz <= kindPropHiHz
	switch {
	case p.Possible:
		return PassUnknown, false
	case lowest >= kindJetLowestHz && p.Harmonics <= kindJetMaxHarmons:
		return PassJet, p.SpeedClear && p.SpeedLoMS >= kindAirMinMS
	case p.Slow && p.BendSec >= kindAircraftBendSec:
		// A bend over tens of seconds means a source far off; road traffic
		// that far away is rarely heard as a tone. When only part of the
		// pass is in the clip its rest pitch is unknown, so the blade rate
		// can name a propeller only with a clear speed.
		if p.SpeedClear && propTone && p.SpeedLoMS > kindRoadMaxMS {
			return PassPropeller, p.DistanceLoM >= kindPropMinM
		}
		return PassAircraft, false
	case !p.SpeedClear:
		return PassUnknown, false
	case p.SpeedHiMS <= kindRoadMaxMS:
		return PassRoad, !propTone && p.DistanceClear && p.DistanceHiM <= kindRoadMaxM
	case p.SpeedLoMS > kindRoadMaxMS && propTone:
		return PassPropeller, p.DistanceClear && p.DistanceLoM >= kindPropMinM
	}
	return PassUnknown, false
}

// analyzeSpectrum runs one fine-resolution pass for the steady lines (the
// segment test the defence uses), the mains comb and the band levels.
type spectrumResult struct {
	lines    []LineFinding
	mains    MainsFinding
	bands    BandLevels
	spectrum Spectrum
	gram     Spectrogram
}

func analyzeSpectrum(mono []float64, rate int) spectrumResult {
	fftSize, hop := fineGeometry(rate)
	nbins := fftSize/2 + 1
	binHz := float64(rate) / float64(fftSize)
	lo := max(freqToBin(analyzeLowHz, fftSize, rate), 2)
	hi := min(freqToBin(analyzeTopHz, fftSize, rate), nbins-20)
	if hi <= lo || len(mono) < fftSize {
		return spectrumResult{}
	}
	st := newSegStats(len(mono), rate, fftSize, hop, lo, hi)
	viewHi := math.Min(analyzeTopHz, float64(rate)/2-100)
	view := newViewBuilder(rate, fftSize, frameCount(len(mono), fftSize, hop), analyzeLowHz, viewHi)
	avg := make([]float64, nbins)
	pow := make([]float64, nbins)
	frames := 0
	stftAnalyze(mono, fftSize, hop, func(f int, spec []complex128) {
		st.observe(f, spec)
		view.add(f, spec)
		for b := range avg {
			re, im := real(spec[b]), imag(spec[b])
			avg[b] += math.Sqrt(re*re + im*im)
			pow[b] += re*re + im*im
		}
		frames++
	})
	for b := range avg {
		avg[b] /= float64(frames)
	}
	speech := make([]float64, 0, nbins)
	for b := freqToBin(speechLoHz, fftSize, rate); b <= freqToBin(speechHiHz, fftSize, rate); b++ {
		speech = append(speech, avg[b])
	}
	ref := median(speech)
	silence := ref * math.Pow(10, analyzeSilenceDB/20)
	return spectrumResult{
		lines:    analyzeLines(st, lo, hi, binHz, silence),
		mains:    analyzeMains(avg, binHz, lo, hi),
		bands:    analyzeBands(pow, binHz),
		spectrum: averageSpectrum(avg, binHz, analyzeLowHz, viewHi, ref),
		gram:     view.spectrogram(float64(len(mono))/float64(rate), ref),
	}
}

// analyzeLines collects the segments' steady lines, keeping only those whose
// flanks are above silence, strongest first.
func analyzeLines(st *segStats, lo, hi int, binHz, silence float64) []LineFinding {
	type acc struct {
		db   float64
		segs int
	}
	byBin := map[int]*acc{}
	used := 0
	for i, sum := range st.sums {
		n := st.counts[i]
		if n == 0 {
			continue
		}
		used++
		for _, b := range segmentLines(sum, st.present[i], n, lo, hi, binHz) {
			l := sum[b-steadyGap-steadyWidth/2] / float64(n)
			r := sum[b+steadyGap+steadyWidth/2] / float64(n)
			if l < silence || r < silence {
				continue
			}
			key := b
			for d := -1; d <= 1; d++ {
				if _, ok := byBin[b+d]; ok {
					key = b + d
					break
				}
			}
			c := byBin[key]
			if c == nil {
				c = &acc{}
				byBin[key] = c
			}
			c.db = math.Max(c.db, peakDB(sum, b))
			c.segs++
		}
	}
	lines := make([]LineFinding, 0, len(byBin))
	for b, c := range byBin {
		lines = append(lines, LineFinding{Hz: float64(b) * binHz, DB: c.db, Segments: c.segs, Of: used})
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].DB > lines[j].DB })
	if len(lines) > analyzeMaxLines {
		lines = lines[:analyzeMaxLines]
	}
	return lines
}

// analyzeMains compares each grid harmonic with the point halfway to the
// next one, measured the same way. Speech and engines put peaks everywhere,
// so counting harmonics that stand out cannot tell a grid from a busy
// spectrum; the paired excess can.
func analyzeMains(avg []float64, binHz float64, lo, hi int) MainsFinding {
	topHz := math.Min(float64(hi)*binHz, mainsMaxHz)
	var best MainsFinding
	bestT := 0.0
	for _, grid := range []float64{50, 60} {
		var d []float64
		for m := 1; float64(m)*grid <= topHz; m++ {
			on, _, ok1 := mainsScore(avg, binHz, lo, hi, float64(m)*grid, m)
			off, _, ok2 := mainsScore(avg, binHz, lo, hi, (float64(m)+0.5)*grid, m)
			if ok1 && ok2 {
				d = append(d, on-off)
			}
		}
		if len(d) < mainsMinCount {
			continue
		}
		var mean, v float64
		for _, x := range d {
			mean += x
		}
		mean /= float64(len(d))
		for _, x := range d {
			v += (x - mean) * (x - mean)
		}
		sd := math.Sqrt(v / float64(len(d)-1))
		if sd == 0 {
			continue
		}
		t := mean / (sd / math.Sqrt(float64(len(d))))
		if mean >= mainsExcessDB && t >= mainsT && t > bestT {
			best, bestT = MainsFinding{GridHz: grid, ExcessDB: mean, Harmonics: len(d)}, t
		}
	}
	return best
}

func analyzeBands(pow []float64, binHz float64) BandLevels {
	band := func(loHz, hiHz float64) float64 {
		var s float64
		for b := max(1, int(math.Ceil(loHz/binHz))); b < len(pow) && float64(b)*binHz < hiHz; b++ {
			s += pow[b]
		}
		return s
	}
	speech := band(speechLoHz, speechHiHz)
	rel := func(p float64) float64 {
		if speech <= 0 {
			return math.Inf(-1)
		}
		return 10 * math.Log10(math.Max(p, 1e-30)/speech)
	}
	nyq := float64(len(pow)-1) * binHz
	return BandLevels{
		Below40DB:     rel(band(0, 40)),
		Low60to250DB:  rel(band(60, 250)),
		AboveSpeechDB: rel(band(3600, nyq)),
	}
}

func analyzeStereo(l, r []float64, rate int) StereoFinding {
	var st StereoFinding
	identical := true
	var el, er float64
	var es float64
	for i := range l {
		if math.Abs(l[i]-r[i]) > 1.5/32768 {
			identical = false
		}
		el += l[i] * l[i]
		er += r[i] * r[i]
		es += (l[i] - r[i]) * (l[i] - r[i])
	}
	// A lossy codec leaves a mono-made pair slightly apart; two real
	// microphones differ by far more than 40 dB under the sound itself.
	if es <= stereoSameRatio*(el+er)/2 {
		identical = true
	}
	st.Identical = identical
	st.Correlation = correlation(l, r)
	if el > 0 && er > 0 {
		st.LevelDiffDB = 10 * math.Log10(el/er)
	}
	if !identical {
		maxLag := int(math.Ceil(0.001 * float64(rate)))
		lags := lagTrack(l, r, rate, maxLag)
		if len(lags) > 1 {
			var m, v float64
			for _, x := range lags {
				m += x
			}
			m /= float64(len(lags))
			for _, x := range lags {
				v += (x - m) * (x - m)
			}
			st.LagSpreadUS = math.Sqrt(v/float64(len(lags))) / float64(rate) * 1e6
		}
	}
	return st
}

func correlation(a, b []float64) float64 {
	n := min(len(a), len(b))
	if n == 0 {
		return 0
	}
	var ma, mb float64
	for i := range n {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(n)
	mb /= float64(n)
	var sab, saa, sbb float64
	for i := range n {
		da, db := a[i]-ma, b[i]-mb
		sab += da * db
		saa += da * da
		sbb += db * db
	}
	if saa == 0 || sbb == 0 {
		return 0
	}
	return sab / math.Sqrt(saa*sbb)
}

// lagTrack estimates the inter-channel delay (in samples, within maxLag) of
// the speech band in ~0.3 s frames with GCC-PHAT, skipping silent frames.
func lagTrack(l, r []float64, rate, maxLag int) []float64 {
	n := nextPow2(int(0.3 * float64(rate)))
	if len(l) < n {
		return nil
	}
	win := hann(n)
	plan := newFFTPlan(n)
	lo := freqToBin(speechLoHz, n, rate)
	hi := freqToBin(speechHiHz, n, rate)
	var lags []float64
	x := make([]complex128, n)
	y := make([]complex128, n)
	for start := 0; start+n <= len(l); start += n / 2 {
		var e float64
		for i := range n {
			x[i] = complex(l[start+i]*win[i], 0)
			y[i] = complex(r[start+i]*win[i], 0)
			e += l[start+i] * l[start+i]
		}
		if e/float64(n) < 1e-8 {
			continue
		}
		plan.forward(x)
		plan.forward(y)
		for b := range n {
			fb := b
			if fb > n/2 {
				fb = n - b
			}
			if fb < lo || fb > hi {
				x[b] = 0
				continue
			}
			g := x[b] * complex(real(y[b]), -imag(y[b]))
			if m := math.Hypot(real(g), imag(g)); m > 0 {
				x[b] = g / complex(m, 0)
			} else {
				x[b] = 0
			}
		}
		plan.inverse(x)
		best, at := math.Inf(-1), 0
		for k := -maxLag; k <= maxLag; k++ {
			if v := real(x[(k+n)%n]); v > best {
				best, at = v, k
			}
		}
		lags = append(lags, float64(at))
	}
	return lags
}
