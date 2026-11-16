package dsp

import (
	"math"

	"github.com/JoshJancula/noppler/internal/dsp/yamnet"
)

// SoundFinding is a stretch that a learned sound classifier (YAMNet, trained
// on AudioSet) hears as an aircraft. It knows nothing about Doppler or
// geometry: it says what the sound is like, not where it came from, and it
// confuses some road traffic, trains and fans with aircraft (measured in
// local/planning/2026-11-12-real-clips.md, step A). Always possible, never
// counted on its own.
type SoundFinding struct {
	FromSec, ToSec, PeakSec float64
	// Score is the classifier's aircraft probability at the peak (0-1).
	Score float64
	// Traffic marks a peak where the classifier also hears road traffic as
	// strongly or more strongly.
	Traffic bool
}

const (
	// soundHopSamples spaces the classifier's 0.975 s patches 0.24 s apart.
	// At YAMNet's own 0.48 s hop a short sound can fall across two patches
	// and score low in both; measured on user clips, 0.24 s recovered it.
	soundHopSamples = 3840
	// soundGainHalf is half the stretch whose level sets each patch's gain.
	// Phone audio is quiet and the classifier is level-sensitive: at the
	// recorded level user clips read as silence.
	soundGainHalf = 2 * yamnet.SampleRate
	soundRMS      = 0.1
	// aircraftScore is the score a patch needs. Measured (step B): see
	// planning.
	aircraftScore = 0.25
	// soundJoinSec joins flagged patches closer than this into one stretch:
	// one plane overhead scores in bursts (a recorded flyover gave four stretches
	// within 18 s at 2 s).
	soundJoinSec = 5.0
)

var aircraftClasses = []int{yamnet.ClassAircraft, yamnet.ClassAircraftEng, yamnet.ClassJetEngine, yamnet.ClassPropeller, yamnet.ClassHelicopter, yamnet.ClassFixedWing}
var trafficClasses = []int{yamnet.ClassVehicle, yamnet.ClassMotorVehicle, yamnet.ClassCar, yamnet.ClassCarPassing, yamnet.ClassTraffic}

// soundScores returns each patch's aircraft and traffic scores and the
// patch hop in seconds.
func soundScores(mono []float64, rate int) (air, traffic []float64, hopSec float64) {
	x := resampleTo(mono, rate, yamnet.SampleRate)
	const p = yamnet.PatchSamples
	if len(x) < p {
		x = append(x, make([]float64, p-len(x))...)
	}
	n := 1 + (len(x)-p+soundHopSamples-1)/soundHopSamples
	if pad := (n-1)*soundHopSamples + p - len(x); pad > 0 {
		x = append(x, make([]float64, pad)...)
	}
	// Prefix sums of squares for each patch's gain.
	sq := make([]float64, len(x)+1)
	for i, v := range x {
		sq[i+1] = sq[i] + v*v
	}
	m := yamnet.Load()
	air, traffic = make([]float64, n), make([]float64, n)
	parallelFor(n, func(_, k int) {
		st := k * soundHopSamples
		c := st + p/2
		lo, hi := max(0, c-soundGainHalf), min(len(x), c+soundGainHalf)
		g := soundRMS / math.Max(math.Sqrt((sq[hi]-sq[lo])/float64(hi-lo)), 1e-6)
		seg := make([]float32, p)
		for i := range seg {
			seg[i] = float32(math.Max(-1, math.Min(1, x[st+i]*g)))
		}
		s := m.Scores(seg)
		for _, c := range aircraftClasses {
			air[k] = math.Max(air[k], float64(s[c]))
		}
		for _, c := range trafficClasses {
			traffic[k] = math.Max(traffic[k], float64(s[c]))
		}
	})
	return air, traffic, float64(soundHopSamples) / yamnet.SampleRate
}

// aircraftSounds lists the stretches whose patches score as aircraft.
func aircraftSounds(mono []float64, rate int) []SoundFinding {
	air, traffic, hop := soundScores(mono, rate)
	patch := float64(yamnet.PatchSamples) / yamnet.SampleRate
	total := float64(len(mono)) / float64(rate)
	out := []SoundFinding{}
	for k, a := range air {
		if a < aircraftScore {
			continue
		}
		from := float64(k) * hop
		to := math.Min(from+patch, total)
		if n := len(out); n > 0 && from-out[n-1].ToSec <= soundJoinSec {
			f := &out[n-1]
			f.ToSec = math.Max(f.ToSec, to)
			if a > f.Score {
				f.Score, f.PeakSec, f.Traffic = a, from+patch/2, traffic[k] >= a
			}
			continue
		}
		out = append(out, SoundFinding{FromSec: from, ToSec: to, PeakSec: math.Min(from+patch/2, total), Score: a, Traffic: traffic[k] >= a})
	}
	return out
}

// resampleTo converts x from rate from to rate to with a Hann-windowed sinc
// low-pass at 95 % of the lower Nyquist.
func resampleTo(x []float64, from, to int) []float64 {
	if from == to {
		return append([]float64(nil), x...)
	}
	ratio := float64(from) / float64(to)
	fc := 0.95 * 0.5 * math.Min(1, 1/ratio) // cycles per input sample
	const zeros = 16
	half := int(math.Ceil(zeros / (2 * fc)))
	n := int(float64(len(x)) / ratio)
	out := make([]float64, n)
	parallelFor((n+4095)/4096, func(_, blk int) {
		for i := blk * 4096; i < min(n, (blk+1)*4096); i++ {
			t := float64(i) * ratio
			c := int(t)
			var s, wsum float64
			for j := c - half + 1; j <= c+half; j++ {
				if j < 0 || j >= len(x) {
					continue
				}
				d := float64(j) - t
				w := 0.5 + 0.5*math.Cos(math.Pi*d/float64(half))
				arg := 2 * fc * d
				sinc := 1.0
				if arg != 0 {
					sinc = math.Sin(math.Pi*arg) / (math.Pi * arg)
				}
				k := w * sinc
				s += x[j] * k
				wsum += k
			}
			if wsum != 0 {
				out[i] = s / wsum
			}
		}
	})
	return out
}
