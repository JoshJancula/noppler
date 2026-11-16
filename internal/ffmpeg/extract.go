package ffmpeg

import "context"

// ExtractWAV demuxes audio to PCM WAV (s16le).
func (c *Client) ExtractWAV(ctx context.Context, inputMedia, outputWAV string) error {
	_, err := c.tool(ctx, "ffmpeg",
		"-y",
		"-i", inputMedia,
		"-vn",
		"-acodec", "pcm_s16le",
		outputWAV,
	)
	return err
}
