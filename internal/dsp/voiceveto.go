package dsp

import (
	"math"
	"sync"

	"github.com/JoshJancula/noppler/internal/dsp/yamnet"
)

// Voices that the pass search takes for passes despite the voice mask
// (voice.go).
//
// A falling syllable, or a phrase ending in a pitch drop, lines up with a
// Doppler guess often enough that the search found passes on 21 of 120 real
// speech clips (FSD50K). Removing them cleared the voice's harmonics, and in
// destroy replaced the low band for 14 s around each, which left the voice
// unrecognizable. The search sees only the pitch track; a learned classifier
// hears what the sound is. A pass is dropped when, within voiceVetoSec of
// closest approach, YAMNet hears speech and no vehicle at all. Measured on
// the same clips: speech passes on 2 of 120 clips instead of 21; passes on 35
// of 95 car, 29 of 99 train and 14 of 36 aircraft clips all kept. A faint
// aircraft the classifier cannot hear under loud talking is left as well.
const (
	voiceVetoSec    = 3.0
	voiceSpeechMin  = 0.2
	voiceVehicleMax = 0.2
	// AudioSet classes: Speech, Child speech, Conversation, Narration; and
	// Vehicle through Engine starting (road, rail, air, water, engines).
	voiceSpeechFirst, voiceSpeechLast   = 0, 3
	voiceVehicleFirst, voiceVehicleLast = 294, 345
)

// voiceVeto scores classifier patches on demand: only those near a found
// pass are ever needed.
type voiceVeto struct {
	x      []float64 // at yamnet.SampleRate, padded to whole patches
	sq     []float64 // prefix sums of squares, for each patch's gain
	n      int
	mu     sync.Mutex
	scores map[int][2]float64 // patch -> speech, vehicle
}

func newVoiceVeto(mono []float64, rate int) *voiceVeto {
	x := resampleTo(mono, rate, yamnet.SampleRate)
	const p = yamnet.PatchSamples
	if len(x) < p {
		x = append(x, make([]float64, p-len(x))...)
	}
	n := 1 + (len(x)-p+soundHopSamples-1)/soundHopSamples
	if pad := (n-1)*soundHopSamples + p - len(x); pad > 0 {
		x = append(x, make([]float64, pad)...)
	}
	sq := make([]float64, len(x)+1)
	for i, v := range x {
		sq[i+1] = sq[i] + v*v
	}
	return &voiceVeto{x: x, sq: sq, n: n, scores: map[int][2]float64{}}
}

func (v *voiceVeto) score(ks []int) {
	v.mu.Lock()
	var todo []int
	for _, k := range ks {
		if _, ok := v.scores[k]; !ok {
			todo = append(todo, k)
		}
	}
	v.mu.Unlock()
	if len(todo) == 0 {
		return
	}
	m := yamnet.Load()
	out := make([][2]float64, len(todo))
	parallelFor(len(todo), func(_, i int) {
		st := todo[i] * soundHopSamples
		c := st + yamnet.PatchSamples/2
		lo, hi := max(0, c-soundGainHalf), min(len(v.x), c+soundGainHalf)
		g := soundRMS / math.Max(math.Sqrt((v.sq[hi]-v.sq[lo])/float64(hi-lo)), 1e-6)
		seg := make([]float32, yamnet.PatchSamples)
		for j := range seg {
			seg[j] = float32(math.Max(-1, math.Min(1, v.x[st+j]*g)))
		}
		s := m.Scores(seg)
		for c := voiceSpeechFirst; c <= voiceSpeechLast; c++ {
			out[i][0] = math.Max(out[i][0], float64(s[c]))
		}
		for c := voiceVehicleFirst; c <= voiceVehicleLast; c++ {
			out[i][1] = math.Max(out[i][1], float64(s[c]))
		}
	})
	v.mu.Lock()
	for i, k := range todo {
		v.scores[k] = out[i]
	}
	v.mu.Unlock()
}

// voice reports whether the classifier hears speech and no vehicle within
// voiceVetoSec of t.
func (v *voiceVeto) voice(t float64) bool { return v.heard(t, voiceVetoSec) }

func (v *voiceVeto) heard(t, within float64) bool {
	speech, vehicle := v.levels(t, within)
	return speech > voiceSpeechMin && vehicle < voiceVehicleMax
}

// levels are the most speech-like and most vehicle-like scores within
// `within` seconds of t.
func (v *voiceVeto) levels(t, within float64) (speech, vehicle float64) {
	hop := float64(soundHopSamples) / yamnet.SampleRate
	half := float64(yamnet.PatchSamples) / yamnet.SampleRate / 2
	var ks []int
	for k := max(0, int(math.Ceil((t-within-half)/hop))); k < v.n && float64(k)*hop+half-t <= within; k++ {
		ks = append(ks, k)
	}
	if len(ks) == 0 {
		return 0, 0
	}
	v.score(ks)
	v.mu.Lock()
	for _, k := range ks {
		speech, vehicle = math.Max(speech, v.scores[k][0]), math.Max(vehicle, v.scores[k][1])
	}
	v.mu.Unlock()
	return speech, vehicle
}

// voiceFrameSec is how far around a moment voiceAt looks: about one
// classifier patch.
const voiceFrameSec = 0.5

// voiceAt reports whether the classifier hears speech and no vehicle at t.
func (v *voiceVeto) voiceAt(t float64) bool { return v.heard(t, voiceFrameSec) }

// spare drops tm's lines in frames where only a voice is heard: a voice
// holding its pitch makes steady lines and a family like an engine's, and
// clearing them cut the voice. Lines below voiceFloorHz stay: no voice
// holds a pitch that low, and a 45 Hz drone spared under speech was the
// one steady tone left in a real clip. v may be nil.
func (v *voiceVeto) spare(tm *tonalMap, fftSize, hop, rate int) {
	if v == nil || tm == nil {
		return
	}
	floor := freqToBin(voiceFloorHz, fftSize, rate)
	for f, bins := range tm.frames {
		if len(bins) == 0 || !v.voiceAt(float64(f*hop-frameOffset(fftSize, hop)+fftSize/2)/float64(rate)) {
			continue
		}
		low := bins[:0:0]
		for _, b := range bins {
			if b < floor {
				low = append(low, b)
			}
		}
		if len(low) == 0 {
			delete(tm.frames, f)
		} else {
			tm.frames[f] = low
		}
	}
}

// voiceFloorHz is below the lowest steady speaking pitch of an adult voice.
const voiceFloorHz = 65.0

// destroyAutoSpeechMin is the speech score auto needs to keep the band;
// engines scored 0.2-0.25 as speech on aircraft clips.
const destroyAutoSpeechMin = 0.3

// speechShare is, per STFT frame, 1 where the classifier hears speech and
// no vehicle within hold seconds, fading to 0 over fade seconds.
//
// Speech with a vehicle once counted too, and an engine heard as faint
// speech kept the band untouched: two third-party detectors still found
// passes at 65-170 Hz in auto's output of 4 real vehicle clips, each where
// the classifier heard both. Requiring no vehicle and speech
// above destroyAutoSpeechMin cut the time kept on aircraft clips from
// 22-25% to 2-3% and on 120 real speech clips from 76% to 69%.
func (v *voiceVeto) speechShare(frames, fftSize, hop, rate int, hold, fade float64) []float64 {
	out := make([]float64, frames)
	ramp := max(1, int(fade*float64(rate)/float64(hop)))
	last := -2 * ramp
	for f := range out {
		t := float64(f*hop-frameOffset(fftSize, hop)+fftSize/2) / float64(rate)
		if speech, vehicle := v.levels(t, hold); speech > destroyAutoSpeechMin && vehicle < voiceVehicleMax {
			last = f
		}
		out[f] = math.Max(0, 1-float64(f-last)/float64(ramp))
	}
	last = frames + 2*ramp
	for f := frames - 1; f >= 0; f-- {
		if out[f] == 1 {
			last = f
		}
		out[f] = math.Max(out[f], 1-float64(last-f)/float64(ramp))
	}
	return out
}

// filter returns the passes that are not a voice.
func (v *voiceVeto) filter(ps []dopGuess) []dopGuess {
	out := ps[:0:0]
	for _, p := range ps {
		if !v.voice(p.t0) {
			out = append(out, p)
		}
	}
	return out
}
