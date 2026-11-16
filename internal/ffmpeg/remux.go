package ffmpeg

import "context"

// Remux copies the video stream from mediaIn and replaces audio with audioWAV.
// Container, stream, and chapter metadata (including GPS location tags) and
// SEI messages in H.264/HEVC video are dropped so the processed file does not
// carry the source's location. videoCodec is mediaIn's first video codec.
// mediaIn must contain a video stream; use EncodeAudio for audio-only inputs.
func (c *Client) Remux(ctx context.Context, mediaIn, audioWAV, outputMedia, videoCodec string) error {
	args := []string{
		"-y",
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
	args = append(args, metadataStripArgs...)
	args = append(args, outputMedia)
	_, err := c.tool(ctx, "ffmpeg", args...)
	return err
}
