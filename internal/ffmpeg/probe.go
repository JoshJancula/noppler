package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
)

// Info is a subset of ffprobe output needed for processing.
type Info struct {
	DurationSec float64
	SampleRate  int
	Channels    int
	HasAudio    bool
	HasVideo    bool
	FormatName  string
	// VideoCodec is the first video stream's codec name ("h264", "hevc").
	VideoCodec string
}

type probePayload struct {
	Format struct {
		Duration   string `json:"duration"`
		FormatName string `json:"format_name"`
	} `json:"format"`
	Streams []struct {
		CodecType  string `json:"codec_type"`
		CodecName  string `json:"codec_name"`
		SampleRate string `json:"sample_rate"`
		Channels   int    `json:"channels"`
	} `json:"streams"`
}

// Probe inspects a media file with ffprobe.
func (c *Client) Probe(ctx context.Context, mediaPath string) (Info, error) {
	out, err := c.tool(ctx, "ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		mediaPath,
	)
	if err != nil {
		return Info{}, err
	}
	return parseProbe(out)
}

func parseProbe(raw []byte) (Info, error) {
	var p probePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Info{}, fmt.Errorf("ffmpeg: bad ffprobe json: %w", err)
	}
	info := Info{FormatName: p.Format.FormatName}
	if p.Format.Duration != "" {
		if d, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil {
			info.DurationSec = d
		}
	}
	for _, s := range p.Streams {
		switch s.CodecType {
		case "audio":
			info.HasAudio = true
			if info.SampleRate == 0 && s.SampleRate != "" {
				if r, err := strconv.Atoi(s.SampleRate); err == nil {
					info.SampleRate = r
				}
			}
			if info.Channels == 0 && s.Channels > 0 {
				info.Channels = s.Channels
			}
		case "video":
			if !info.HasVideo {
				info.VideoCodec = s.CodecName
			}
			info.HasVideo = true
		}
	}
	if !info.HasAudio {
		return info, fmt.Errorf("ffmpeg: no audio stream")
	}
	if info.SampleRate == 0 {
		return info, fmt.Errorf("ffmpeg: missing sample rate")
	}
	if info.Channels == 0 {
		info.Channels = 1
	}
	return info, nil
}
