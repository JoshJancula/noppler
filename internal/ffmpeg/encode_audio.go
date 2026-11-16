package ffmpeg

import (
	"context"
	"path/filepath"
	"strings"
)

// EncodeAudio writes processed WAV audio to outputMedia using a codec suited
// to the destination extension (audio-only files; no video stream).
func (c *Client) EncodeAudio(ctx context.Context, audioWAV, outputMedia string) error {
	args := []string{"-y", "-i", audioWAV}
	args = append(args, audioEncodeArgs(outputMedia)...)
	args = append(args, metadataStripArgs...)
	args = append(args, outputMedia)
	_, err := c.tool(ctx, "ffmpeg", args...)
	return err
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
	case ".m4a", ".aac", ".mp4", ".m4v":
		return []string{"-c:a", "aac", "-b:a", "192k"}
	default:
		return []string{"-c:a", "aac", "-b:a", "192k"}
	}
}
