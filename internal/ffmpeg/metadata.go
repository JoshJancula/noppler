package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
)

// metadataStripArgs drop global, per-stream, and chapter metadata and suppress
// the encoder tag. Display-matrix side data (rotation) is not metadata and is kept.
var metadataStripArgs = []string{
	"-map_metadata", "-1",
	"-map_metadata:s", "-1",
	"-map_chapters", "-1",
	"-fflags", "+bitexact",
}

// seiNALTypes are the NAL unit types that hold SEI messages. Cameras put
// per-frame vendor data there (Apple writes some to every frame; drones and
// dashcams use it for flight and GPS logs) and it survives a stream copy.
var seiNALTypes = map[string]string{
	"h264": "6",
	"hevc": "39|40",
}

// seiStripArgs returns per-stream bitstream filters that drop SEI units from
// the output video streams whose input codecs are listed (in order). Only
// whole SEI units can be dropped, so HDR hints carried in SEI go too; the
// stream header's HDR signalling and Dolby Vision RPUs are untouched.
func seiStripArgs(videoCodecs []string) []string {
	var args []string
	for i, codec := range videoCodecs {
		if types, ok := seiNALTypes[codec]; ok {
			args = append(args, fmt.Sprintf("-bsf:v:%d", i), "filter_units=remove_types="+types)
		}
	}
	return args
}

// VideoCodecs lists the codecs of m's video streams in order.
func (m MediaMeta) VideoCodecs() []string {
	var out []string
	for _, s := range m.Streams {
		if s.CodecType == "video" {
			out = append(out, s.CodecName)
		}
	}
	return out
}

// StreamMeta is one stream's codec type and tags.
type StreamMeta struct {
	CodecType string            `json:"codec_type"`
	CodecName string            `json:"codec_name"`
	Tags      map[string]string `json:"tags"`
}

// MediaMeta is the tag view of a media file used by metadata scrubbing.
type MediaMeta struct {
	FormatTags map[string]string
	Streams    []StreamMeta
	Chapters   int
}

type metaPayload struct {
	Format struct {
		Tags map[string]string `json:"tags"`
	} `json:"format"`
	Streams  []StreamMeta      `json:"streams"`
	Chapters []json.RawMessage `json:"chapters"`
}

// Metadata reads container, stream, and chapter tags with ffprobe.
func (c *Client) Metadata(ctx context.Context, mediaPath string) (MediaMeta, error) {
	out, err := c.tool(ctx, "ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-show_chapters",
		mediaPath,
	)
	if err != nil {
		return MediaMeta{}, err
	}
	return parseMetadata(out)
}

func parseMetadata(raw []byte) (MediaMeta, error) {
	var p metaPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return MediaMeta{}, fmt.Errorf("ffmpeg: bad ffprobe json: %w", err)
	}
	if len(p.Streams) == 0 {
		return MediaMeta{}, fmt.Errorf("ffmpeg: no media streams")
	}
	return MediaMeta{FormatTags: p.Format.Tags, Streams: p.Streams, Chapters: len(p.Chapters)}, nil
}

// StripMetadata stream-copies every audio, video, and subtitle stream into
// outputMedia without metadata, chapters, data tracks (for example QuickTime
// timed-metadata tracks), attachments, or SEI messages in H.264/HEVC video
// (videoCodecs lists the input's video streams' codecs, in order). Nothing is
// re-encoded.
func (c *Client) StripMetadata(ctx context.Context, inputMedia, outputMedia string, videoCodecs []string) error {
	args := []string{
		"-y",
		"-i", inputMedia,
		"-map", "0",
		"-map", "-0:d?",
		"-map", "-0:t?",
		"-c", "copy",
	}
	args = append(args, seiStripArgs(videoCodecs)...)
	args = append(args, metadataStripArgs...)
	args = append(args, outputMedia)
	_, err := c.tool(ctx, "ffmpeg", args...)
	return err
}
