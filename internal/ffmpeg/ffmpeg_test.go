package ffmpeg

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseProbe(t *testing.T) {
	raw := []byte(`{
	  "format": {"duration": "12.5", "format_name": "mov,mp4"},
	  "streams": [
	    {"codec_type": "video"},
	    {"codec_type": "audio", "sample_rate": "48000", "channels": 2}
	  ]
	}`)
	info, err := parseProbe(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasAudio || !info.HasVideo || info.SampleRate != 48000 || info.Channels != 2 {
		t.Fatalf("%+v", info)
	}
	if info.DurationSec != 12.5 {
		t.Fatalf("duration %v", info.DurationSec)
	}
}

func TestParseProbeNoAudio(t *testing.T) {
	raw := []byte(`{"format":{},"streams":[{"codec_type":"video"}]}`)
	if _, err := parseProbe(raw); err == nil {
		t.Fatal("expected error")
	}
}

func TestMapArg(t *testing.T) {
	work := t.TempDir()
	c := &Client{workDir: work, containerFS: "/work"}
	absWork, _ := filepath.Abs(work)
	in := filepath.Join(work, "in.mp4")
	got, err := c.mapArg(absWork, in)
	if err != nil {
		t.Fatal(err)
	}
	if got != "/work/in.mp4" {
		t.Fatalf("got %q", got)
	}
	if _, err := c.mapArg(absWork, "/etc/passwd"); err == nil {
		t.Fatal("expected outside workdir error")
	}
}

func TestDockerToolArgs(t *testing.T) {
	work := t.TempDir()
	var got []string
	c, err := New(Options{
		WorkDir:     work,
		Image:       "noppler:test",
		InContainer: boolPtr(false),
		LookPath:    func(string) (string, error) { return "/bin/docker", nil },
		RunDocker: func(_ context.Context, args ...string) ([]byte, error) {
			got = append([]string{}, args...)
			return []byte(`{"format":{"duration":"1"},"streams":[{"codec_type":"audio","sample_rate":"44100","channels":1}]}`), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(work, "clip.mp4")
	_, err = c.Probe(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 8 || got[0] != "run" || got[1] != "--rm" {
		t.Fatalf("unexpected docker args: %#v", got)
	}
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "--entrypoint ffprobe") {
		t.Fatalf("missing entrypoint: %s", joined)
	}
	if !strings.Contains(joined, "noppler:test") {
		t.Fatalf("missing image: %s", joined)
	}
	if !strings.Contains(joined, "/work/clip.mp4") {
		t.Fatalf("missing mapped path: %s", joined)
	}
}

func TestLocalExtractArgs(t *testing.T) {
	var name string
	var args []string
	c, err := New(Options{
		ForceLocal: true,
		LookPath: func(tool string) (string, error) {
			return "/usr/bin/" + tool, nil
		},
		Run: func(_ context.Context, n string, a ...string) ([]byte, error) {
			name, args = n, a
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ExtractWAV(context.Background(), "in.mp4", "out.wav"); err != nil {
		t.Fatal(err)
	}
	if name != "/usr/bin/ffmpeg" {
		t.Fatalf("name %q", name)
	}
	want := []string{"-y", "-i", "in.mp4", "-vn", "-acodec", "pcm_s16le", "out.wav"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("args %#v", args)
	}
}

func TestRemuxArgs(t *testing.T) {
	var args []string
	c, err := New(Options{
		ForceLocal: true,
		LookPath:   func(tool string) (string, error) { return tool, nil },
		Run: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			args = a
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Remux(context.Background(), "v.mp4", "a.wav", "o.mp4", "hevc"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, part := range []string{"-map 0:v:0", "-map 1:a:0", "-c:v copy", "-c:a aac", "-bsf:v:0 filter_units=remove_types=39|40", "o.mp4"} {
		if !strings.Contains(joined, part) {
			t.Fatalf("missing %q in %s", part, joined)
		}
	}
}

func TestDoctorLocal(t *testing.T) {
	c, err := New(Options{
		ForceLocal: true,
		LookPath:   func(string) (string, error) { return "/ffmpeg", nil },
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("ffmpeg version 6.0\nconfig"), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := c.Doctor(context.Background())
	if !r.OK || r.Mode != "local" || !strings.Contains(r.FFmpegVer, "ffmpeg version") {
		t.Fatalf("%+v", r)
	}
}

func TestDoctorDockerMissingImage(t *testing.T) {
	c, err := New(Options{
		WorkDir:     t.TempDir(),
		Image:       "noppler:missing",
		InContainer: boolPtr(false),
		LookPath:    func(string) (string, error) { return "docker", nil },
		RunDocker: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "version" {
				return []byte("29.0"), nil
			}
			if len(args) > 1 && args[0] == "image" {
				return nil, errUnavailable
			}
			return nil, errUnavailable
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := c.Doctor(context.Background())
	if r.OK || !r.DockerOK || r.ImageOK {
		t.Fatalf("%+v", r)
	}
}

func boolPtr(v bool) *bool { return &v }

type simpleErr string

func (e simpleErr) Error() string { return string(e) }

const errUnavailable = simpleErr("unavailable")

func TestStripAndRemuxDropMetadata(t *testing.T) {
	work := t.TempDir()
	var calls [][]string
	c, err := New(Options{
		WorkDir:     work,
		InContainer: boolPtr(true),
		LookPath:    func(name string) (string, error) { return "/usr/bin/" + name, nil },
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{}, args...))
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(work, "in.mov")
	if err := c.StripMetadata(context.Background(), in, filepath.Join(work, "out.mov"), []string{"h264"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Remux(context.Background(), in, filepath.Join(work, "a.wav"), filepath.Join(work, "out.mp4"), "h264"); err != nil {
		t.Fatal(err)
	}
	if err := c.EncodeAudio(context.Background(), filepath.Join(work, "a.wav"), filepath.Join(work, "out.m4a")); err != nil {
		t.Fatal(err)
	}
	for _, args := range calls {
		joined := strings.Join(args, " ")
		for _, need := range []string{"-map_metadata -1", "-map_metadata:s -1", "-map_chapters -1", "-fflags +bitexact"} {
			if !strings.Contains(joined, need) {
				t.Fatalf("missing %q in %s", need, joined)
			}
		}
	}
	if j := strings.Join(calls[0], " "); !strings.Contains(j, "-map -0:d?") || !strings.Contains(j, "-c copy") {
		t.Fatalf("strip args: %s", j)
	}
}

func TestSEIStripArgs(t *testing.T) {
	got := strings.Join(seiStripArgs([]string{"hevc", "mjpeg", "h264", "vp9"}), " ")
	want := "-bsf:v:0 filter_units=remove_types=39|40 -bsf:v:2 filter_units=remove_types=6"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if args := seiStripArgs(nil); len(args) != 0 {
		t.Fatalf("no video streams should add no filters: %v", args)
	}
}

func TestResolveRuntimeImageFallsBackToLocal(t *testing.T) {
	work := t.TempDir()
	var inspected []string
	c, err := New(Options{
		WorkDir:     work,
		InContainer: boolPtr(false),
		LookPath:    func(string) (string, error) { return "/bin/docker", nil },
		RunDocker: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 3 && args[0] == "image" && args[1] == "inspect" {
				inspected = append(inspected, args[2])
				if args[2] == LocalImage {
					return []byte(`[{}]`), nil
				}
				return nil, context.DeadlineExceeded
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Image() != LocalImage {
		t.Fatalf("image=%q want %q inspected=%v", c.Image(), LocalImage, inspected)
	}
}

func TestResolveRuntimeImageKeepsExplicit(t *testing.T) {
	work := t.TempDir()
	c, err := New(Options{
		WorkDir:     work,
		Image:       "custom:tag",
		InContainer: boolPtr(false),
		LookPath:    func(string) (string, error) { return "/bin/docker", nil },
		RunDocker: func(_ context.Context, args ...string) ([]byte, error) {
			t.Fatalf("unexpected docker call: %v", args)
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Image() != "custom:tag" {
		t.Fatalf("image=%q", c.Image())
	}
}

func TestMissingImageGivesClearError(t *testing.T) {
	var ran bool
	c, err := New(Options{
		Image:       "noppler:local",
		WorkDir:     t.TempDir(),
		InContainer: new(bool),
		RunDocker: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "image" {
				return []byte("No such image"), errors.New("exit status 1")
			}
			ran = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Probe(context.Background(), filepath.Join(t.TempDir(), "in.mov"))
	if !errors.Is(err, ErrRuntimeImageMissing) || !strings.Contains(err.Error(), "noppler:local") || !strings.Contains(err.Error(), "build-with-docker.sh") {
		t.Fatalf("want a missing-image error naming the image and the fix, got %v", err)
	}
	if ran {
		t.Fatal("docker run must not be attempted without the image")
	}
}
