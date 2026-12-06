package redact

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
)

const (
	// SFaceMatch is the cosine similarity at or above which SFace takes two
	// crops for the same person: the threshold at a false accept rate of
	// 1e-3 on LFW pairs, measured in the face-redaction spike.
	SFaceMatch = 0.364

	// uploadEdge and uploadQuality simulate a social upload: an area
	// downscale to this long edge, then a JPEG round trip.
	uploadEdge    = SharingEdge
	uploadQuality = 80
)

// FaceEffect is one face's check after a save: whether the face detector
// (YuNet) still finds it in the saved image after a simulated upload, and if
// so whether one test model (SFace) still matches it to the original. It is
// one model's verdict, not a guarantee about any other recogniser.
type FaceEffect struct {
	Found      bool    // the detector found a face there in the uploaded copy
	Similarity float32 // cosine similarity of the two SFace embeddings; 0 when not found
	Match      bool    // Found and Similarity >= SFaceMatch
}

// Effectiveness checks each face of the original photo against the saved
// image as a recognition system would see it after a social upload: the
// saved image is area-downscaled to uploadEdge and JPEG compressed, the face
// is looked for there by detection, with its landmarks found again on that
// copy, and the two faces are compared with SFace. The original is
// downscaled the same way (without the JPEG) so both crops are sampled at
// the resolution a viewer would see. saved must have the snapshot's
// size or its sharing size. The result has one entry per face, in order.
func (s *Snapshot) Effectiveness(saved image.Image, faces []Face) ([]FaceEffect, error) {
	if !s.savedSize(saved) {
		return nil, errors.New("redact: saved image size differs from the original")
	}
	net, err := loadSFace()
	if err != nil {
		return nil, err
	}
	orig := s.scaled(uploadEdge)
	posted, err := uploadJPEG(&Snapshot{img: working(saved)})
	if err != nil {
		return nil, err
	}
	after := &Snapshot{img: posted}
	kx, ky := float64(orig.Bounds().Dx())/float64(s.Width()), float64(orig.Bounds().Dy())/float64(s.Height())
	out := make([]FaceEffect, len(faces))
	for i, f := range faces {
		var lm [5][2]float64
		for k, pt := range f.Landmarks {
			lm[k] = [2]float64{pt[0] * kx, pt[1] * ky}
		}
		found, ok := refind(after, f, kx, ky)
		if !ok {
			continue
		}
		a := unitVec(net.forward(alignedCrop(orig, lm)))
		b := unitVec(net.forward(alignedCrop(posted, found.Landmarks)))
		out[i] = matchOf(cosine(a, b))
	}
	return out, nil
}

// uploadJPEG is the snapshot reduced by area averaging to uploadEdge on its
// long edge (never enlarged), then JPEG encoded and decoded.
func uploadJPEG(s *Snapshot) (*image.RGBA, error) {
	small := s.scaled(uploadEdge)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, small, &jpeg.Options{Quality: uploadQuality}); err != nil {
		return nil, fmt.Errorf("redact: simulate upload: %w", err)
	}
	dec, err := jpeg.Decode(&buf)
	if err != nil {
		return nil, fmt.Errorf("redact: simulate upload: %w", err)
	}
	return working(dec).(*image.RGBA), nil
}

// alignedCrop is the 112x112 crop of img aligned on the landmarks (in img's
// pixels), as a 0 to 1 tensor. Only the part of img the crop reads is
// copied.
func alignedCrop(img *image.RGBA, lm [5][2]float64) tensor {
	m := similarity(lm, arcTemplate)
	inv := m.invert()
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, c := range [][2]float64{{0, 0}, {sfaceSize, 0}, {0, sfaceSize}, {sfaceSize, sfaceSize}} {
		x, y := inv.apply(c[0], c[1])
		lo[0], lo[1] = min(lo[0], x), min(lo[1], y)
		hi[0], hi[1] = max(hi[0], x), max(hi[1], y)
	}
	b := img.Bounds()
	r := image.Rect(int(math.Floor(lo[0]))-1, int(math.Floor(lo[1]))-1, int(math.Ceil(hi[0]))+1, int(math.Ceil(hi[1]))+1).Intersect(b)
	if r.Empty() {
		return newTensor(3, sfaceSize, sfaceSize)
	}
	w, h := r.Dx(), r.Dy()
	region := newTensor(3, h, w)
	for y := range h {
		row := img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):]
		for x := range w {
			for c := range 3 {
				region.d[c*h*w+y*w+x] = float32(row[4*x+c]) / 255
			}
		}
	}
	m[2] += m[0]*float64(r.Min.X) + m[1]*float64(r.Min.Y)
	m[5] += m[3]*float64(r.Min.X) + m[4]*float64(r.Min.Y)
	return gather(warpTaps(m, w, h, sfaceSize), region, sfaceSize)
}

// RefEffect compares one face with the same person in another photo, the
// way someone holding other photos of them would: the reference face is the
// one in ref most like the original face, and both the original and the
// saved copy are compared with it after a simulated upload.
type RefEffect struct {
	RefFound bool       // a face like the original was found in ref
	Before   FaceEffect // original against the reference: did SFace match them at all
	After    FaceEffect // saved copy against the reference
}

// CompareReference runs RefEffect for face (in s's pixels) on the saved
// image and a reference photo. ref is only read; nothing is kept.
func (s *Snapshot) CompareReference(saved image.Image, face Face, ref *Snapshot) (RefEffect, error) {
	if !s.savedSize(saved) {
		return RefEffect{}, errors.New("redact: saved image size differs from the original")
	}
	net, err := loadSFace()
	if err != nil {
		return RefEffect{}, err
	}
	orig := s.scaled(uploadEdge)
	kx, ky := float64(orig.Bounds().Dx())/float64(s.Width()), float64(orig.Bounds().Dy())/float64(s.Height())
	var lm [5][2]float64
	for k, pt := range face.Landmarks {
		lm[k] = [2]float64{pt[0] * kx, pt[1] * ky}
	}
	a := unitVec(net.forward(alignedCrop(orig, lm)))

	refPosted, err := uploadJPEG(ref)
	if err != nil {
		return RefEffect{}, err
	}
	var best []float32
	bestSim := math.Inf(-1)
	for _, f := range listFaces(&Snapshot{img: refPosted}, DefaultDetect) {
		e := unitVec(net.forward(alignedCrop(refPosted, f.Landmarks)))
		if d := cosine(a, e); d > bestSim {
			best, bestSim = e, d
		}
	}
	if best == nil {
		return RefEffect{}, nil
	}
	out := RefEffect{RefFound: true, Before: matchOf(bestSim)}

	posted, err := uploadJPEG(&Snapshot{img: working(saved)})
	if err != nil {
		return RefEffect{}, err
	}
	if found, ok := refind(&Snapshot{img: posted}, face, kx, ky); ok {
		out.After = matchOf(cosine(unitVec(net.forward(alignedCrop(posted, found.Landmarks))), best))
	}
	return out, nil
}

// refind looks for face (in the original's pixels) in after, a copy scaled
// by kx, ky, searching where it was grown as suggestions are.
func refind(after *Snapshot, f Face, kx, ky float64) (Face, bool) {
	px, py := 0.3*f.Width, 0.3*f.Height
	r := Rect{X: int((f.X - px) * kx), Y: int((f.Y - py) * ky)}
	r.Width = max(1, int((f.X+f.Width+px)*kx)-r.X)
	r.Height = max(1, int((f.Y+f.Height+py)*ky)-r.Y)
	return findFace(after, r)
}

func matchOf(sim float64) FaceEffect {
	return FaceEffect{Found: true, Similarity: float32(sim), Match: sim >= SFaceMatch}
}

// savedSize reports whether saved has the size of a copy saved from s: full
// size, or the sharing size a cloak saves at.
func (s *Snapshot) savedSize(saved image.Image) bool {
	w, h := saved.Bounds().Dx(), saved.Bounds().Dy()
	sw, sh := s.sharingSize()
	return w == s.Width() && h == s.Height() || w == sw && h == sh
}

// listFaces is Faces, replaceable in tests.
var listFaces = (*Snapshot).Faces

func cosine(a, b []float32) float64 {
	var d float64
	for k := range a {
		d += float64(a[k]) * float64(b[k])
	}
	return d
}
