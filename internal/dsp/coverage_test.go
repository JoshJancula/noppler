package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

// These tests run at 48 kHz (what phones and cameras record) and measure the
// output the way a patient analyst would: with a long window and the
// spectrum averaged over the whole clip, where faint steady lines stand out.

const covRate = 48000

func covNoise(secs, amp float64, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, 3))
	s := make([]float64, int(secs*covRate))
	for i := range s {
		s[i] = amp * r.NormFloat64()
	}
	return s
}

func covTone(s []float64, hz, amp float64, on func(t float64) bool) {
	for i := range s {
		t := float64(i) / covRate
		if on == nil || on(t) {
			s[i] += amp * math.Sin(2*math.Pi*hz*t)
		}
	}
}

func covMono(s []float64) PCM {
	return PCM{SampleRate: covRate, Channels: 1, Samples: append([]float64(nil), s...)}
}

// longProminence is the clip-averaged magnitude near hz over the median of the
// surrounding bins, in dB, using a 32768-point (~0.7 s) window.
func longProminence(s []float64, hz float64) float64 {
	const n = 32768
	avg := make([]float64, n/2+1)
	stftAnalyze(s, n, n/2, func(_ int, spec []complex128) {
		for b := range avg {
			avg[b] += math.Hypot(real(spec[b]), imag(spec[b]))
		}
	})
	b := int(math.Round(hz * n / covRate))
	peak := math.Max(avg[b], math.Max(avg[b-1], avg[b+1]))
	var nb []float64
	for k := b - 60; k <= b+60; k++ {
		if k < 1 || k >= len(avg) || (k >= b-3 && k <= b+3) {
			continue
		}
		nb = append(nb, avg[k])
	}
	return 20 * math.Log10(peak/median(nb))
}

func strip48(s []float64) []float64 {
	o, err := Strip(covMono(s), StripOptions{Seed: 6})
	if err != nil {
		panic(err)
	}
	return o.Samples
}

func destroy48(s []float64) []float64 {
	o, err := Destroy(covMono(s), DestroyOptions{Seed: 7})
	if err != nil {
		panic(err)
	}
	return o.Samples
}

func TestDestroyClearsBelowBand(t *testing.T) {
	// Helicopter main rotors sit at 10-40 Hz, under the replaced band.
	s := covNoise(10, 0.02, 1)
	covTone(s, 18, 0.05, nil)
	covTone(s, 36, 0.03, nil)
	in := covMono(s)
	before := BandEnergy(in, 5, 30)
	after := BandEnergy(PCM{SampleRate: covRate, Channels: 1, Samples: destroy48(s)}, 5, 30)
	if after > before*1e-2 {
		t.Fatalf("sub-band rotor tones survived destroy: before=%g after=%g", before, after)
	}
}

func TestFaintSteadyLineRemoved(t *testing.T) {
	// 1200 Hz sits ~5 dB over the floor per 2048-point frame (below the
	// tracker's threshold) but ~16 dB over it with a long window.
	s := covNoise(12, 0.05, 2)
	covTone(s, 1200, 0.004, nil)
	before := longProminence(s, 1200)
	if before < 12 {
		t.Fatalf("fixture too weak to matter: %.1f dB", before)
	}
	for name, run := range map[string]func([]float64) []float64{"strip": strip48, "destroy": destroy48} {
		after := longProminence(run(s), 1200)
		if after > 4 {
			t.Errorf("%s: faint steady line still %.1f dB over the floor (was %.1f)", name, after, before)
		}
		if after < -3 {
			t.Errorf("%s: removal left a %.1f dB dip, itself a sign a line was there", name, after)
		}
	}
}

func TestIntermittentLineRemoved(t *testing.T) {
	// A strong line that drops out for 0.25 s every 0.5 s is never 1 s long in
	// one piece, but an analyst averaging the clip sees it at once.
	for _, on := range []float64{0.5, 0.9} {
		s := covNoise(12, 0.02, 3)
		covTone(s, 1000, 0.03, func(t float64) bool { return math.Mod(t, on+0.25) < on })
		before := longProminence(s, 1000)
		after := longProminence(strip48(s), 1000)
		if after > 4 || after < -3 {
			t.Errorf("on %.1fs/off 0.25s: line at %.1f dB against the floor after strip, want within -3..4 (was %.1f)", on, after, before)
		}
	}
}

// mainsFixture is a 60 Hz grid comb with a slow frequency wander, faint
// enough that no single harmonic is obvious per frame.
func mainsFixture(secs float64, amp float64) []float64 {
	s := covNoise(secs, 0.05, 4)
	for m := 5; m <= 50; m++ {
		phase := 0.0
		for i := range s {
			t := float64(i) / covRate
			grid := 60 + 0.05*math.Sin(2*math.Pi*t/7)
			phase += 2 * math.Pi * float64(m) * grid / covRate
			s[i] += amp * math.Sin(phase)
		}
	}
	return s
}

func meanMainsProminence(s []float64, from, to int) float64 {
	var sum float64
	for m := from; m <= to; m++ {
		sum += longProminence(s, float64(m)*60)
	}
	return sum / float64(to-from+1)
}

func TestMainsCombRemoved(t *testing.T) {
	s := mainsFixture(20, 0.0025)
	before := meanMainsProminence(s, 6, 50)
	if before < 8 {
		t.Fatalf("fixture too weak to matter: %.1f dB", before)
	}
	if after := meanMainsProminence(strip48(s), 6, 56); after > 2 {
		t.Errorf("strip: mains comb still averages %.1f dB over the floor (was %.1f)", after, before)
	}
	if after := meanMainsProminence(destroy48(s), 9, 50); after > 2 {
		t.Errorf("destroy: mains comb above the band still averages %.1f dB (was %.1f)", after, before)
	}
}

func TestMainsNotTriggeredBySpeech(t *testing.T) {
	sp := speechLike(covRate, 10, 0.2, 3)
	fftSize, hop := fineGeometry(covRate)
	lo := freqToBin(300, fftSize, covRate)
	hi := freqToBin(3400, fftSize, covRate)
	tm := detectTonal(sp.Samples, covRate, fftSize, hop, lo, hi, 1, fineRules)
	if got := mainsBins(tm.avg, covRate, fftSize, lo, hi); len(got) > 0 {
		t.Fatalf("speech alone was taken for a mains comb: %d bins", len(got))
	}
}

func TestHarmonicFamilyCompleted(t *testing.T) {
	// A rotor at 110 Hz: harmonics 3-5 are strong enough to detect, 6-10 are
	// too faint to detect alone. Removing only the strong ones would leave the
	// family for an analyst to read.
	s := covNoise(12, 0.05, 5)
	for k := 3; k <= 5; k++ {
		covTone(s, 110*float64(k), 0.02, nil)
	}
	for k := 6; k <= 10; k++ {
		covTone(s, 110*float64(k), 0.0012, nil)
	}
	out := strip48(s)
	for k := 6; k <= 10; k++ {
		hz := 110 * float64(k)
		if after := longProminence(out, hz); after > 3 {
			t.Errorf("harmonic %d (%.0f Hz) still %.1f dB over the floor (was %.1f)", k, hz, after, longProminence(s, hz))
		}
	}
}

func TestLongSpeechSurvivesStrip(t *testing.T) {
	// Gap bridging and the fine pass must not eat speech harmonics.
	in := speechLike(covRate, 10, 0.2, 7)
	before := BandEnergy(in, 400, 3000)
	out, err := Strip(in, StripOptions{Seed: 8})
	if err != nil {
		t.Fatal(err)
	}
	if after := BandEnergy(out, 400, 3000); after < before*0.6 {
		t.Fatalf("speech over-attenuated: before=%g after=%g", before, after)
	}
}

func TestNaturalSpeechSurvives(t *testing.T) {
	// Syllables at similar pitches must not be chained into lines, and a
	// voice's harmonics must not be taken for an engine family.
	for seed := uint64(1); seed <= 3; seed++ {
		in := naturalSpeech(covRate, 10, 0.3, seed)
		s, err := Strip(in, StripOptions{Seed: 8})
		if err != nil {
			t.Fatal(err)
		}
		d, err := Destroy(in, DestroyOptions{Seed: 8})
		if err != nil {
			t.Fatal(err)
		}
		ks := BandEnergy(s, 400, 3000) / BandEnergy(in, 400, 3000)
		kd := BandEnergy(d, 600, 3000) / BandEnergy(in, 600, 3000)
		t.Logf("seed %d: strip keeps %.3f, destroy keeps %.3f above its band", seed, ks, kd)
		if ks < 0.95 || kd < 0.95 {
			t.Errorf("seed %d: speech over-attenuated (strip %.3f, destroy %.3f)", seed, ks, kd)
		}
	}
}

func TestSteadyLineBetweenBinsRemoved(t *testing.T) {
	// At 44.1 kHz a 190 Hz drone's harmonics fall near half-bin offsets in
	// the fine window, splitting their energy so no single frame shows a
	// line, yet the clip average does.
	cfg := sceneCfg{rate: 44100, secs: 12, seed: 2}
	in := buildScene(sceneSpec{speech: 0.15, emitters: []emitter{hoverEmitter}}, cfg, -1)
	before, _ := worstLine(channel(in, 0), cfg.rate, hoverEmitter, 400, 3300)
	if before < 8 {
		t.Fatalf("fixture too weak: %.1f dB", before)
	}
	out, err := Strip(in, StripOptions{Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	if after, at := worstLine(channel(out, 0), cfg.rate, hoverEmitter, 400, 3300); after > 4 {
		t.Errorf("drone line at %.0f Hz still %.1f dB over the floor (was %.1f)", at, after, before)
	}
}

// Strip's decoys are passes the search takes for real ones, and they stay
// inside the kept band.
func TestStripDecoysInBand(t *testing.T) {
	skipShort(t, "scene-level attack")
	in := speechLike(48000, 60, 0.15, 7)
	r := covNoise(60, 0.01, 7)
	for i := range in.Samples {
		in.Samples[i] += r[i]
	}
	run := func(decoy bool) PCM {
		out, err := Strip(in, StripOptions{Seed: 9, Decoy: decoy})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	plain, with := run(false), run(true)
	if n, m := len(findPasses(plain.Samples, 48000, 300, 3400)), len(findPasses(with.Samples, 48000, 300, 3400)); m <= n {
		t.Errorf("decoys added no pass the search finds (%d without, %d with)", n, m)
	}
	total := BandEnergy(with, 300, 3400)
	for _, b := range [][2]float64{{20, 250}, {3550, 20000}} {
		if e := BandEnergy(with, b[0], b[1]); e > total*1e-3 {
			t.Errorf("decoys put %.2g of %.2g energy in %v Hz", e, total, b)
		}
	}
}

// The bed at 0 dB matches the recording's quiet level, which raises that
// level about 3 dB.
func TestBedRaisesQuietLevel(t *testing.T) {
	sp := speechLike(48000, 20, 0.2, 3)
	r := covNoise(20, 0.01, 3)
	for i := range sp.Samples {
		sp.Samples[i] += r[i]
	}
	floor := func(s []float64) float64 {
		l := quantileLevels(s, 2048, 512, freqToBin(800, 2048, 48000), freqToBin(3000, 2048, 48000), bedPercentile)
		var sum float64
		for _, v := range l {
			sum += 20 * math.Log10(v+1e-12)
		}
		return sum / float64(len(l))
	}
	level := func(opt StripOptions) float64 {
		opt.Seed = 5
		out, err := Strip(sp, opt)
		if err != nil {
			t.Fatal(err)
		}
		return floor(out.Samples)
	}
	off, on := level(StripOptions{}), level(StripOptions{Bed: true})
	if rise := on - off; rise < 2 || rise > 4 {
		t.Errorf("bed raised the quiet level %.1f dB, want about 3", rise)
	}
}
