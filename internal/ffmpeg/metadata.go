package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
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
	out, err := c.ffprobe(ctx, mediaPath, "-show_chapters")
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
		"-i", inputMedia,
		"-map", "0",
		"-map", "-0:d?",
		"-map", "-0:t?",
		"-c", "copy",
	}
	args = append(args, seiStripArgs(videoCodecs)...)
	return c.ffmpegTo(ctx, outputMedia, append(args, metadataStripArgs...)...)
}

// ExtractWAV demuxes audio to PCM WAV (s16le).
func (c *Client) ExtractWAV(ctx context.Context, inputMedia, outputWAV string) error {
	return c.ffmpegTo(ctx, outputWAV,
		"-i", inputMedia,
		"-vn",
		"-acodec", "pcm_s16le",
	)
}

// ExtractFrame decodes the primary image of a still-image file such as HEIC
// (for a tiled image, the whole grid) and writes it as one uncompressed 8-bit
// RGB BMP. Audio, subtitles, and data are ignored.
func (c *Client) ExtractFrame(ctx context.Context, inputImage, outputBMP string) error {
	return c.ffmpegTo(ctx, outputBMP,
		"-i", inputImage,
		"-an", "-sn", "-dn",
		"-frames:v", "1",
		"-pix_fmt", "bgr24",
		"-c:v", "bmp",
	)
}

// Remux copies the video stream from mediaIn and replaces audio with audioWAV.
// Container, stream, and chapter metadata (including GPS location tags) and
// SEI messages in H.264/HEVC video are dropped so the processed file does not
// carry the source's location. videoCodec is mediaIn's first video codec.
// mediaIn must contain a video stream; use EncodeAudio for audio-only inputs.
func (c *Client) Remux(ctx context.Context, mediaIn, audioWAV, outputMedia, videoCodec string) error {
	args := []string{
		"-i", mediaIn,
		"-i", audioWAV,
		"-map", "0:v:0",
		"-map", "1:a:0",
		"-c:v", "copy",
		"-c:a", "aac",
		"-b:a", "192k",
		"-shortest",
	}
	args = append(args, seiStripArgs([]string{videoCodec})...)
	return c.ffmpegTo(ctx, outputMedia, append(args, metadataStripArgs...)...)
}

// EncodeAudio writes processed WAV audio to outputMedia using a codec suited
// to the destination extension (audio-only files; no video stream).
func (c *Client) EncodeAudio(ctx context.Context, audioWAV, outputMedia string) error {
	args := append([]string{"-i", audioWAV}, audioEncodeArgs(outputMedia)...)
	return c.ffmpegTo(ctx, outputMedia, append(args, metadataStripArgs...)...)
}

func audioEncodeArgs(outputMedia string) []string {
	switch strings.ToLower(filepath.Ext(outputMedia)) {
	case ".wav":
		return []string{"-c:a", "pcm_s16le"}
	case ".flac":
		return []string{"-c:a", "flac"}
	case ".mp3":
		return []string{"-c:a", "libmp3lame", "-b:a", "192k"}
	case ".ogg":
		return []string{"-c:a", "libvorbis", "-q:a", "5"}
	case ".aiff", ".aif":
		return []string{"-c:a", "pcm_s16be"}
	default:
		return []string{"-c:a", "aac", "-b:a", "192k"}
	}
}
