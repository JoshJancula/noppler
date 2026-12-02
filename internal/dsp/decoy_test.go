package dsp

import "testing"

// Strip's decoys are passes the search takes for real ones, and they stay
// inside the kept band.
func TestStripDecoysInBand(t *testing.T) {
	if testing.Short() {
		t.Skip("scene-level attack skipped in -short")
	}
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
