package dsp

import (
	"math"
	"math/bits"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/mjibson/go-dsp/fft"
)

func nextPow2(n int) int {
	if n <= 1 {
		return 1
	}
	return 1 << bits.Len(uint(n-1))
}

func hann(n int) []float64 {
	w := make([]float64, n)
	if n == 1 {
		w[0] = 1
		return w
	}
	for i := 0; i < n; i++ {
		w[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(n-1)))
	}
	return w
}

// frameEdit mutates one STFT spectrum in place (length = fftSize).
type frameEdit func(spectrum []complex128, frameIndex int)

// stftGeometry normalises FFT size and hop the same way everywhere so the
// analysis and synthesis passes see identical frames.
func stftGeometry(fftSize, hop int) (int, int) {
	fftSize = nextPow2(max(fftSize, 16))
	if hop < 1 || hop > fftSize {
		hop = fftSize / 4
	}
	return fftSize, hop
}

// frameOffset is how far before sample 0 the first frame starts. Padding the
// signal this way means every real sample is covered by the full set of
// overlapping frames, so overlap-add needs no edge special-casing and edits
// cannot be amplified where the window tapers to zero.
func frameOffset(fftSize, hop int) int { return fftSize - hop }

// frameCount is the number of frames for an n-sample signal.
func frameCount(n, fftSize, hop int) int {
	if n <= 0 {
		return 0
	}
	return (n + frameOffset(fftSize, hop) + hop - 1) / hop
}

// fillFrame loads the windowed frame starting at start (zero-padded outside
// the signal).
func fillFrame(frame, src, win []float64, start int) {
	for i := range frame {
		var s float64
		if idx := start + i; idx >= 0 && idx < len(src) {
			s = src[idx]
		}
		frame[i] = s * win[i]
	}
}

// stftProcess runs src through analysis → edit → synthesis and writes the
// result to dst[dstOff + i*dstStride] (so one channel of an interleaved buffer
// can be written in place). Overlap-add uses a ring of fftSize samples, so
// memory does not grow with the signal.
func stftProcess(src, dst []float64, dstOff, dstStride, fftSize, hop int, edit frameEdit) {
	stftProcessSome(src, dst, dstOff, dstStride, fftSize, hop, nil, edit)
}

// stftProcessSome is stftProcess where touch (when non-nil) says which frames
// edit would change. Other frames skip both transforms: the inverse of an
// unedited spectrum is just the windowed frame.
func stftProcessSome(src, dst []float64, dstOff, dstStride, fftSize, hop int, touch func(frame int) bool, edit frameEdit) {
	fftSize, hop = stftGeometry(fftSize, hop)
	n := len(src)
	win := hann(fftSize)
	plan := newRealPlan(fftSize)
	spec := make([]complex128, fftSize)
	frame := make([]float64, fftSize)
	ola := make([]float64, fftSize)
	norm := make([]float64, fftSize)
	mask := fftSize - 1
	off := frameOffset(fftSize, hop)

	for k := 0; k < frameCount(n, fftSize, hop); k++ {
		start := k*hop - off
		fillFrame(frame, src, win, start)
		if touch == nil || touch(k) {
			plan.forward(frame, spec)
			if edit != nil {
				edit(spec, k)
			}
			plan.inverse(spec, frame)
		}
		for i := 0; i < fftSize; i++ {
			j := (start + i) & mask
			ola[j] += frame[i] * win[i]
			norm[j] += win[i] * win[i]
		}
		// Samples before the next frame's start are complete.
		for i := max(start, 0); i < start+hop && i < n; i++ {
			j := i & mask
			if norm[j] > 1e-12 {
				dst[dstOff+i*dstStride] = ola[j] / norm[j]
			} else {
				dst[dstOff+i*dstStride] = 0
			}
		}
		for i := start; i < start+hop; i++ {
			j := i & mask
			ola[j], norm[j] = 0, 0
		}
	}
}

// stftAnalyze calls fn with the complex spectrum of every frame. The slice is
// reused between calls.
func stftAnalyze(src []float64, fftSize, hop int, fn func(frame int, spec []complex128)) {
	fftSize, hop = stftGeometry(fftSize, hop)
	win := hann(fftSize)
	plan := newRealPlan(fftSize)
	spec := make([]complex128, fftSize)
	frame := make([]float64, fftSize)
	off := frameOffset(fftSize, hop)
	for k := 0; k < frameCount(len(src), fftSize, hop); k++ {
		fillFrame(frame, src, win, k*hop-off)
		plan.forward(frame, spec)
		fn(k, spec)
	}
}

// stftAnalyzeParallel is stftAnalyze spread over workers. fn(w, frame, spec)
// runs concurrently; it may write only to slots for its frame or to worker
// w's own scratch. spec is reused by the worker.
func stftAnalyzeParallel(src []float64, fftSize, hop int, fn func(w, frame int, spec []complex128)) {
	fftSize, hop = stftGeometry(fftSize, hop)
	win := hann(fftSize)
	off := frameOffset(fftSize, hop)
	type scratch struct {
		plan  *realPlan
		spec  []complex128
		frame []float64
	}
	sc := make([]scratch, workerCount())
	for w := range sc {
		sc[w] = scratch{newRealPlan(fftSize), make([]complex128, fftSize), make([]float64, fftSize)}
	}
	parallelFor(frameCount(len(src), fftSize, hop), func(w, k int) {
		s := sc[w]
		fillFrame(s.frame, src, win, k*hop-off)
		s.plan.forward(s.frame, s.spec)
		fn(w, k, s.spec)
	})
}

func binFreq(bin, fftSize, sampleRate int) float64 {
	return float64(bin) * float64(sampleRate) / float64(fftSize)
}

func freqToBin(hz float64, fftSize, sampleRate int) int {
	return min(max(int(math.Round(hz*float64(fftSize)/float64(sampleRate))), 0), fftSize/2)
}

// BandEnergy estimates energy in [lowHz, highHz] via windowed FFT magnitudes.
func BandEnergy(p PCM, lowHz, highHz float64) float64 {
	if p.validate() != nil || len(p.Samples) == 0 {
		return 0
	}
	var total float64
	for c := 0; c < p.Channels; c++ {
		total += bandEnergyMono(channel(p, c), p.SampleRate, lowHz, highHz)
	}
	return total
}

func bandEnergyMono(mono []float64, rate int, lowHz, highHz float64) float64 {
	fftSize := 2048
	if len(mono) < fftSize {
		fftSize = nextPow2(len(mono))
		if fftSize < 16 {
			return 0
		}
	}
	hop := fftSize / 4
	win := hann(fftSize)
	frame := make([]float64, fftSize)
	lo := freqToBin(lowHz, fftSize, rate)
	hi := freqToBin(highHz, fftSize, rate)
	if hi < lo {
		lo, hi = hi, lo
	}
	var sum float64
	for start := 0; start+fftSize <= len(mono); start += hop {
		fillFrame(frame, mono, win, start)
		spec := fft.FFTReal(frame)
		for b := lo; b <= hi && b < len(spec)/2; b++ {
			re, im := real(spec[b]), imag(spec[b])
			sum += re*re + im*im
		}
	}
	return sum
}

// workerCount is how many goroutines parallelFor uses.
func workerCount() int { return max(1, runtime.GOMAXPROCS(0)) }

// parallelFor calls fn(w, i) for every i in [0, n), spread over
// workerCount() goroutines; w (0 <= w < workerCount()) names the goroutine,
// for per-worker scratch. Results must go to slots indexed by i, so the
// outcome does not depend on scheduling.
func parallelFor(n int, fn func(w, i int)) {
	nw := min(workerCount(), n)
	if nw <= 1 {
		for i := range n {
			fn(0, i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := range nw {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(w, i)
			}
		})
	}
	wg.Wait()
}
