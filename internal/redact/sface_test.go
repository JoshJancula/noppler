package redact

import (
	"math"
	"os"
	"testing"
)

// sfaceReference reads testdata/sface_ref.f32: a generated 3x112x112 crop and
// onnxruntime's raw embedding for it (the model fed the crop times 255).
func sfaceReference(t testing.TB) (crop tensor, emb []float32) {
	t.Helper()
	raw, err := os.ReadFile("testdata/sface_ref.f32")
	if err != nil {
		t.Fatal(err)
	}
	vals := floats(raw)
	const n = 3 * sfaceSize * sfaceSize
	if len(vals) != n+sfaceDim {
		t.Fatalf("reference has %d values", len(vals))
	}
	return tensor{3, sfaceSize, sfaceSize, vals[:n]}, vals[n:]
}

func TestSFaceMatchesReference(t *testing.T) {
	net, err := loadSFace()
	if err != nil {
		t.Fatal(err)
	}
	crop, want := sfaceReference(t)
	got := net.forward(crop)
	worst := 0.0
	for i := range want {
		worst = max(worst, math.Abs(float64(got[i]-want[i])))
	}
	t.Logf("embedding max difference %.2g", worst)
	if worst > 1e-4 {
		t.Fatalf("embedding differs from onnxruntime by %v", worst)
	}
}

func TestSFaceWeightsSize(t *testing.T) {
	if _, err := decodeSFace(sfaceBlob[:len(sfaceBlob)-4]); err == nil {
		t.Fatal("short weights decoded")
	}
	if _, err := decodeSFace(append(append([]byte{}, sfaceBlob...), 0, 0, 0, 0)); err == nil {
		t.Fatal("long weights decoded")
	}
}

// BenchmarkSFaceForward times one embedding of a 112x112 crop.
func BenchmarkSFaceForward(b *testing.B) {
	net, err := loadSFace()
	if err != nil {
		b.Fatal(err)
	}
	crop, _ := sfaceReference(b)
	for b.Loop() {
		net.forward(crop)
	}
}
