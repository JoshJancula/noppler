package dsp

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mjibson/go-dsp/fft"
)

func tone(rate, chans int, hz, seconds, amp float64) PCM {
	n := int(float64(rate) * seconds)
	samples := make([]float64, n*chans)
	for i := 0; i < n; i++ {
		v := amp * math.Sin(2*math.Pi*hz*float64(i)/float64(rate))
		for c := 0; c < chans; c++ {
			samples[i*chans+c] = v
		}
	}
	return PCM{SampleRate: rate, Channels: chans, Samples: samples}
}

func chirp(rate, chans int, f0, f1, seconds, amp float64) PCM {
	n := int(float64(rate) * seconds)
	samples := make([]float64, n*chans)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(rate)
		phase := 2 * math.Pi * (f0*t + 0.5*(f1-f0)*t*t/seconds)
		v := amp * math.Sin(phase)
		for c := 0; c < chans; c++ {
			samples[i*chans+c] = v
		}
	}
	return PCM{SampleRate: rate, Channels: chans, Samples: samples}
}

func TestStripZerosHumBand(t *testing.T) {
	in := tone(48000, 1, 100, 1.0, 0.5)
	before := BandEnergy(in, 80, 120)
	if before < 1 {
		t.Fatalf("expected strong 100Hz energy, got %g", before)
	}
	out, err := Strip(in, StripOptions{LowHz: 300, HighHz: 3400})
	if err != nil {
		t.Fatal(err)
	}
	after := BandEnergy(out, 80, 120)
	// Hard-zero: residual must be tiny even before any attacker gain.
	if after > before*1e-3 {
		t.Fatalf("hum band not destroyed: before=%g after=%g", before, after)
	}
	// Boosting the whole signal still leaves negligible hum energy.
	for i := range out.Samples {
		out.Samples[i] *= 50
	}
	boosted := BandEnergy(out, 80, 120)
	if boosted > before*0.05 {
		t.Fatalf("boost recovered hum: before=%g boosted=%g", before, boosted)
	}
}

func TestStripKeepsSpeechLikeSignal(t *testing.T) {
	in := speechLike(48000, 2.0, 0.2, 1)
	before := BandEnergy(in, 400, 3000)
	out, err := Strip(in, StripOptions{Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	after := BandEnergy(out, 400, 3000)
	if after < before*0.6 {
		t.Fatalf("speech-like signal over-attenuated: before=%g after=%g", before, after)
	}
}

func TestStripRemovesSteadyLineInsideBand(t *testing.T) {
	in := tone(16000, 1, 1000, 3.0, 0.2)
	before := BandEnergy(in, 950, 1050)
	out, err := Strip(in, StripOptions{Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	if after := BandEnergy(out, 950, 1050); after > before*0.02 {
		t.Fatalf("steady line survived: before=%g after=%g", before, after)
	}
	kept, err := Strip(in, StripOptions{KeepTonal: true})
	if err != nil {
		t.Fatal(err)
	}
	if after := BandEnergy(kept, 950, 1050); after < before*0.5 {
		t.Fatalf("KeepTonal should preserve the line: before=%g after=%g", before, after)
	}
}

func TestStripRemovesDriftingHarmonics(t *testing.T) {
	// A hum whose pitch slides 5 % over 3 s, with harmonics inside the speech band.
	rate, secs := 16000, 3.0
	n := int(float64(rate) * secs)
	s := make([]float64, n)
	phase := 0.0
	for i := range s {
		f0 := 120 * (1 + 0.05*float64(i)/float64(n))
		phase += 2 * math.Pi * f0 / float64(rate)
		for k := 3; k <= 12; k++ {
			s[i] += 0.03 * math.Sin(float64(k)*phase)
		}
	}
	in := PCM{SampleRate: rate, Channels: 1, Samples: s}
	before := BandEnergy(in, 300, 1600)
	out, err := Strip(in, StripOptions{Seed: 9})
	if err != nil {
		t.Fatal(err)
	}
	if after := BandEnergy(out, 300, 1600); after > before*0.05 {
		t.Fatalf("drifting harmonics survived: before=%g after=%g", before, after)
	}
}

func TestDestroyRemovesHighHarmonicsOutsideBand(t *testing.T) {
	in := tone(16000, 1, 2000, 3.0, 0.2)
	before := BandEnergy(in, 1900, 2100)
	out, err := Destroy(in, DestroyOptions{Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	if after := BandEnergy(out, 1900, 2100); after > before*0.02 {
		t.Fatalf("line above the destroy band survived: before=%g after=%g", before, after)
	}
}

func TestDestroyNoiseBreaksChirpContinuity(t *testing.T) {
	in := chirp(48000, 1, 80, 200, 1.5, 0.4)
	before := ridgeScore(in, 60, 220)
	out, err := Destroy(in, DestroyOptions{Strategy: StrategyNoise, Seed: 42, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	after := ridgeScore(out, 60, 220)
	if after >= before*0.85 {
		t.Fatalf("noise did not break ridge: before=%g after=%g", before, after)
	}
}

func TestDestroyWarpBreaksChirpContinuity(t *testing.T) {
	in := chirp(48000, 1, 80, 200, 1.5, 0.4)
	before := ridgeScore(in, 60, 220)
	out, err := Destroy(in, DestroyOptions{Strategy: StrategyWarp, Seed: 7, Strength: 1})
	if err != nil {
		t.Fatal(err)
	}
	after := ridgeScore(out, 60, 220)
	if after >= before*0.85 {
		t.Fatalf("warp did not break ridge: before=%g after=%g", before, after)
	}
}

func TestFromToInt16RoundTrip(t *testing.T) {
	in := tone(8000, 2, 440, 0.05, 0.25)
	raw, err := ToInt16LE(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := FromInt16LE(8000, 2, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Samples) != len(in.Samples) {
		t.Fatalf("len %d != %d", len(out.Samples), len(in.Samples))
	}
	var errSum float64
	for i := range in.Samples {
		d := in.Samples[i] - out.Samples[i]
		errSum += d * d
	}
	if errSum/float64(len(in.Samples)) > 1e-6 {
		t.Fatalf("round-trip mse too high: %g", errSum/float64(len(in.Samples)))
	}
}

// ridgeScore measures how smoothly the dominant low-band peak moves over time.
// Continuous Doppler ridges score high; scrambled spectra score lower.
func ridgeScore(p PCM, lowHz, highHz float64) float64 {
	mono := channel(p, 0)
	fftSize := 2048
	hop := fftSize / 4
	win := hann(fftSize)
	frame := make([]float64, fftSize)
	lo := freqToBin(lowHz, fftSize, p.SampleRate)
	hi := freqToBin(highHz, fftSize, p.SampleRate)
	var peaks []float64
	for start := 0; start+fftSize <= len(mono); start += hop {
		fillFrame(frame, mono, win, start)
		spec := fft.FFTReal(frame)
		bestBin := lo
		bestMag := -1.0
		for b := lo; b <= hi && b < len(spec)/2; b++ {
			mag := math.Hypot(real(spec[b]), imag(spec[b]))
			if mag > bestMag {
				bestMag = mag
				bestBin = b
			}
		}
		peaks = append(peaks, float64(bestBin))
	}
	if len(peaks) < 3 {
		return 0
	}
	// Penalize second-difference (jerk) of the peak track.
	var smooth float64
	for i := 2; i < len(peaks); i++ {
		d2 := peaks[i] - 2*peaks[i-1] + peaks[i-2]
		smooth += 1 / (1 + d2*d2)
	}
	return smooth / float64(len(peaks)-2)
}

// speechLike is a gliding harmonic voice gated into syllables.
func speechLike(rate int, seconds, amp float64, seed uint64) PCM {
	rng := rand.New(rand.NewPCG(seed, 99))
	n := int(float64(rate) * seconds)
	s := make([]float64, n)
	phase := 0.0
	for i := range s {
		t := float64(i) / float64(rate)
		f0 := 140 + 35*math.Sin(2*math.Pi*t/0.7+float64(seed))
		phase += 2 * math.Pi * f0 / float64(rate)
		gate := 0.5 + 0.5*math.Sin(2*math.Pi*t/0.35)
		gate = math.Min(1, gate*2.5)
		var v float64
		for k := 1; k*int(f0) < 3000; k++ {
			v += math.Sin(float64(k)*phase) / float64(k)
		}
		s[i] = amp*gate*v*0.5 + 0.001*rng.NormFloat64()
	}
	return PCM{SampleRate: rate, Channels: 1, Samples: s}
}

// naturalSpeech is a voice with the irregularity of real speech: syllables of
// random length and pitch glide, pauses, a wandering phrase pitch, cycle to
// cycle jitter, and formants that move per syllable.
func naturalSpeech(rate int, seconds, amp float64, seed uint64) PCM {
	rng := rand.New(rand.NewPCG(seed, 123))
	n := int(float64(rate) * seconds)
	s := make([]float64, n)
	base := 110 + 80*rng.Float64()
	phase, jit := 0.0, 0.0
	for i := 0; i < n; {
		syl := int((0.12 + 0.25*rng.Float64()) * float64(rate))
		gap := int((0.03 + 0.3*rng.Float64()*rng.Float64()) * float64(rate))
		base = math.Max(80, math.Min(240, base*(1+0.15*rng.NormFloat64())))
		f0a, f0b := base*(1+0.1*rng.NormFloat64()), base*(1+0.1*rng.NormFloat64())
		f1, f2 := 300+600*rng.Float64(), 900+1600*rng.Float64()
		for j := 0; j < syl && i < n; j, i = j+1, i+1 {
			x := float64(j) / float64(syl)
			jit = 0.999*jit + 0.001*rng.NormFloat64()
			f0 := (f0a + (f0b-f0a)*x) * (1 + 0.6*jit)
			phase += 2 * math.Pi * f0 / float64(rate)
			env := math.Sin(math.Pi * x)
			var v float64
			for k := 1; float64(k)*f0 < 3400; k++ {
				fk := float64(k) * f0
				g := 1/(1+math.Pow((fk-f1)/150, 2)) + 0.6/(1+math.Pow((fk-f2)/200, 2)) + 0.05
				v += g * math.Sin(float64(k)*phase) / math.Sqrt(float64(k))
			}
			s[i] = amp * env * v * 0.3
		}
		i += gap
	}
	for i := range s {
		s[i] += 0.002 * rng.NormFloat64()
	}
	return PCM{SampleRate: rate, Channels: 1, Samples: s}
}

func TestFFTMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{16, 64, 1024} {
		x := make([]complex128, n)
		ref := make([]float64, n)
		for i := range x {
			ref[i] = rng.NormFloat64()
			x[i] = complex(ref[i], 0)
		}
		want := fft.FFTReal(ref)
		p := newFFTPlan(n)
		p.forward(x)
		for i := range x {
			if d := x[i] - want[i]; math.Hypot(real(d), imag(d)) > 1e-8 {
				t.Fatalf("n=%d bin %d: got %v want %v", n, i, x[i], want[i])
			}
		}
		p.inverse(x)
		for i := range x {
			if math.Abs(real(x[i])-ref[i]) > 1e-9 {
				t.Fatalf("n=%d inverse mismatch at %d", n, i)
			}
		}
	}
}

func TestRealFFTMatchesComplex(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{16, 256, 4096} {
		x := make([]float64, n)
		c := make([]complex128, n)
		for i := range x {
			x[i] = rng.NormFloat64()
			c[i] = complex(x[i], 0)
		}
		spec := make([]complex128, n)
		rp := newRealPlan(n)
		rp.forward(x, spec)
		cp := newFFTPlan(n)
		cp.forward(c)
		for i := range spec {
			if d := spec[i] - c[i]; math.Hypot(real(d), imag(d)) > 1e-8 {
				t.Fatalf("n=%d bin %d: real %v complex %v", n, i, spec[i], c[i])
			}
		}
		// An edit that keeps conjugate symmetry, as every frame edit does,
		// must invert to the same samples as the real part of a complex
		// inverse.
		for b := 1; b < n/2; b += 3 {
			v := spec[b] * complex(0.3, 0.7)
			spec[b], spec[n-b] = v, complex(real(v), -imag(v))
		}
		spec[0] = complex(real(spec[0]), 0.4) // stray imaginary DC part
		copy(c, spec)
		out := make([]float64, n)
		rp.inverse(spec, out)
		cp.inverse(c)
		for i := range out {
			if math.Abs(out[i]-real(c[i])) > 1e-9 {
				t.Fatalf("n=%d inverse sample %d: real %g complex %g", n, i, out[i], real(c[i]))
			}
		}
	}
}

func TestSTFTReconstructsInput(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	src := make([]float64, 10000)
	for i := range src {
		src[i] = rng.NormFloat64()
	}
	dst := make([]float64, len(src))
	stftProcess(src, dst, 0, 1, 1024, 256, nil)
	for i := 0; i < len(src); i++ {
		if math.Abs(dst[i]-src[i]) > 1e-9 {
			t.Fatalf("sample %d: got %g want %g", i, dst[i], src[i])
		}
	}
}

func TestSeedBehaviour(t *testing.T) {
	in := speechLike(16000, 1.5, 0.2, 2)
	a, _ := Destroy(in, DestroyOptions{Seed: 5})
	b, _ := Destroy(in, DestroyOptions{Seed: 5})
	for i := range a.Samples {
		if a.Samples[i] != b.Samples[i] {
			t.Fatal("a fixed seed must reproduce the output")
		}
	}
	c, _ := Destroy(in, DestroyOptions{})
	d, _ := Destroy(in, DestroyOptions{})
	same := 0
	for i := range c.Samples {
		if c.Samples[i] == d.Samples[i] {
			same++
		}
	}
	if same > len(c.Samples)/20 {
		t.Fatalf("seed 0 must draw fresh randomness each run; %d/%d samples equal", same, len(c.Samples))
	}
}

func TestDestroyIsNotInvertibleFromInputMagnitude(t *testing.T) {
	// The replaced band must not track the original's magnitude: a loud and a
	// quiet band in, the same level out.
	rate := 16000
	loud := tone(rate, 1, 150, 3.0, 0.05) // ~50 dB over the per-bin floor
	quiet := tone(rate, 1, 150, 3.0, 0.004)
	rng := rand.New(rand.NewPCG(11, 12))
	for i := range loud.Samples { // an identical ambient floor under both
		n := 0.002 * rng.NormFloat64()
		loud.Samples[i] += n
		quiet.Samples[i] += n
	}
	a, _ := Destroy(loud, DestroyOptions{Seed: 8})
	b, _ := Destroy(quiet, DestroyOptions{Seed: 8})
	ea, eb := BandEnergy(a, 60, 450), BandEnergy(b, 60, 450)
	if ratio := ea / eb; ratio > 4 || ratio < 0.25 {
		t.Fatalf("output band level follows input level: ratio %g", ratio)
	}
}

func TestDestroyDecorrelatesChannels(t *testing.T) {
	in := chirp(16000, 2, 80, 200, 2.0, 0.4)
	rng := rand.New(rand.NewPCG(13, 14))
	for i := 0; i < in.frames(); i++ { // identical ambient noise on both channels
		n := 0.01 * rng.NormFloat64()
		in.Samples[2*i] += n
		in.Samples[2*i+1] += n
	}
	out, err := Destroy(in, DestroyOptions{Seed: 12})
	if err != nil {
		t.Fatal(err)
	}
	// Compare only the replaced band; out-of-band ambient noise is untouched.
	banded, _ := Strip(out, StripOptions{LowHz: 60, HighHz: 450, KeepTonal: true})
	l, r := channel(banded, 0), channel(banded, 1)
	var sl, sr, slr float64
	for i := range l {
		sl += l[i] * l[i]
		sr += r[i] * r[i]
		slr += l[i] * r[i]
	}
	if corr := slr / math.Sqrt(sl*sr+1e-30); math.Abs(corr) > 0.3 {
		t.Fatalf("channels still correlated: %g", corr)
	}
}

func TestDownmixRemovesInterChannelCues(t *testing.T) {
	in := tone(16000, 2, 700, 0.5, 0.3)
	for i := 0; i < in.frames(); i++ {
		in.Samples[2*i+1] = -in.Samples[2*i]
	}
	out, err := Strip(in, StripOptions{Downmix: true, KeepTonal: true})
	if err != nil {
		t.Fatal(err)
	}
	if e := BandEnergy(out, 600, 800); e > 1e-6 {
		t.Fatalf("opposite channels should cancel on downmix, energy %g", e)
	}
}

// NOPPLER_SPEECH_WAV, a space-separated list of 16-bit PCM WAV files of real
// speech, replaces the scenes' synthetic talker. The learned classifier does
// not hear the synthetic one as speech, so without it destroy's auto
// strategy is never tested where it keeps the band under a voice.
var realSpeech = sync.OnceValue(func() []float64 {
	var out []float64
	for _, p := range strings.Fields(os.Getenv("NOPPLER_SPEECH_WAV")) {
		x, rate, err := readWAV16(p)
		if err != nil {
			panic(err)
		}
		out = append(out, resampleTo(x, rate, 48000)...)
	}
	return out
})

// sceneSpeech is the talker for a scene: the synthetic one, or the real
// recordings looped at its level.
func sceneSpeech(rate int, secs, amp float64, seed uint64) []float64 {
	syn := speechLike(rate, secs, amp, seed).Samples
	real := realSpeech()
	if len(real) == 0 || amp == 0 {
		return syn
	}
	x := resampleTo(real, 48000, rate)
	off := int(seed*7919) % len(x)
	out := make([]float64, len(syn))
	var es, er float64
	for i := range out {
		out[i] = x[(off+i)%len(x)]
		es += syn[i] * syn[i]
		er += out[i] * out[i]
	}
	g := math.Sqrt(es / math.Max(er, 1e-12))
	for i := range out {
		out[i] *= g
	}
	return out
}

func readWAV16(path string) ([]float64, int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	rate, chans := 0, 1
	for i := 12; i+8 <= len(b); {
		id, n := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:]))
		body := b[i+8 : min(len(b), i+8+n)]
		switch id {
		case "fmt ":
			chans = int(binary.LittleEndian.Uint16(body[2:]))
			rate = int(binary.LittleEndian.Uint32(body[4:]))
		case "data":
			out := make([]float64, len(body)/2/chans)
			for k := range out {
				out[k] = float64(int16(binary.LittleEndian.Uint16(body[2*k*chans:]))) / 32768
			}
			return out, rate, nil
		}
		i += 8 + n + n%2
	}
	return nil, 0, os.ErrInvalid
}
