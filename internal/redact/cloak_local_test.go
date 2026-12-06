package redact

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// TestLocalCloakJudge cloaks the photos a spike-tools judge_dir.py export
// wrote (K.png and faces.json in NOPPLER_CLOAK_JUDGE) and writes the results
// to the folder named by NOPPLER_CLOAK_OUT (default "go") beside them, for
// judge_dir.py score. NOPPLER_CLOAK_LEVEL picks the level (default
// standard); NOPPLER_CLOAK_STEPS, _BUDGET (out of 255), and _VIS override it.
// NOPPLER_CLOAK_BLUR (sigma as a fraction of the face width) blurs the face
// oval first and computes the cloak on the blurred photo.
// Landmarks come from FaceIn on the export's box, as in the app.
func TestLocalCloakJudge(t *testing.T) {
	dir := os.Getenv("NOPPLER_CLOAK_JUDGE")
	if dir == "" {
		t.Skip("set NOPPLER_CLOAK_JUDGE to a judge_dir.py export folder")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "faces.json"))
	if err != nil {
		t.Fatal(err)
	}
	var faces []struct {
		Box       [4]float64    `json:"box"`
		Landmarks [5][2]float64 `json:"landmarks"`
	}
	if err := json.Unmarshal(raw, &faces); err != nil {
		t.Fatal(err)
	}
	level := CloakLevel(envOr("NOPPLER_CLOAK_LEVEL", string(CloakStandard)))
	p, ok := CloakLevels[level]
	if !ok {
		t.Fatalf("unknown level %q", level)
	}
	if v := os.Getenv("NOPPLER_CLOAK_STEPS"); v != "" {
		p.Steps, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NOPPLER_CLOAK_BUDGET"); v != "" {
		b, _ := strconv.ParseFloat(v, 64)
		p.Budget = b / 255
	}
	if v := os.Getenv("NOPPLER_CLOAK_VIS"); v != "" {
		p.Visibility, _ = strconv.ParseFloat(v, 64)
	}
	faint, _ := strconv.ParseFloat(os.Getenv("NOPPLER_CLOAK_BLUR"), 64)
	out := filepath.Join(dir, "..", envOr("NOPPLER_CLOAK_OUT", "go"))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Logf("level %s: %+v", level, p)
	var total time.Duration
	var lmErr float64
	missed := 0
	for k, f := range faces {
		data, err := ReadFile(filepath.Join(dir, strconv.Itoa(k)+".png"))
		if err != nil {
			t.Fatal(err)
		}
		snap, err := Decode(context.Background(), data, Options{})
		if err != nil {
			t.Fatal(err)
		}
		r := Rect{X: int(f.Box[0]), Y: int(f.Box[1]), Width: int(math.Ceil(f.Box[2])), Height: int(math.Ceil(f.Box[3]))}
		face, ok := snap.FaceIn(r)
		if !ok {
			missed++
			face = Face{X: f.Box[0], Y: f.Box[1], Width: f.Box[2], Height: f.Box[3], Landmarks: f.Landmarks}
		}
		for i, pt := range face.Landmarks {
			lmErr += math.Hypot(pt[0]-f.Landmarks[i][0], pt[1]-f.Landmarks[i][1]) / 5 / float64(len(faces))
		}
		start := time.Now()
		if faint > 0 {
			// The app's blur box is the face padded by 30% on each side.
			pad := Rect{X: max(0, int(face.X-0.3*face.Width)), Y: max(0, int(face.Y-0.3*face.Height))}
			pad.Width = min(snap.Width(), int(face.X+1.3*face.Width)) - pad.X
			pad.Height = min(snap.Height(), int(face.Y+1.3*face.Height)) - pad.Y
			blurred := blank(snap.img, snap.Width(), snap.Height())
			copy(pixOf(blurred), pixOf(snap.img))
			newRaster(blurred).blurOval(pad, faint*face.Width)
			snap = &Snapshot{img: blurred, source: snap.source}
		}
		c, err := snap.cloak(context.Background(), face, p, nil)
		if err != nil {
			t.Fatalf("%d: %v", k, err)
		}
		total += time.Since(start)
		img := blank(snap.img, snap.Width(), snap.Height())
		copy(pixOf(img), pixOf(snap.img))
		applyCloak(img, c)
		w, err := os.Create(filepath.Join(out, strconv.Itoa(k)+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(w, img); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
	}
	t.Logf("%d faces, %v per face, FaceIn missed %d, landmark distance to the harness %.2f px",
		len(faces), total/time.Duration(len(faces)), missed, lmErr)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func pixOf(img image.Image) []byte {
	pix, _, _ := raster(img)
	return pix
}

// TestLocalCloakSamples cloaks every suggested face in the photos of a
// TestLocalFixtures manifest (NOPPLER_CLOAK_SAMPLES) and writes, per face,
// the original region, the cloaked region, and the change amplified eight
// times around grey, side by side, to local/planning/face-redaction/
// cloak-samples/ (or NOPPLER_REDACT_OUT). NOPPLER_CLOAK_LEVEL picks the level.
func TestLocalCloakSamples(t *testing.T) {
	manifest := os.Getenv("NOPPLER_CLOAK_SAMPLES")
	if manifest == "" {
		t.Skip("set NOPPLER_CLOAK_SAMPLES to the absolute path of manifest.csv")
	}
	level := CloakLevel(envOr("NOPPLER_CLOAK_LEVEL", string(CloakStandard)))
	p := CloakLevels[level]
	if v := os.Getenv("NOPPLER_CLOAK_WORK"); v != "" {
		p.WorkWidth, _ = strconv.Atoi(v)
	}
	only := os.Getenv("NOPPLER_CLOAK_ONLY")
	tag := envOr("NOPPLER_CLOAK_TAG", string(level))
	out := envOr("NOPPLER_REDACT_OUT", filepath.Join("..", "..", "local", "planning", "face-redaction", "cloak-samples"))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, r := range readManifest(t, manifest) {
		if only != "" && r[0] != only {
			continue
		}
		data, err := ReadFile(filepath.Join(filepath.Dir(manifest), r[0]))
		if err != nil {
			t.Fatal(err)
		}
		snap, err := Decode(context.Background(), data, Options{})
		if err != nil {
			t.Fatal(err)
		}
		boxes, _ := snap.Suggest(DefaultDetect)
		for i, b := range boxes {
			face, ok := snap.FaceIn(b)
			if !ok {
				t.Logf("%s face %d: no landmarks", r[0], i)
				continue
			}
			start := time.Now()
			c, err := snap.cloak(context.Background(), face, p, nil)
			if err != nil {
				t.Logf("%s face %d: %v", r[0], i, err)
				continue
			}
			t.Logf("%s face %d: %.0f px wide, %v, cosine %.3f", r[0], i, face.Width, time.Since(start).Round(time.Millisecond), c.cos)
			sideBySide(t, snap, c, filepath.Join(out, r[0]+"-"+strconv.Itoa(i)+"-"+tag+".png"))
		}
	}
}

func sideBySide(t *testing.T, snap *Snapshot, c cloakDelta, path string) {
	t.Helper()
	w, h := c.rect.Dx(), c.rect.Dy()
	orig := snap.scaledTo(c.rect, w, h)
	cl := image.NewRGBA(orig.Rect)
	copy(cl.Pix, orig.Pix)
	applyCloak(cl, cloakDelta{rect: image.Rect(0, 0, w, h), d: c.d})
	img := image.NewRGBA(image.Rect(0, 0, 3*w, h))
	for y := range h {
		for x := range w {
			o, d := orig.PixOffset(x, y), img.PixOffset(x, y)
			copy(img.Pix[d:d+4], orig.Pix[o:o+4])
			copy(img.Pix[d+4*w:d+4*w+4], cl.Pix[o:o+4])
			v := uint8(min(max(128+c.d[y*w+x]*255*8, 0), 255))
			img.Pix[d+8*w], img.Pix[d+8*w+1], img.Pix[d+8*w+2], img.Pix[d+8*w+3] = v, v, v, 0xFF
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// TestLocalCloakHR cloaks the real faces (landmarks found, under 1200 px
// wide) in the photos of a TestLocalFixtures manifest (NOPPLER_CLOAK_HR) and
// writes whole photos as PNG to local/cloak-judge/hr/<NOPPLER_CLOAK_TAG>/,
// with the upright originals in hr/orig/ and the face boxes in
// hr/orig/faces.json, for spike-tools judge_hr.py. Level and overrides as in
// TestLocalCloakSamples.
func TestLocalCloakHR(t *testing.T) {
	manifest := os.Getenv("NOPPLER_CLOAK_HR")
	if manifest == "" {
		t.Skip("set NOPPLER_CLOAK_HR to the absolute path of manifest.csv")
	}
	level := CloakLevel(envOr("NOPPLER_CLOAK_LEVEL", string(CloakStandard)))
	p := CloakLevels[level]
	if v := os.Getenv("NOPPLER_CLOAK_WORK"); v != "" {
		p.WorkWidth, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NOPPLER_CLOAK_BUDGET"); v != "" {
		b, _ := strconv.ParseFloat(v, 64)
		p.Budget = b / 255
	}
	if v := os.Getenv("NOPPLER_CLOAK_VIS"); v != "" {
		p.Visibility, _ = strconv.ParseFloat(v, 64)
	}
	if v := os.Getenv("NOPPLER_CLOAK_FLOOR"); v != "" {
		p.Floor, _ = strconv.ParseFloat(v, 64)
	}
	if v := os.Getenv("NOPPLER_CLOAK_DETAIL"); v != "" {
		p.DetailWidth, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NOPPLER_CLOAK_COARSE"); v != "" {
		p.CoarseVisibility, _ = strconv.ParseFloat(v, 64)
	}
	if v := os.Getenv("NOPPLER_CLOAK_OVAL"); v != "" {
		// "ax,ay,feather"
		var a, b, f float64
		if _, err := fmt.Sscanf(v, "%g,%g,%g", &a, &b, &f); err == nil {
			old, oldF := ellipseAxes, ellipseFeather
			ellipseAxes, ellipseFeather = [2]float64{a, b}, f
			t.Cleanup(func() { ellipseAxes, ellipseFeather = old, oldF })
		}
	}
	// NOPPLER_CLOAK_EDGE cloaks a copy shrunk to that long edge, as a
	// sharing copy would be, under hr<edge>/.
	edge, _ := strconv.Atoi(os.Getenv("NOPPLER_CLOAK_EDGE"))
	root := filepath.Join("..", "..", "local", "cloak-judge", envOr("NOPPLER_CLOAK_ROOT", "hr"))
	if edge > 0 {
		root += strconv.Itoa(edge)
	}
	origDir, out := filepath.Join(root, "orig"), filepath.Join(root, envOr("NOPPLER_CLOAK_TAG", string(level)))
	for _, d := range []string{origDir, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	type entry struct {
		Photo string       `json:"photo"`
		Boxes [][4]float64 `json:"boxes"`
	}
	var list []entry
	var total time.Duration
	var count int
	writePNG := func(path string, img image.Image) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range readManifest(t, manifest) {
		data, err := ReadFile(filepath.Join(filepath.Dir(manifest), r[0]))
		if err != nil {
			t.Fatal(err)
		}
		snap, err := Decode(context.Background(), data, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if edge > 0 {
			snap = &Snapshot{img: snap.scaled(edge)}
		}
		boxes, _ := snap.Suggest(DefaultDetect)
		img := blank(snap.img, snap.Width(), snap.Height())
		copy(pixOf(img), pixOf(snap.img))
		e := entry{Photo: r[0] + ".png"}
		for _, b := range boxes {
			face, ok := snap.FaceIn(b)
			if !ok || face.Width > 1200 {
				continue
			}
			start := time.Now()
			c, err := snap.cloak(context.Background(), face, p, nil)
			if err != nil {
				continue
			}
			total += time.Since(start)
			count++
			applyCloak(img, c)
			e.Boxes = append(e.Boxes, [4]float64{face.X, face.Y, face.Width, face.Height})
		}
		list = append(list, e)
		writePNG(filepath.Join(out, e.Photo), img)
		if _, err := os.Stat(filepath.Join(origDir, e.Photo)); err != nil {
			writePNG(filepath.Join(origDir, e.Photo), snap.img)
		}
	}
	raw, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(origDir, "faces.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v: %d faces, %v per face", p, count, total/time.Duration(max(count, 1)))
}

// TestLocalCloakConcurrency times cloaking up to six faces of the
// NOPPLER_CLOAK_HR manifest (1080 px copies, Standard) one at a time and
// two and three at a time.
func TestLocalCloakConcurrency(t *testing.T) {
	manifest := os.Getenv("NOPPLER_CLOAK_HR")
	if manifest == "" {
		t.Skip("set NOPPLER_CLOAK_HR to the absolute path of manifest.csv")
	}
	type job struct {
		snap *Snapshot
		face Face
	}
	var jobs []job
	for _, r := range readManifest(t, manifest) {
		data, err := ReadFile(filepath.Join(filepath.Dir(manifest), r[0]))
		if err != nil {
			t.Fatal(err)
		}
		snap, err := Decode(context.Background(), data, Options{})
		if err != nil {
			t.Fatal(err)
		}
		snap = &Snapshot{img: snap.scaled(SharingEdge)}
		for _, f := range snap.Faces(DefaultDetect) {
			if len(jobs) < 6 && f.Width >= minCloakFace {
				jobs = append(jobs, job{snap, f})
			}
		}
	}
	p := CloakLevels[CloakStandard]
	for _, n := range []int{1, 2, 3} {
		start := time.Now()
		sem := make(chan struct{}, n)
		var wg sync.WaitGroup
		for _, j := range jobs {
			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				if _, err := j.snap.cloak(context.Background(), j.face, p, nil); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		t.Logf("%d faces, %d at a time: %v", len(jobs), n, time.Since(start).Round(100*time.Millisecond))
	}
}
