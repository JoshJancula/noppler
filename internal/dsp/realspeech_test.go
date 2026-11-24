package dsp

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
	"sync"
)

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
