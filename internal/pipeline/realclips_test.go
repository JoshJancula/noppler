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
	type tally struct{ n, confirmed, found, listed int }
	byLabel := map[string]*tally{}
	positive := map[string]bool{}
	var out strings.Builder
	out.WriteString("path,label,confirmed,possible,faint,first_sec,swells,rumbles\n")
	for _, r := range readManifest(t) {
		label := r.label
		positive[label] = r.positive
		pcm, err := readWAV(r.path)
		if err != nil {
			t.Errorf("%s: %v", r.path, err)
			continue
		}
		a, err := dsp.Analyze(pcm)
		if err != nil {
			t.Errorf("%s: %v", r.path, err)
			continue
		}
		confirmed, possible, faint, first := countPasses(a)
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
		fmt.Fprintf(&out, "%s,%s,%d,%d,%d,%.1f,%d,%d\n", r.rel, label, confirmed, possible, faint, first, swells, rumbles)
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

type clip struct {
	path, rel, label string
	positive         bool
}

// readManifest reads the NOPPLER_CLIPS manifest (columns: path, source,
// label, positive), resolving relative paths against its directory.
func readManifest(t *testing.T) []clip {
	t.Helper()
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
	base := filepath.Dir(manifest)
	var clips []clip
	for i, r := range rows {
		if i == 0 || len(r) < 4 {
			continue
		}
		c := clip{path: r[0], rel: r[0], label: r[2], positive: r[3] == "1"}
		if !filepath.IsAbs(c.path) {
			c.path = filepath.Join(base, c.path)
		}
		clips = append(clips, c)
	}
	return clips
}

// countPasses splits Analyze's passes into confirmed, possible and faint, and
// returns the first one's closest approach (-1 when there is none).
func countPasses(a dsp.Analysis) (confirmed, possible, faint int, first float64) {
	first = -1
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
	return confirmed, possible, faint, first
}

// TestRealClipsRemoval runs destroy (auto) and strip on every vehicle clip of
// the NOPPLER_CLIPS manifest and Analyze on the result, with
// NOPPLER_CLIPS_REMOVAL=1. Real clips have no known track, so it only reports
// what Analyze finds before and after, per label; it never fails on those
// numbers. NOPPLER_CLIPS_REMOVAL_OUT writes one row per clip and defence.
func TestRealClipsRemoval(t *testing.T) {
	if os.Getenv("NOPPLER_CLIPS_REMOVAL") == "" {
		t.Skip("set NOPPLER_CLIPS_REMOVAL=1 and NOPPLER_CLIPS to a real-clip manifest")
	}
	defences := []struct {
		name string
		run  func(dsp.PCM) (dsp.PCM, error)
	}{
		{"destroy-auto", func(p dsp.PCM) (dsp.PCM, error) {
			return dsp.Destroy(p, dsp.DestroyOptions{Strategy: dsp.StrategyAuto, Downmix: true})
		}},
		{"strip", func(p dsp.PCM) (dsp.PCM, error) { return dsp.Strip(p, dsp.StripOptions{Downmix: true}) }},
	}
	type tally struct{ n, before, beforeAny, after, afterAny int }
	byKey := map[string]*tally{}
	var out strings.Builder
	out.WriteString("path,label,defence,confirmed_before,possible_before,confirmed_after,possible_after,faint_after\n")
	for _, c := range readManifest(t) {
		if !c.positive {
			continue
		}
		pcm, err := readWAV(c.path)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		a, err := dsp.Analyze(pcm)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		cb, pb, _, _ := countPasses(a)
		for _, d := range defences {
			o, err := d.run(pcm)
			if err != nil {
				t.Errorf("%s %s: %v", c.path, d.name, err)
				continue
			}
			o16, err := dsp.ToInt16LE(o)
			if err == nil {
				o, err = dsp.FromInt16LE(o.SampleRate, o.Channels, o16)
			}
			if err != nil {
				t.Errorf("%s %s: %v", c.path, d.name, err)
				continue
			}
			b, err := dsp.Analyze(o)
			if err != nil {
				t.Errorf("%s %s: %v", c.path, d.name, err)
				continue
			}
			ca, pa, fa, _ := countPasses(b)
			key := d.name + " " + c.label
			tl := byKey[key]
			if tl == nil {
				tl = &tally{}
				byKey[key] = tl
			}
			tl.n++
			if cb > 0 {
				tl.before++
			}
			if cb+pb > 0 {
				tl.beforeAny++
			}
			if ca > 0 {
				tl.after++
			}
			if ca+pa+fa > 0 {
				tl.afterAny++
			}
			fmt.Fprintf(&out, "%s,%s,%s,%d,%d,%d,%d,%d\n", c.rel, c.label, d.name, cb, pb, ca, pa, fa)
		}
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		tl := byKey[k]
		pct := func(v int) float64 { return 100 * float64(v) / float64(tl.n) }
		t.Logf("%-40s n %4d  confirmed before %5.1f%% after %5.1f%%  any before %5.1f%% after %5.1f%%", k, tl.n,
			pct(tl.before), pct(tl.after), pct(tl.beforeAny), pct(tl.afterAny))
	}
	if p := os.Getenv("NOPPLER_CLIPS_REMOVAL_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o644); err != nil {
			t.Error(err)
		}
	}
}
