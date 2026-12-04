package ffmpeg

import (
	"context"
	"errors"
	"os"
	"os/exec"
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
	if _, err := c.mapArg(absWork, filepath.Join(t.TempDir(), "elsewhere.mp4")); err == nil {
		t.Fatal("expected outside workdir error")
	}
}

func TestDockerToolArgs(t *testing.T) {
	work := t.TempDir()
	var got []string
	c, err := New(Options{
		WorkDir:     work,
		Image:       "noppler:test",
		InContainer: new(false),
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

func TestExtractFrameArgs(t *testing.T) {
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
	if err := c.ExtractFrame(context.Background(), "in.heic", "out.bmp"); err != nil {
		t.Fatal(err)
	}
	want := "-y -i in.heic -an -sn -dn -frames:v 1 -pix_fmt bgr24 -c:v bmp out.bmp"
	if got := strings.Join(args, " "); got != want {
		t.Fatalf("args %q", got)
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
		InContainer: new(false),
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

var errUnavailable = errors.New("unavailable")

func TestStripAndRemuxDropMetadata(t *testing.T) {
	work := t.TempDir()
	var calls [][]string
	c, err := New(Options{
		WorkDir:     work,
		InContainer: new(true),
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
		InContainer: new(false),
		LookPath:    dockerOnly,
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
		InContainer: new(false),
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

func TestAudioEncodeArgs(t *testing.T) {
	cases := map[string]string{
		"out.wav":  "pcm_s16le",
		"out.mp3":  "libmp3lame",
		"out.flac": "flac",
		"out.m4a":  "aac",
		"out.ogg":  "libvorbis",
	}
	for path, want := range cases {
		args := audioEncodeArgs(path)
		found := false
		for i, a := range args {
			if a == "-c:a" && i+1 < len(args) && args[i+1] == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: %#v", path, args)
		}
	}
}

// dockerOnly finds docker and nothing else on PATH.
func dockerOnly(name string) (string, error) {
	if name == "docker" {
		return "/bin/docker", nil
	}
	return "", exec.ErrNotFound
}

// fakeTools writes empty ffmpeg and ffprobe files into dir.
func fakeTools(t *testing.T, dir string) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(toolPath(dir, tool), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackendSelection(t *testing.T) {
	// Resolved up front: macOS temp dirs sit behind the /var symlink.
	tempDir := func() string {
		d, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	bundled := tempDir()
	fakeTools(t, bundled)
	app := tempDir()
	for _, d := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(app, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fakeTools(t, filepath.Join(app, "Resources"))
	for _, exe := range []string{filepath.Join(bundled, "noppler"), filepath.Join(app, "MacOS", "noppler")} {
		if err := os.WriteFile(exe, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "noppler")
	if err := os.Symlink(filepath.Join(bundled, "noppler"), link); err != nil {
		t.Fatal(err)
	}
	onPath := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	empty := tempDir()
	for _, tc := range []struct {
		name   string
		exe    string
		env    map[string]string
		image  string
		look   func(string) (string, error)
		binDir string // "" with local=true means PATH
		local  bool
	}{
		{"bundled beside the executable", filepath.Join(bundled, "noppler"), nil, "", dockerOnly, bundled, true},
		{"bundled behind a symlink", link, nil, "", dockerOnly, bundled, true},
		{"macOS app Resources", filepath.Join(app, "MacOS", "noppler"), nil, "", dockerOnly, filepath.Join(app, "MacOS", "..", "Resources"), true},
		{"env dir wins over bundled", filepath.Join(bundled, "noppler"), map[string]string{"NOPPLER_FFMPEG_DIR": "/opt/ff"}, "", dockerOnly, "/opt/ff", true},
		{"PATH when nothing is bundled", filepath.Join(empty, "noppler"), nil, "", onPath, "", true},
		{"Docker when ffmpeg is nowhere", filepath.Join(empty, "noppler"), nil, "", dockerOnly, "", false},
		{"explicit image means Docker", filepath.Join(bundled, "noppler"), nil, "custom:tag", onPath, "", false},
		{"env image means Docker", filepath.Join(bundled, "noppler"), map[string]string{"NOPPLER_FFMPEG_IMAGE": "custom:tag"}, "", onPath, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Options{
				Image:       tc.image,
				WorkDir:     t.TempDir(),
				InContainer: new(false),
				LookPath:    tc.look,
				Getenv:      func(k string) string { return tc.env[k] },
				Executable:  func() (string, error) { return tc.exe, nil },
				RunDocker:   func(context.Context, ...string) ([]byte, error) { return nil, errUnavailable },
			})
			if err != nil {
				t.Fatal(err)
			}
			if c.local != tc.local || c.binDir != tc.binDir {
				t.Fatalf("local=%v binDir=%q, want local=%v binDir=%q", c.local, c.binDir, tc.local, tc.binDir)
			}
			if !tc.local && c.Image() == "" {
				t.Fatal("Docker backend without an image")
			}
		})
	}
}

func TestBundledToolsRun(t *testing.T) {
	dir := t.TempDir()
	fakeTools(t, dir)
	var ran []string
	c, err := New(Options{
		InContainer: new(false),
		LookPath:    dockerOnly,
		Getenv:      func(string) string { return "" },
		Executable:  func() (string, error) { return filepath.Join(dir, "noppler"), nil },
		Run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			ran = append(ran, name)
			return []byte("ffmpeg version 7.1\n"), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ExtractWAV(context.Background(), "in.mp4", "out.wav"); err != nil {
		t.Fatal(err)
	}
	r := c.Doctor(context.Background())
	want := toolPath(dir, "ffmpeg")
	if ran[0] != want || !r.OK || r.Mode != "local" || r.FFmpegPath != want {
		t.Fatalf("ran %v, doctor %+v", ran, r)
	}
}
