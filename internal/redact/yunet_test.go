package redact

import (
	"encoding/binary"
	"image"
	"math"
	"os"
	"testing"
)

// TestYuNetMatchesReference runs the network on a generated 160x128 input
// and compares every head output with OpenCV's for the original ONNX model
// (testdata/yunet_ref.f32: cls, obj, bbox, then kps, each at strides 8, 16, 32,
// in row-major cell order with the 4 box and 10 landmark values per cell interleaved).
func TestYuNetMatchesReference(t *testing.T) {
	net, err := loadYuNet()
	if err != nil {
		t.Fatal(err)
	}
	const h, w = 128, 160
	in := newTensor(3, h, w)
	for y := range h {
		for x := range w {
			i := y*w + x
			in.d[i] = float32((x*3 + y*5) % 256)
			in.d[h*w+i] = float32(((x/8+y/8)%2)*200 + 20)
			in.d[2*h*w+i] = float32(math.Sin(float64(x)/7)*math.Cos(float64(y)/5)*120 + 128)
		}
	}
	out := net.forward(in)

	raw, err := os.ReadFile("testdata/yunet_ref.f32")
	if err != nil {
		t.Fatal(err)
	}
	ref := make([]float32, len(raw)/4)
	for i := range ref {
		ref[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	pos, worst := 0, 0.0
	check := func(name string, got tensor, l int) {
		cells := got.h * got.w
		if got.h*yunetStrides[l] != h || got.w*yunetStrides[l] != w {
			t.Fatalf("%s level %d is %dx%d", name, l, got.w, got.h)
		}
		for idx := range cells {
			for k := range got.c {
				d := math.Abs(float64(got.d[k*cells+idx] - ref[pos]))
				worst = max(worst, d)
				if d > 1e-3 {
					t.Fatalf("%s level %d cell %d value %d: got %v, OpenCV %v", name, l, idx, k, got.d[k*cells+idx], ref[pos])
				}
				pos++
			}
		}
	}
	for l := range 3 {
		check("cls", out.cls[l], l)
	}
	for l := range 3 {
		check("obj", out.obj[l], l)
	}
	for l := range 3 {
		check("bbox", out.bbox[l], l)
	}
	for l := range 3 {
		check("kps", out.kps[l], l)
	}
	if pos != len(ref) {
		t.Fatalf("compared %d of %d reference values", pos, len(ref))
	}
	t.Logf("largest difference from OpenCV: %.2g", worst)
}

func TestYuNetWeightsSize(t *testing.T) {
	if _, err := decodeYuNet(yunetBlob[:len(yunetBlob)-4]); err == nil {
		t.Fatal("short weights should be refused")
	}
	if _, err := decodeYuNet(append(append([]byte(nil), yunetBlob...), 0, 0, 0, 0)); err == nil {
		t.Fatal("extra weights should be refused")
	}
}

func TestDetectorInput(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3200, 100))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 200, 100, 50, 255
	}
	in, w, h := (&Snapshot{img: img}).detectorInput(1920)
	if w != 1920 || h != 60 || in.w != 1920 || in.h != 64 {
		t.Fatalf("scaled to %dx%d, padded %dx%d", w, h, in.w, in.h)
	}
	if in.d[0] != 50 || in.d[in.h*in.w] != 100 || in.d[2*in.h*in.w] != 200 {
		t.Fatalf("channels not BGR: %v %v %v", in.d[0], in.d[in.h*in.w], in.d[2*in.h*in.w])
	}
	if in.d[63*in.w] != 0 {
		t.Fatal("padding rows should be zero")
	}
	small := &Snapshot{img: image.NewRGBA(image.Rect(0, 0, 640, 480))}
	if _, w, h := small.detectorInput(1920); w != 640 || h != 480 {
		t.Fatalf("small photo scaled to %dx%d", w, h)
	}
}

func TestNMS(t *testing.T) {
	faces := []scored{
		{x: 0, y: 0, w: 10, h: 10, score: 0.8},
		{x: 1, y: 1, w: 10, h: 10, score: 0.95},
		{x: 50, y: 50, w: 10, h: 10, score: 0.75},
		{x: 55, y: 50, w: 10, h: 10, score: 0.7},
	}
	got := nms(faces, 0.3)
	if len(got) != 2 || got[0].score != 0.95 || got[1].score != 0.75 {
		t.Fatalf("kept %+v", got)
	}
}
