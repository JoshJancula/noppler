// Package ffmpeg probes, extracts, and remuxes media via local ffmpeg (in-container)
// or ephemeral docker run on the host. DSP does not live here.
package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultImage is the published runtime image that ships noppler + ffmpeg.
const DefaultImage = "ghcr.io/joshjancula/noppler:latest"

// LocalImage is the image tag produced by `make docker-image`.
const LocalImage = "noppler:local"

// Runner executes a command and returns combined stdout (stderr may be included).
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// DockerRunner executes `docker` with the given args.
type DockerRunner func(ctx context.Context, args ...string) ([]byte, error)

// Options configures a Client.
type Options struct {
	Image   string
	WorkDir string // host directory bind-mounted at /work for Docker mode
	// ForceLocal skips Docker even on the host (tests / explicit override).
	ForceLocal bool
	// InContainer overrides auto-detect when non-nil.
	InContainer *bool
	Run         Runner
	RunDocker   DockerRunner
	LookPath    func(string) (string, error)
	Getenv      func(string) string
}

// Client runs ffprobe/ffmpeg through the selected backend.
type Client struct {
	image       string
	workDir     string
	local       bool
	run         Runner
	runDocker   DockerRunner
	lookPath    func(string) (string, error)
	getenv      func(string) string
	containerFS string // mount point inside container

	imageOnce sync.Once
	imageErr  error
}

// ErrRuntimeImageMissing means the Docker runtime image is not on this
// machine. Docker would try to pull it, and the error it gives when the pull
// is refused does not say what to do.
var ErrRuntimeImageMissing = errors.New("the noppler runtime image is not installed")

// requireImage checks once that the runtime image is present locally.
func (c *Client) requireImage(ctx context.Context) error {
	c.imageOnce.Do(func() {
		if imageInspectOK(ctx, c.runDocker, c.image) {
			return
		}
		c.imageErr = fmt.Errorf("%w (looked for %s): video and audio need it for ffmpeg; build it by rerunning ./scripts/build/build-with-docker.sh (or make docker-image), then run noppler doctor", ErrRuntimeImageMissing, c.image)
	})
	return c.imageErr
}

// New builds a Client. Host default is Docker; in-container default is local exec.
func New(opts Options) (*Client, error) {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	run := opts.Run
	if run == nil {
		run = defaultRun
	}
	drun := opts.RunDocker
	if drun == nil {
		drun = defaultDockerRun
	}
	inCont := opts.ForceLocal
	if opts.InContainer != nil {
		inCont = *opts.InContainer
	} else if !opts.ForceLocal {
		inCont = detectInContainer(getenv)
	}
	image := opts.Image
	if image == "" {
		image = getenv("NOPPLER_FFMPEG_IMAGE")
	}
	if image == "" {
		if inCont || opts.ForceLocal {
			image = DefaultImage
		} else {
			image = resolveRuntimeImage(drun, look)
		}
	}
	c := &Client{
		image:       image,
		workDir:     opts.WorkDir,
		local:       inCont || opts.ForceLocal,
		run:         run,
		runDocker:   drun,
		lookPath:    look,
		getenv:      getenv,
		containerFS: "/work",
	}
	if !c.local && c.workDir == "" {
		return nil, fmt.Errorf("ffmpeg: WorkDir is required for Docker mode")
	}
	return c, nil
}

func detectInContainer(getenv func(string) string) bool {
	if getenv("NOPPLER_IN_CONTAINER") == "1" {
		return true
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// resolveRuntimeImage prefers a locally available image so desktop/CLI do not
// attempt a GHCR pull when `make docker-image` already built noppler:local.
func resolveRuntimeImage(run DockerRunner, look func(string) (string, error)) string {
	if _, err := look("docker"); err != nil {
		return DefaultImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if imageInspectOK(ctx, run, DefaultImage) {
		return DefaultImage
	}
	if imageInspectOK(ctx, run, LocalImage) {
		return LocalImage
	}
	return DefaultImage
}

func imageInspectOK(ctx context.Context, run DockerRunner, image string) bool {
	_, err := run(ctx, "image", "inspect", image)
	return err == nil
}

func defaultRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			return nil, fmt.Errorf("%s failed: %w", name, err)
		}
		return nil, fmt.Errorf("%s failed: %s", name, truncate(msg, 512))
	}
	return out.Bytes(), nil
}

func defaultDockerRun(ctx context.Context, args ...string) ([]byte, error) {
	return defaultRun(ctx, "docker", args...)
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		return 0, errors.New("command output too large")
	}
	return b.Buffer.Write(p)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (c *Client) tool(ctx context.Context, tool string, args ...string) ([]byte, error) {
	if c.local {
		path, err := c.lookPath(tool)
		if err != nil {
			return nil, fmt.Errorf("%s not found on PATH", tool)
		}
		return c.run(ctx, path, args...)
	}
	if err := c.requireImage(ctx); err != nil {
		return nil, err
	}
	absWork, err := filepath.Abs(c.workDir)
	if err != nil {
		return nil, err
	}
	mapped := make([]string, len(args))
	for i, a := range args {
		mapped[i], err = c.mapArg(absWork, a)
		if err != nil {
			return nil, err
		}
	}
	dargs := []string{
		"run", "--rm",
		"-v", absWork + ":" + c.containerFS,
		"-w", c.containerFS,
		"--entrypoint", tool,
		c.image,
	}
	dargs = append(dargs, mapped...)
	return c.runDocker(ctx, dargs...)
}

// mapArg rewrites absolute host paths under WorkDir to container paths.
func (c *Client) mapArg(absWork, arg string) (string, error) {
	if arg == "" || strings.HasPrefix(arg, "-") {
		return arg, nil
	}
	if !filepath.IsAbs(arg) {
		// Relative paths are interpreted inside the container workdir.
		return filepath.ToSlash(arg), nil
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absWork, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("ffmpeg: path %q is outside WorkDir %q", arg, absWork)
	}
	return filepath.ToSlash(filepath.Join(c.containerFS, rel)), nil
}

// Image returns the configured runtime image reference.
func (c *Client) Image() string { return c.image }

// Local reports whether the client uses host/container-local ffmpeg.
func (c *Client) Local() bool { return c.local }
