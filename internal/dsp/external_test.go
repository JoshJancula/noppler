package dsp

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Third-party detectors run on defended scenes. Test-only and opt-in:
// NOPPLER_EXTERNAL lists the tools (dopploc: doppler-locate, MIT). Each runs
// as the command in its env variable (NOPPLER_DOPPLOC, split on spaces, so
// "uv run --project <checkout> dopploc" works), or its name on PATH. A tool
// that cannot be found is skipped.

// externalPass is one reported pass: the time span it covers, the frequency
// it reports nearest closest approach, and whether it falls in pitch.
type externalPass struct {
	from, to, hz float64
	falls        bool
}

type externalTool struct {
	name, env string
	run       func(t *testing.T, cmd []string, wav, dir string) ([]externalPass, error)
}

var externalTools = []externalTool{
	{name: "dopploc", env: "NOPPLER_DOPPLOC", run: runDopploc},
}

func externalCommand(tool externalTool) []string {
	if c := strings.Fields(os.Getenv(tool.env)); len(c) > 0 {
		return c
	}
	if p, err := exec.LookPath(tool.name); err == nil {
		return []string{p}
	}
	return nil
}

func runTool(cmd []string, args ...string) error {
	c := exec.Command(cmd[0], append(slices.Clone(cmd[1:]), args...)...)
	out, err := c.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		return fmt.Errorf("%s: %v\n%s", strings.Join(c.Args, " "), err, tail)
	}
	return nil
}

func runDopploc(_ *testing.T, cmd []string, wav, dir string) ([]externalPass, error) {
	out := filepath.Join(dir, "dl")
	if err := runTool(cmd, "detect", wav, "--out", out); err != nil {
		return nil, err
	}
	matches, _ := filepath.Glob(filepath.Join(out, "detect", "*", "detections.json"))
	if len(matches) == 0 {
		matches, _ = filepath.Glob(filepath.Join(out, "**", "detections.json"))
	}
	if len(matches) == 0 {
		return nil, errors.New("dopploc wrote no detections.json under " + out)
	}
	raw, err := os.ReadFile(matches[0])
	if err != nil {
		return nil, err
	}
	var doc struct {
		Flyovers []struct {
			TCPA       float64   `json:"t_cpa"`
			F0         float64   `json:"f0"`
			Freqs      []float64 `json:"freqs"`
			Confidence string    `json:"confidence"`
		} `json:"flyovers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	var passes []externalPass
	for _, f := range doc.Flyovers {
		if f.Confidence == "low" {
			continue
		}
		for _, hz := range append([]float64{f.F0}, f.Freqs...) {
			passes = append(passes, externalPass{from: f.TCPA - 1, to: f.TCPA + 1, hz: hz, falls: true})
		}
	}
	return passes, nil
}

// names reports whether any pass covers the emitter's closest approach, as
// heard, at one of its harmonics (within 3%), falling in pitch.
func names(passes []externalPass, e emitter, secs float64) bool {
	heardAt := e.at*secs + e.d/speedOfSound
	for _, p := range passes {
		if !p.falls || p.from > heardAt+1 || p.to < heardAt-1 || p.hz <= 0 {
			continue
		}
		for _, k := range e.ks {
			if math.Abs(p.hz/(float64(k)*e.f0)-1) <= 0.03 {
				return true
			}
		}
	}
	return false
}

// writeTestWAV writes the first channel as 16-bit mono WAV.
func writeTestWAV(path string, p PCM) error {
	s := channel(p, 0)
	data := make([]byte, 2*len(s))
	for i, v := range s {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(int16(min(max(v, -1), 1)*32767)))
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 1)
	binary.LittleEndian.PutUint32(h[24:], uint32(p.SampleRate))
	binary.LittleEndian.PutUint32(h[28:], uint32(2*p.SampleRate))
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(data)))
	return os.WriteFile(path, append(h, data...), 0o644)
}

// TestExternalDetectors runs each listed third-party detector on the scene
// matrix. A defence fails when the tool names the true pass in the defended
// scene but not in the defended scene without the source.
func TestExternalDetectors(t *testing.T) {
	want := strings.Split(os.Getenv("NOPPLER_EXTERNAL"), ",")
	if os.Getenv("NOPPLER_EXTERNAL") == "" {
		t.Skip("set NOPPLER_EXTERNAL=dopploc")
	}
	mc := matrixConfig()
	// The tools search for passes over tens of seconds; give them a minute.
	secs := math.Max(mc.secs, 60)
	strict := os.Getenv("NOPPLER_ATTACK_STRICT") != ""
	for _, tool := range externalTools {
		if !slices.Contains(want, tool.name) {
			continue
		}
		cmd := externalCommand(tool)
		t.Run(tool.name, func(t *testing.T) {
			if cmd == nil {
				t.Skipf("%s not found: install it or set %s", tool.name, tool.env)
			}
			for _, seed := range mc.seeds {
				for _, spec := range mc.scenes {
					cfg := sceneCfg{rate: 48000, secs: secs, seed: seed}
					t.Run(fmt.Sprintf("%s/seed%d", spec.name, seed), func(t *testing.T) {
						full := buildScene(spec, cfg, -1)
						detect := func(p PCM, tag string) []externalPass {
							dir := t.TempDir()
							wav := filepath.Join(dir, tag+".wav")
							if err := writeTestWAV(wav, p); err != nil {
								t.Fatal(err)
							}
							passes, err := tool.run(t, cmd, wav, dir)
							if err != nil {
								t.Fatalf("%s on %s: %v", tool.name, tag, err)
							}
							return passes
						}
						orig := detect(full, "original")
						for j, e := range spec.emitters {
							if e.v == 0 {
								continue
							}
							t.Logf("original %s: %d passes reported, names it %v", e.name, len(orig), names(orig, e, secs))
							without := buildScene(spec, cfg, j)
							for _, d := range defences(mc.full, int64(seed)*10) {
								out := detect(quantize16(d.run(full)), d.name)
								ctl := detect(quantize16(d.run(without)), d.name+"-control")
								no, nc := names(out, e, secs), names(ctl, e, secs)
								t.Logf("%s %s: %d passes (names it %v); control %d (names it %v)", d.name, e.name, len(out), no, len(ctl), nc)
								if no && !nc {
									fail := t.Errorf
									if knownLeaks[d.name+"/"+e.name+"/"+tool.name] && !strict {
										fail = func(f string, a ...any) { t.Logf("KNOWN LIMIT: "+f, a...) }
									}
									fail("%s %s: %s still names the pass", d.name, e.name, tool.name)
								}
							}
						}
					})
				}
			}
		})
	}
}
