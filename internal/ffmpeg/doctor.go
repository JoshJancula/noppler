package ffmpeg

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DoctorReport is a machine-friendly readiness snapshot.
type DoctorReport struct {
	OK         bool     `json:"ok"`
	Mode       string   `json:"mode"` // docker|local
	Image      string   `json:"image,omitempty"`
	DockerPath string   `json:"docker_path,omitempty"`
	DockerOK   bool     `json:"docker_ok"`
	ImageOK    bool     `json:"image_ok"`
	FFmpegOK   bool     `json:"ffmpeg_ok"`
	FFmpegVer  string   `json:"ffmpeg_version,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

// Doctor checks Docker/image or local ffmpeg depending on mode.
func (c *Client) Doctor(ctx context.Context) DoctorReport {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	r := DoctorReport{Image: c.image}
	if c.local {
		r.Mode = "local"
		r.OK = c.doctorLocal(ctx, &r)
		return r
	}
	r.Mode = "docker"
	r.OK = c.doctorDocker(ctx, &r)
	return r
}

func (c *Client) doctorLocal(ctx context.Context, r *DoctorReport) bool {
	path, err := c.lookPath("ffmpeg")
	if err != nil {
		r.Notes = append(r.Notes, "ffmpeg missing on PATH")
		return false
	}
	r.FFmpegOK = true
	out, err := c.run(ctx, path, "-version")
	if err != nil {
		r.Notes = append(r.Notes, "ffmpeg -version failed")
		return false
	}
	r.FFmpegVer = firstLine(string(out))
	return true
}

func (c *Client) doctorDocker(ctx context.Context, r *DoctorReport) bool {
	path, err := c.lookPath("docker")
	if err != nil {
		r.Notes = append(r.Notes, "docker missing; install Docker Desktop or Engine")
		return false
	}
	r.DockerPath = path
	if _, err := c.runDocker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		r.Notes = append(r.Notes, "docker daemon not reachable")
		return false
	}
	r.DockerOK = true
	if _, err := c.runDocker(ctx, "image", "inspect", c.image); err != nil {
		r.Notes = append(r.Notes, fmt.Sprintf("image %s not present locally; pull or make docker-image", c.image))
		// Not fatal for doctor OK? Plan said present or pullable. Mark ImageOK false but allow soft fail.
		r.ImageOK = false
	} else {
		r.ImageOK = true
	}
	// Best-effort ffmpeg version via the image when present.
	if r.ImageOK {
		out, err := c.runDocker(ctx, "run", "--rm", "--entrypoint", "ffmpeg", c.image, "-version")
		if err != nil {
			r.Notes = append(r.Notes, "ffmpeg inside image failed")
			r.FFmpegOK = false
		} else {
			r.FFmpegOK = true
			r.FFmpegVer = firstLine(string(out))
		}
	}
	// Ready enough to attempt processing if docker works; missing image is a problem.
	return r.DockerOK && r.ImageOK && r.FFmpegOK
}

// DefaultDoctor builds a temporary client for CLI doctor without a work dir.
func DefaultDoctor(ctx context.Context, getenv func(string) string) DoctorReport {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	inCont := detectInContainer(getenv)
	opts := Options{Getenv: getenv, LookPath: exec.LookPath}
	if inCont {
		t := true
		opts.InContainer = &t
		opts.ForceLocal = true
	} else {
		// Docker doctor does not need WorkDir.
		opts.WorkDir = "/tmp"
		f := false
		opts.InContainer = &f
	}
	c, err := New(opts)
	if err != nil {
		return DoctorReport{OK: false, Notes: []string{err.Error()}}
	}
	return c.Doctor(ctx)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
