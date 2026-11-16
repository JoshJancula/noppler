package dsp

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

// Test-only: the package itself never runs external tools. This sends audio
// through the same AAC 192k encode the pipeline uses so attackers can be run
// on what a recipient actually gets.

// aacCodec returns an encode-then-decode round trip when NOPPLER_AAC=1, or nil.
func aacCodec(t *testing.T) func(PCM) (PCM, error) {
	if os.Getenv("NOPPLER_AAC") == "" {
		return nil
	}
	ffmpeg := func(stdin []byte, args ...string) ([]byte, error) {
		base := []string{"-hide_banner", "-loglevel", "error"}
		var cmd *exec.Cmd
		if _, err := exec.LookPath("ffmpeg"); err == nil {
			cmd = exec.Command("ffmpeg", append(base, args...)...)
		} else {
			image := os.Getenv("NOPPLER_AAC_IMAGE")
			if image == "" {
				image = "noppler:local"
			}
			cmd = exec.Command("docker", append([]string{"run", "--rm", "-i", "--entrypoint", "ffmpeg", image}, append(base, args...)...)...)
		}
		var out, errb bytes.Buffer
		cmd.Stdin = bytes.NewReader(stdin)
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("ffmpeg: %v: %s", err, errb.String())
		}
		return out.Bytes(), nil
	}
	codec := func(p PCM) (PCM, error) {
		raw, err := ToInt16LE(p)
		if err != nil {
			return PCM{}, err
		}
		rate, chans := strconv.Itoa(p.SampleRate), strconv.Itoa(p.Channels)
		enc, err := ffmpeg(raw, "-f", "s16le", "-ar", rate, "-ac", chans, "-i", "pipe:0",
			"-c:a", "aac", "-b:a", "192k", "-f", "adts", "pipe:1")
		if err != nil {
			return PCM{}, err
		}
		dec, err := ffmpeg(enc, "-f", "aac", "-i", "pipe:0", "-f", "s16le", "-ar", rate, "-ac", chans, "pipe:1")
		if err != nil {
			return PCM{}, err
		}
		return FromInt16LE(p.SampleRate, p.Channels, dec)
	}
	if _, err := codec(PCM{SampleRate: 48000, Channels: 1, Samples: make([]float64, 4800)}); err != nil {
		t.Fatalf("NOPPLER_AAC=1 but no working AAC encoder: %v", err)
	}
	return codec
}

func TestAACRoundTripKeepsLinesRemoved(t *testing.T) {
	aac := aacCodec(t)
	if aac == nil {
		t.Skip("set NOPPLER_AAC=1 to run (ffmpeg on PATH or the noppler:local image)")
	}
	cfg := sceneCfg{rate: 48000, secs: 12, seed: 9}
	in := buildScene(sceneSpec{name: "hover", speech: 0.15, emitters: []emitter{hoverEmitter}}, cfg, -1)
	for _, d := range defences(false, 90) {
		out, err := aac(d.run(in))
		if err != nil {
			t.Fatal(err)
		}
		before, _ := worstLine(channel(in, 0), cfg.rate, hoverEmitter, d.lo, d.hi)
		after, at := worstLine(channel(out, 0), cfg.rate, hoverEmitter, d.lo, d.hi)
		t.Logf("%s through AAC: worst line %.1f dB (was %.1f)", d.name, after, before)
		if after > 4 {
			t.Errorf("%s: line at %.0f Hz %.1f dB over the floor after AAC", d.name, at, after)
		}
	}
}
