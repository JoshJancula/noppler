package yamnet

import (
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// chirp.txt holds the reference model's (ONNX export of YAMNet v1, float32)
// scores and log-mel patch for the signal below.
func chirpSignal() []float32 {
	x := make([]float32, PatchSamples)
	s := uint64(1)
	for i := range x {
		s = (s*1103515245 + 12345) % (1 << 31)
		t := float64(i) / SampleRate
		v := 0.2*math.Sin(2*math.Pi*(110*t+40*t*t)) + 0.1*math.Sin(2*math.Pi*1300*t) + 0.05*(float64(s)/(1<<31)-0.5)
		x[i] = float32(v)
	}
	return x
}

func readFixture(t *testing.T) (scores, mel []float64) {
	t.Helper()
	b, err := os.ReadFile("testdata/chirp.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	parse := func(s string) []float64 {
		var out []float64
		for _, f := range strings.Fields(s) {
			v, err := strconv.ParseFloat(f, 64)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	return parse(lines[0]), parse(lines[1])
}

func TestMatchesReferenceModel(t *testing.T) {
	want, wantMel := readFixture(t)
	m := Load()
	x := chirpSignal()
	mel := m.logMel(x)
	var melErr float64
	for i, v := range mel {
		melErr = math.Max(melErr, math.Abs(float64(v)-wantMel[i]))
	}
	got := m.Scores(x)
	var scoreErr float64
	best := 0
	for k, v := range got {
		scoreErr = math.Max(scoreErr, math.Abs(float64(v)-want[k]))
		if v > got[best] {
			best = k
		}
	}
	wantBest := 0
	for k, v := range want {
		if v > want[wantBest] {
			wantBest = k
		}
	}
	// The weights are float16, so small differences are expected.
	if melErr > 0.05 || scoreErr > 0.02 || best != wantBest {
		t.Fatalf("log-mel err %.4f, score err %.4f, top class %d want %d", melErr, scoreErr, best, wantBest)
	}
	t.Logf("log-mel err %.4f, score err %.4f", melErr, scoreErr)
}

func TestHalfToFloat(t *testing.T) {
	for h, want := range map[uint16]float32{0x3c00: 1, 0xc000: -2, 0x0001: 1.0 / (1 << 24), 0x7bff: 65504, 0x0000: 0} {
		if got := halfToFloat(h); got != want {
			t.Errorf("%#x: got %v want %v", h, got, want)
		}
	}
}
