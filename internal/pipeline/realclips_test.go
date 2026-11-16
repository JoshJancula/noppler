package pipeline

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/dsp"
)

// TestRealClips scores Analyze on labelled real recordings. It runs only with
// NOPPLER_CLIPS set to a manifest written by scripts/test/prepare-real-clips.sh
// (columns: path, source, label, positive). Per label it prints the share of
// clips with a confirmed pass, with a confirmed pass or a noise swell, and
// with any listed finding (passes, swells, rumbles). NOPPLER_CLIPS_OUT writes one row per clip for diffing
// two builds.
func TestRealClips(t *testing.T) {
	manifest := os.Getenv("NOPPLER_CLIPS")
	if manifest == "" {
		t.Skip("set NOPPLER_CLIPS to a real-clip manifest")
	}
	f, err := os.Open(manifest)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(f).ReadAll()
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	type tally struct{ n, confirmed, found, listed int }
	byLabel := map[string]*tally{}
	positive := map[string]bool{}
	var out strings.Builder
	out.WriteString("path,label,confirmed,possible,faint,first_sec,swells,rumbles\n")
	base := filepath.Dir(manifest)
	for i, r := range rows {
		if i == 0 || len(r) < 4 {
			continue
		}
		path, label := r[0], r[2]
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		positive[label] = r[3] == "1"
		pcm, err := readWAV(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		a, err := dsp.Analyze(pcm)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		confirmed, possible, faint := 0, 0, 0
		first := -1.0
		for _, p := range a.Passes {
			switch {
			case p.Faint:
				faint++
			case p.Possible:
				possible++
			default:
				confirmed++
			}
			if first < 0 {
				first = p.ClosestSec
			}
		}
		swells, rumbles := 0, 0
		for _, e := range a.Noise {
			if e.Slow {
				rumbles++
			} else {
				swells++
			}
		}
		tl := byLabel[label]
		if tl == nil {
			tl = &tally{}
			byLabel[label] = tl
		}
		tl.n++
		if confirmed > 0 {
			tl.confirmed++
		}
		if confirmed > 0 || swells > 0 {
			tl.found++
		}
		if len(a.Passes) > 0 || len(a.Noise) > 0 {
			tl.listed++
		}
		fmt.Fprintf(&out, "%s,%s,%d,%d,%d,%.1f,%d,%d\n", r[0], label, confirmed, possible, faint, first, swells, rumbles)
	}
	labels := make([]string, 0, len(byLabel))
	for l := range byLabel {
		labels = append(labels, l)
	}
	sort.Slice(labels, func(a, b int) bool {
		if positive[labels[a]] != positive[labels[b]] {
			return positive[labels[a]]
		}
		return labels[a] < labels[b]
	})
	for _, l := range labels {
		tl := byLabel[l]
		kind := "control"
		if positive[l] {
			kind = "vehicle"
		}
		pct := func(v int) float64 { return 100 * float64(v) / float64(tl.n) }
		t.Logf("%-8s %-24s n %4d  confirmed %5.1f%%  with swells %5.1f%%  listed %5.1f%%", kind, l, tl.n,
			pct(tl.confirmed), pct(tl.found), pct(tl.listed))
	}
	if p := os.Getenv("NOPPLER_CLIPS_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o644); err != nil {
			t.Error(err)
		}
	}
}
