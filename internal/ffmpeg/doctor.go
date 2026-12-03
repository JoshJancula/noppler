package ffmpeg

import (
	"context"
	"fmt"
	"os"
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
	FFmpegPath string   `json:"ffmpeg_path,omitempty"`
	FFmpegVer  string   `json:"ffmpeg_version,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

// Doctor checks the ffmpeg backend New chose: local binaries or Docker.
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
	for _, tool := range []string{"ffprobe", "ffmpeg"} {
		path, err := c.localTool(tool)
		if err != nil {
			r.Notes = append(r.Notes, err.Error())
			return false
		}
		out, err := c.run(ctx, path, "-version")
		if err != nil {
			r.Notes = append(r.Notes, fmt.Sprintf("%s -version failed: %v", path, err))
			return false
		}
		if tool == "ffmpeg" {
			r.FFmpegOK, r.FFmpegPath, r.FFmpegVer = true, path, firstLine(string(out))
		}
	}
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
	_, err = c.runDocker(ctx, "image", "inspect", c.image)
	r.ImageOK = err == nil
	if !r.ImageOK {
		r.Notes = append(r.Notes, fmt.Sprintf("image %s not present locally; pull or make docker-image", c.image))
	}
	// Best-effort ffmpeg version via the image when present.
	if r.ImageOK {
		out, err := c.runDocker(ctx, "run", "--rm", "--entrypoint", "ffmpeg", c.image, "-version")
		if err != nil {
			r.Notes = append(r.Notes, "ffmpeg inside image failed")
		} else {
			r.FFmpegOK = true
			r.FFmpegVer = firstLine(string(out))
		}
	}
	// Ready enough to attempt processing if docker works; missing image is a problem.
	return r.DockerOK && r.ImageOK && r.FFmpegOK
}

// DefaultDoctor checks the backend processing would use.
func DefaultDoctor(ctx context.Context, getenv func(string) string) DoctorReport {
	c, err := New(Options{Getenv: getenv, WorkDir: os.TempDir()})
	if err != nil {
		return DoctorReport{OK: false, Notes: []string{err.Error()}}
	}
	return c.Doctor(ctx)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}
