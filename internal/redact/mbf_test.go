package redact

import (
	"math"
	"os"
	"testing"
)

// mbfReference reads testdata/mbf_ref.f32: a generated 3x112x112 crop, a
// unit direction (512), onnxruntime's raw embedding (512), and torch
// autograd's gradient of the cosine with the direction (3x112x112).
func mbfReference(t testing.TB) (crop tensor, v, emb []float32, grad []float32) {
	t.Helper()
	raw, err := os.ReadFile("testdata/mbf_ref.f32")
	if err != nil {
		t.Fatal(err)
	}
	vals := floats(raw)
	const n = 3 * mbfSize * mbfSize
	if len(vals) != 2*n+1024 {
		t.Fatalf("reference has %d values", len(vals))
	}
	crop = tensor{3, mbfSize, mbfSize, vals[:n]}
	return crop, vals[n : n+512], vals[n+512 : n+1024], vals[n+1024:]
}

func TestMBFMatchesReference(t *testing.T) {
	net, err := loadMBF()
	if err != nil {
		t.Fatal(err)
	}
	crop, v, want, wantGrad := mbfReference(t)
	var tape mbfTape
	got := net.forward(crop, &tape)
	worst := 0.0
	for i := range want {
		worst = max(worst, math.Abs(float64(got[i]-want[i])))
	}
	t.Logf("embedding max difference %.2g", worst)
	if worst > 1e-4 {
		t.Fatalf("embedding differs from onnxruntime by %v", worst)
	}

	_, gEmb := cosineGrad(got, v)
	grad := net.backward(&tape, gEmb)
	var num, den, peak float64
	for i, w := range wantGrad {
		d := float64(grad.d[i] - w)
		num += d * d
		den += float64(w) * float64(w)
		peak = max(peak, math.Abs(float64(w)))
	}
	rel := math.Sqrt(num / den)
	t.Logf("gradient relative difference %.2g (peak %.3g)", rel, peak)
	if rel > 1e-3 {
		t.Fatalf("gradient differs from torch: relative %v", rel)
	}
}

func TestMBFWeightsSize(t *testing.T) {
	if _, err := decodeMBF(mbfBlob[:len(mbfBlob)-4]); err == nil {
		t.Fatal("short weights decoded")
	}
}

// BenchmarkMBFStep times one cloak optimisation step's network work: a
// forward and a backward pass at 112x112.
func BenchmarkMBFStep(b *testing.B) {
	net, err := loadMBF()
	if err != nil {
		b.Fatal(err)
	}
	crop, v, _, _ := mbfReference(b)
	var tape mbfTape
	for b.Loop() {
		_, g := cosineGrad(net.forward(crop, &tape), v)
		net.backward(&tape, g)
	}
}
