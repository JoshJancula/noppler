// Package dsp provides pure-Go audio transforms that disrupt Doppler-style
// low-frequency geolocation signals. It does not call FFmpeg or use CGO.
//
// Strip and Destroy are the two modes and Analyze is the read-only report.
// docs/architecture.md shows the order of their stages and the file each
// one lives in.
package dsp

import "fmt"

// PCM is interleaved float64 audio in [-1, 1].
type PCM struct {
	SampleRate int
	Channels   int
	Samples    []float64
}

func (p PCM) validate() error {
	if p.SampleRate <= 0 {
		return fmt.Errorf("dsp: invalid sample rate %d", p.SampleRate)
	}
	if p.Channels <= 0 {
		return fmt.Errorf("dsp: invalid channels %d", p.Channels)
	}
	if len(p.Samples)%p.Channels != 0 {
		return fmt.Errorf("dsp: sample length %d not divisible by channels %d", len(p.Samples), p.Channels)
	}
	return nil
}

func (p PCM) frames() int {
	if p.Channels == 0 {
		return 0
	}
	return len(p.Samples) / p.Channels
}

func channel(p PCM, ch int) []float64 {
	n := p.frames()
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		out[i] = p.Samples[i*p.Channels+ch]
	}
	return out
}

// extractChannel copies one channel into dst (len(dst) == p.frames()).
func extractChannel(p PCM, ch int, dst []float64) {
	for i := range dst {
		dst[i] = p.Samples[i*p.Channels+ch]
	}
}

// extractMean writes the average of all channels of p to dst.
func extractMean(p PCM, dst []float64) {
	inv := 1 / float64(p.Channels)
	for i := range dst {
		var sum float64
		for c := 0; c < p.Channels; c++ {
			sum += p.Samples[i*p.Channels+c]
		}
		dst[i] = sum * inv
	}
}

// copyFirstChannel overwrites every other channel of p with channel 0.
func copyFirstChannel(p PCM) {
	for i := 0; i < p.frames(); i++ {
		v := p.Samples[i*p.Channels]
		for c := 1; c < p.Channels; c++ {
			p.Samples[i*p.Channels+c] = v
		}
	}
}

// FromInt16LE converts interleaved little-endian int16 samples to float64 PCM.
func FromInt16LE(rate, chans int, raw []byte) (PCM, error) {
	if len(raw)%2 != 0 {
		return PCM{}, fmt.Errorf("dsp: odd byte length")
	}
	n := len(raw) / 2
	if chans <= 0 || n%chans != 0 {
		return PCM{}, fmt.Errorf("dsp: bad channel layout")
	}
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		v := int16(uint16(raw[2*i]) | uint16(raw[2*i+1])<<8)
		samples[i] = float64(v) / 32768.0
	}
	return PCM{SampleRate: rate, Channels: chans, Samples: samples}, nil
}

// ToInt16LE converts float64 PCM to interleaved little-endian int16 bytes.
func ToInt16LE(p PCM) ([]byte, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	out := make([]byte, len(p.Samples)*2)
	for i, s := range p.Samples {
		v := int16(min(max(s, -1), 1) * 32767)
		out[2*i] = byte(v)
		out[2*i+1] = byte(v >> 8)
	}
	return out, nil
}
