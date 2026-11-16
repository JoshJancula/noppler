package dsp

import (
	crand "crypto/rand"
	"encoding/binary"
	"math"
	"math/rand/v2"
)

// newRNG returns a ChaCha8 stream. Seed 0 draws 256 bits from crypto/rand, so
// the randomness cannot be searched for or replayed. A non-zero seed is only
// 64 bits of entropy and exists for reproducible tests; do not use it when the
// output is meant to resist analysis.
func newRNG(seed int64) *rand.ChaCha8 {
	var key [32]byte
	if seed == 0 {
		if _, err := crand.Read(key[:]); err != nil {
			panic("dsp: crypto/rand unavailable: " + err.Error())
		}
	} else {
		binary.LittleEndian.PutUint64(key[:], uint64(seed))
	}
	return rand.NewChaCha8(key)
}

// source wraps a ChaCha8 stream with the float helpers the transforms use.
type source struct{ r *rand.ChaCha8 }

// sub derives an independent stream (one per channel) from the parent.
func (s source) sub() source {
	var key [32]byte
	_, _ = s.r.Read(key[:])
	return source{rand.NewChaCha8(key)}
}

// float returns a uniform value in [0, 1).
func (s source) float() float64 { return float64(s.r.Uint64()>>11) / (1 << 53) }

// signed returns a uniform value in (-1, 1).
func (s source) signed() float64 { return s.float()*2 - 1 }

// rayleigh returns a Rayleigh-distributed value with scale 1.
func (s source) rayleigh() float64 {
	u := s.float()
	if u < 1e-12 {
		u = 1e-12
	}
	return math.Sqrt(-2 * math.Log(u))
}

// phasor returns a unit complex number with uniform random phase.
func (s source) phasor() complex128 {
	a := s.float() * 2 * math.Pi
	return complex(math.Cos(a), math.Sin(a))
}
