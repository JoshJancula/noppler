package redact

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JoshJancula/noppler/internal/scrub"
)

// TestLocalFixtures runs decode, detect, and render on the user's own photos
// listed in a manifest.csv (path, faces, notes; paths relative to the
// manifest). It runs only when NOPPLER_REDACT_FIXTURES holds the manifest's
// absolute path. Each export, with the suggested boxes applied, and a
// report.csv go to local/planning/face-redaction/phase1/ (or
// NOPPLER_REDACT_OUT).
func TestLocalFixtures(t *testing.T) {
	manifest := os.Getenv("NOPPLER_REDACT_FIXTURES")
	if manifest == "" {
		t.Skip("set NOPPLER_REDACT_FIXTURES to the absolute path of manifest.csv")
	}
	rows := readManifest(t, manifest)
	outDir := os.Getenv("NOPPLER_REDACT_OUT")
	if outDir == "" {
		outDir = filepath.Join("..", "..", "local", "planning", "face-redaction", "phase1")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	report := [][]string{{
		"path", "format", "width", "height", "megapixels", "decode_ms", "detect_ms", "encode_ms",
		"bytes_q90", "bytes_q92", "bytes_q95", "suggestions", "suggestions_at_0.5",
		"profile_carried", "faces_manifest", "error",
	}}
	for _, r := range rows {
		path := r[0]
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(manifest), path)
		}
		row, err := runFixture(path, outDir)
		row = append([]string{r[0]}, row...)
		row = append(row, r[1], "")
		if err != nil {
			row[len(row)-1] = err.Error()
			t.Errorf("%s: %v", r[0], err)
		}
		report = append(report, row)
	}
	f, err := os.Create(filepath.Join(outDir, "report.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w := csv.NewWriter(f)
	if err := w.WriteAll(report); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", f.Name())
}

func readManifest(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	cr := csv.NewReader(f)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	all, err := cr.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for i, r := range all {
		if len(r) < 2 || (i == 0 && strings.EqualFold(r[0], "path")) {
			continue
		}
		rows = append(rows, r)
	}
	return rows
}

// runFixture returns format, width, height, megapixels, timings, sizes,
// suggestion counts, and whether the profile was carried.
func runFixture(path, outDir string) ([]string, error) {
	data, err := ReadFile(path)
	if err != nil {
		return blankRow(), err
	}
	start := time.Now()
	s, err := Decode(context.Background(), data, Options{})
	decodeMS := time.Since(start).Milliseconds()
	if err != nil {
		return blankRow(), err
	}
	start = time.Now()
	boxes, _ := s.Suggest(DefaultDetect)
	detectMS := time.Since(start).Milliseconds()
	loose := DefaultDetect
	loose.MinScore = 0.5
	looseBoxes, _ := s.Suggest(loose)

	sizes := map[int]string{}
	var encodeMS int64
	var export []byte
	for _, q := range []int{90, JPEGQuality, 95} {
		if s.Output() != scrub.FormatJPEG && q != JPEGQuality {
			continue
		}
		start = time.Now()
		out, err := s.render(Boxes(boxes...), q)
		if err != nil {
			return blankRow(), err
		}
		if q == JPEGQuality {
			encodeMS, export = time.Since(start).Milliseconds(), out
		}
		sizes[q] = strconv.Itoa(len(out))
	}
	ext := ".png"
	if s.Output() == scrub.FormatJPEG {
		ext = ".jpg"
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + "_redacted" + ext
	if err := os.WriteFile(filepath.Join(outDir, name), export, 0o644); err != nil {
		return blankRow(), err
	}
	carried := s.HasProfile() && len(scrub.ICCProfile(export)) > 0
	return []string{
		string(s.Source()), strconv.Itoa(s.Width()), strconv.Itoa(s.Height()),
		fmt.Sprintf("%.1f", float64(s.Width()*s.Height())/1e6),
		strconv.FormatInt(decodeMS, 10), strconv.FormatInt(detectMS, 10), strconv.FormatInt(encodeMS, 10),
		sizes[90], sizes[JPEGQuality], sizes[95],
		strconv.Itoa(len(boxes)), strconv.Itoa(len(looseBoxes)),
		strconv.FormatBool(carried),
	}, nil
}

func blankRow() []string { return make([]string, 13) }
