package ffmpeg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// ErrVideoNeedsLocal means video frames can only be piped through an ffmpeg
// that runs on this machine (bundled or on PATH), not through Docker.
var ErrVideoNeedsLocal = errors.New("ffmpeg: re-encoding video needs a local ffmpeg")

// ErrNoVideoEncoder: this ffmpeg has no encoder that works here for H.264,
// HEVC or AV1, so it cannot write video.
var ErrNoVideoEncoder = errors.New("ffmpeg: no usable video encoder (H.264, HEVC, or AV1)")

// VideoInfo describes the first video stream of a file, as frames are
// decoded from it: Width and Height are upright (rotation applied).
type VideoInfo struct {
	Width, Height int
	// Rotation is the display rotation in the source, in degrees; frames are
	// decoded upright, so the output carries none.
	Rotation int
	// FrameRate is the average rate as a fraction ("30000/1001").
	FrameRate string
	// VFR: the stream's frame timing varies. Every stream is decoded at
	// FrameRate, so a VFR stream has frames repeated or dropped to fit.
	VFR bool
	// Depth is 8 or 10 bits per sample.
	Depth int
	// HDR: the transfer is PQ (smpte2084) or HLG (arib-std-b67).
	HDR                                                   bool
	ColorPrimaries, ColorTransfer, ColorSpace, ColorRange string
	Codec                                                 string
	BitRate                                               int // bits per second; 0 when unknown
	Frames                                                int // 0 when unknown
	DurationSec                                           float64
	HasAudio                                              bool
	// AudioCodec is the first audio stream's codec; "" without audio.
	AudioCodec string
}

// FrameSize is the size in bytes of one decoded frame: planar YUV 4:2:0, one
// byte per sample at 8 bits, two (little-endian) at 10.
func (v VideoInfo) FrameSize() int {
	cw, ch := (v.Width+1)/2, (v.Height+1)/2
	return (v.Width*v.Height + 2*cw*ch) * v.bytesPerSample()
}

func (v VideoInfo) bytesPerSample() int {
	if v.Depth > 8 {
		return 2
	}
	return 1
}

func (v VideoInfo) pixFmt() string {
	if v.Depth > 8 {
		return "yuv420p10le"
	}
	return "yuv420p"
}

type videoProbe struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType      string `json:"codec_type"`
		CodecName      string `json:"codec_name"`
		Width          int    `json:"width"`
		Height         int    `json:"height"`
		PixFmt         string `json:"pix_fmt"`
		RFrameRate     string `json:"r_frame_rate"`
		AvgFrameRate   string `json:"avg_frame_rate"`
		NbFrames       string `json:"nb_frames"`
		BitRate        string `json:"bit_rate"`
		BitsPerRaw     string `json:"bits_per_raw_sample"`
		ColorRange     string `json:"color_range"`
		ColorSpace     string `json:"color_space"`
		ColorTransfer  string `json:"color_transfer"`
		ColorPrimaries string `json:"color_primaries"`
		SideData       []struct {
			Type     string `json:"side_data_type"`
			Rotation int    `json:"rotation"`
		} `json:"side_data_list"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
}

// ProbeVideo describes mediaPath's first video stream (cover art excluded).
func (c *Client) ProbeVideo(ctx context.Context, mediaPath string) (VideoInfo, error) {
	out, err := c.ffprobe(ctx, mediaPath)
	if err != nil {
		return VideoInfo{}, err
	}
	return parseVideoProbe(out)
}

func parseVideoProbe(raw []byte) (VideoInfo, error) {
	var p videoProbe
	if err := json.Unmarshal(raw, &p); err != nil {
		return VideoInfo{}, fmt.Errorf("ffmpeg: bad ffprobe json: %w", err)
	}
	var v VideoInfo
	found := false
	for _, s := range p.Streams {
		switch {
		case s.CodecType == "audio":
			if !v.HasAudio {
				v.AudioCodec = s.CodecName
			}
			v.HasAudio = true
		case s.CodecType == "video" && s.Disposition.AttachedPic == 0 && !found:
			found = true
			v.Width, v.Height, v.Codec = s.Width, s.Height, s.CodecName
			for _, sd := range s.SideData {
				if sd.Type == "Display Matrix" {
					v.Rotation = sd.Rotation
				}
			}
			if r := ((v.Rotation % 360) + 360) % 360; r == 90 || r == 270 {
				v.Width, v.Height = v.Height, v.Width
			}
			v.FrameRate = s.AvgFrameRate
			if rate(v.FrameRate) <= 0 {
				v.FrameRate = s.RFrameRate
			}
			v.VFR = rate(s.RFrameRate) > 0 && rate(s.AvgFrameRate) > 0 &&
				math.Abs(rate(s.RFrameRate)-rate(s.AvgFrameRate)) > 0.01*rate(s.AvgFrameRate)
			v.Depth = 8
			if bits, _ := strconv.Atoi(s.BitsPerRaw); bits > 8 || strings.Contains(s.PixFmt, "10") || strings.Contains(s.PixFmt, "p010") {
				v.Depth = 10
			}
			v.ColorPrimaries, v.ColorTransfer = s.ColorPrimaries, s.ColorTransfer
			v.ColorSpace, v.ColorRange = s.ColorSpace, s.ColorRange
			v.HDR = s.ColorTransfer == "smpte2084" || s.ColorTransfer == "arib-std-b67"
			v.BitRate, _ = strconv.Atoi(s.BitRate)
			v.Frames, _ = strconv.Atoi(s.NbFrames)
		}
	}
	if !found {
		return VideoInfo{}, errors.New("ffmpeg: no video stream")
	}
	if v.Width < 2 || v.Height < 2 || rate(v.FrameRate) <= 0 {
		return VideoInfo{}, fmt.Errorf("ffmpeg: unusable video stream (%dx%d at %q)", v.Width, v.Height, v.FrameRate)
	}
	if d, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil {
		v.DurationSec = d
	}
	return v, nil
}

// rate is a fraction such as "30000/1001" as a number; 0 when unusable.
func rate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	n, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	if !ok {
		return n
	}
	d, err := strconv.ParseFloat(den, 64)
	if err != nil || d == 0 {
		return 0
	}
	return n / d
}

// stream is a running local ffmpeg with one end of a pipe.
type stream struct {
	cmd    *exec.Cmd
	stderr limitedBuffer
	once   sync.Once
	err    error
}

func (c *Client) startFFmpeg(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) (*stream, error) {
	if !c.local {
		return nil, ErrVideoNeedsLocal
	}
	path, err := c.localTool("ffmpeg")
	if err != nil {
		return nil, err
	}
	s := &stream{cmd: exec.CommandContext(ctx, path, append([]string{"-hide_banner", "-v", "error", "-nostdin"}, args...)...)}
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = stdin, stdout, &s.stderr
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	return s, nil
}

// wait waits for ffmpeg to exit; every call returns the same result.
func (s *stream) wait() error {
	s.once.Do(func() {
		if err := s.cmd.Wait(); err != nil {
			if msg := strings.TrimSpace(s.stderr.String()); msg != "" {
				s.err = fmt.Errorf("ffmpeg failed: %s", truncate(msg, 512))
			} else {
				s.err = fmt.Errorf("ffmpeg failed: %w", err)
			}
		}
	})
	return s.err
}

// FrameReader streams decoded frames of a video, upright, in the layout
// FrameSize describes.
type FrameReader struct {
	info VideoInfo
	r    io.ReadCloser
	s    *stream
}

// DecodeFrames starts decoding mediaPath's first video stream at
// info.FrameRate, so the frame count matches the duration the encoder writes
// and the audio stays in sync.
func (c *Client) DecodeFrames(ctx context.Context, mediaPath string, info VideoInfo) (*FrameReader, error) {
	pr, pw := io.Pipe()
	s, err := c.startFFmpeg(ctx, decodeArgs(mediaPath, info), nil, pw)
	if err != nil {
		return nil, err
	}
	go func() { pw.CloseWithError(s.wait()) }()
	return &FrameReader{info: info, r: pr, s: s}, nil
}

func decodeArgs(mediaPath string, info VideoInfo) []string {
	return []string{
		"-i", mediaPath, "-map", "0:v:0", "-an", "-sn", "-dn",
		"-fps_mode", "cfr", "-r", info.FrameRate,
		"-pix_fmt", info.pixFmt(), "-f", "rawvideo", "pipe:1",
	}
}

// Next fills buf (FrameSize bytes) with the next frame. It returns io.EOF
// after the last frame.
func (f *FrameReader) Next(buf []byte) error {
	_, err := io.ReadFull(f.r, buf)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("ffmpeg: video ended inside a frame")
	}
	return err
}

// Close stops the decoder.
func (f *FrameReader) Close() error { return f.r.Close() }

// VideoEncoder names an ffmpeg video encoder and the arguments it is run with.
type VideoEncoder struct {
	Name string
	Args []string
}

// encoder preference: the OS encoders give H.264 or HEVC that every platform
// plays; SVT-AV1 is the software fallback where none is available.
var (
	h264Encoders = []string{"h264_videotoolbox", "h264_mf"}
	hevcEncoders = []string{"hevc_videotoolbox", "hevc_mf"}
)

var encoderList = struct {
	sync.Mutex
	byPath map[string]string
}{byPath: map[string]string{}}

// encoders is ffmpeg -encoders, cached per ffmpeg binary.
func (c *Client) encoders(ctx context.Context) (string, error) {
	path, err := c.localTool("ffmpeg")
	if err != nil {
		return "", err
	}
	key := binaryKey(path)
	encoderList.Lock()
	defer encoderList.Unlock()
	if out, ok := encoderList.byPath[key]; ok {
		return out, nil
	}
	out, err := c.run(ctx, path, "-hide_banner", "-encoders")
	if err != nil {
		return "", err
	}
	encoderList.byPath[key] = string(out)
	return string(out), nil
}

// binaryKey names an ffmpeg binary for the caches: its path, size and time,
// so one replaced while the app runs is checked again.
func binaryKey(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return path
	}
	return fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
}

func hasEncoder(list, name string) bool {
	for line := range strings.Lines(list) {
		if f := strings.Fields(line); len(f) >= 2 && f[1] == name {
			return true
		}
	}
	return false
}

// ChooseEncoder picks the encoder for re-encoding a video like info: HEVC
// Main 10 for HDR or 10-bit sources, else the source's family (HEVC for
// HEVC, H.264 otherwise), from the OS encoders; SVT-AV1 when none works. An
// encoder built in is not always usable (no hardware, a Windows edition
// without the codec, no 10-bit support), so each is tried on a short test
// clip first. The bitrate follows the source's, so quality and size stay
// close.
func (c *Client) ChooseEncoder(ctx context.Context, info VideoInfo) (VideoEncoder, error) {
	if !c.local {
		return VideoEncoder{}, ErrVideoNeedsLocal
	}
	list, err := c.encoders(ctx)
	if err != nil {
		return VideoEncoder{}, err
	}
	var errs []error
	for _, enc := range encoderCandidates(list, info) {
		if err := c.tryEncoder(ctx, enc, info); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", enc.Name, err))
			continue
		}
		return enc, nil
	}
	return VideoEncoder{}, errors.Join(append([]error{ErrNoVideoEncoder}, errs...)...)
}

var encoderChecks = struct {
	sync.Mutex
	byKey map[string]error
}{byKey: map[string]error{}}

// tryEncoder encodes a few frames shaped like info with enc, once per
// ffmpeg, encoder and bit depth.
func (c *Client) tryEncoder(ctx context.Context, enc VideoEncoder, info VideoInfo) error {
	path, err := c.localTool("ffmpeg")
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%s|%s|%d", binaryKey(path), enc.Name, info.Depth)
	encoderChecks.Lock()
	defer encoderChecks.Unlock()
	if err, ok := encoderChecks.byKey[key]; ok {
		return err
	}
	args := []string{"-hide_banner", "-v", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30:duration=0.2,format=" + info.pixFmt()}
	args = append(append(args, enc.Args...), "-f", "null", "-")
	_, err = c.run(ctx, path, args...)
	encoderChecks.byKey[key] = err
	return err
}

// encoderCandidates lists the encoders to try for info, best first.
func encoderCandidates(list string, info VideoInfo) []VideoEncoder {
	bitrate := info.BitRate
	if bitrate <= 0 {
		// About 0.1 bit per pixel per frame: an ordinary phone clip.
		bitrate = int(0.1 * float64(info.Width*info.Height) * rate(info.FrameRate))
	}
	b := strconv.Itoa(bitrate)
	candidates := h264Encoders
	switch {
	case info.Depth > 8 || info.HDR:
		// H.264 from these encoders is 8-bit only; AV1 is the 10-bit fallback.
		candidates = hevcEncoders
	case info.Codec == "hevc":
		candidates = append(slices.Clone(hevcEncoders), h264Encoders...)
	}
	var out []VideoEncoder
	for _, name := range candidates {
		if !hasEncoder(list, name) {
			continue
		}
		args := []string{"-c:v", name, "-b:v", b, "-maxrate", strconv.Itoa(bitrate * 3 / 2), "-bufsize", strconv.Itoa(bitrate * 2)}
		switch {
		case strings.HasPrefix(name, "hevc") && info.Depth > 8:
			args = append(args, "-profile:v", "main10", "-pix_fmt", "p010le", "-tag:v", "hvc1")
		case strings.HasPrefix(name, "hevc"):
			args = append(args, "-pix_fmt", "nv12", "-tag:v", "hvc1")
		default:
			args = append(args, "-pix_fmt", "nv12")
		}
		if strings.HasSuffix(name, "_videotoolbox") {
			// Fail instead of falling back to Apple's slow software path silently.
			args = append(args, "-allow_sw", "0")
		}
		out = append(out, VideoEncoder{Name: name, Args: args})
	}
	// A user's own ffmpeg may have libx264 (GPL, never shipped with Noppler)
	// and no OS encoder. It is 8-bit only.
	if info.Depth <= 8 && !info.HDR && hasEncoder(list, "libx264") {
		out = append(out, VideoEncoder{Name: "libx264", Args: []string{"-c:v", "libx264", "-preset", "medium", "-crf", "20", "-pix_fmt", "yuv420p"}})
	}
	if hasEncoder(list, "libsvtav1") {
		out = append(out, VideoEncoder{Name: "libsvtav1", Args: []string{"-c:v", "libsvtav1", "-preset", "8", "-crf", "32", "-pix_fmt", info.pixFmt()}})
	}
	return out
}

// FrameWriter encodes frames written to it into a file with the source's
// audio.
type FrameWriter struct {
	w io.WriteCloser
	s *stream
}

// EncodeOptions says what goes into an encoded video besides the frames.
type EncodeOptions struct {
	// AudioFrom is a media file whose first audio stream is copied; empty for
	// no audio.
	AudioFrom string
	// AudioWAV, when set, replaces AudioFrom with processed audio, encoded
	// as AAC.
	AudioWAV string
}

// EncodeFrames starts writing frames shaped like info to outputMedia with
// enc. Container, stream and chapter metadata are not carried over; colour
// tags are, so HDR stays HDR.
//
// outputMedia is replaced if it exists, and a run stopped with Abort leaves
// a partial file there: write to a temporary path and move the result into
// place once Close succeeds.
func (c *Client) EncodeFrames(ctx context.Context, outputMedia string, info VideoInfo, enc VideoEncoder, opt EncodeOptions) (*FrameWriter, error) {
	pr, pw := io.Pipe()
	s, err := c.startFFmpeg(ctx, encodeArgs(outputMedia, info, enc, opt), pr, nil)
	if err != nil {
		return nil, err
	}
	go func() { pr.CloseWithError(s.wait()) }()
	return &FrameWriter{w: pw, s: s}, nil
}

func encodeArgs(outputMedia string, info VideoInfo, enc VideoEncoder, opt EncodeOptions) []string {
	args := []string{
		"-f", "rawvideo", "-pix_fmt", info.pixFmt(),
		"-s", fmt.Sprintf("%dx%d", info.Width, info.Height),
		"-framerate", info.FrameRate,
	}
	// The colour tags go on the input: the OS encoders write the frames'
	// tags and ignore output options.
	for _, tag := range [][2]string{
		{"-color_primaries", info.ColorPrimaries}, {"-color_trc", info.ColorTransfer},
		{"-colorspace", info.ColorSpace}, {"-color_range", info.ColorRange},
	} {
		if tag[1] != "" && tag[1] != "unknown" {
			args = append(args, tag[0], tag[1])
		}
	}
	args = append(args, "-i", "pipe:0")
	audio := opt.AudioFrom
	if opt.AudioWAV != "" {
		audio = opt.AudioWAV
	}
	if audio != "" {
		args = append(args, "-i", audio)
	}
	args = append(args, "-map", "0:v:0")
	if audio != "" {
		args = append(args, "-map", "1:a:0?")
		if opt.AudioWAV != "" || !audioFits(info.AudioCodec, outputMedia) {
			args = append(args, "-c:a", "aac", "-b:a", "192k")
		} else {
			args = append(args, "-c:a", "copy")
		}
	}
	args = append(args, enc.Args...)
	if info.Width%2 != 0 || info.Height%2 != 0 {
		// 4:2:0 encoders need even sizes; drop the last row or column.
		args = append(args, "-vf", "crop=trunc(iw/2)*2:trunc(ih/2)*2:0:0")
	}
	args = append(args, metadataStripArgs...)
	if ext := strings.ToLower(filepath.Ext(outputMedia)); ext == ".mp4" || ext == ".mov" || ext == ".m4v" {
		args = append(args, "-movflags", "+faststart")
	}
	return append(args, "-y", outputMedia)
}

// mp4Audio are the audio codecs copied into an MP4 or MOV as they are. Opus
// and FLAC are allowed in MP4 but QuickTime, older phones and some upload
// sites reject them, so they are re-encoded.
var mp4Audio = map[string]bool{"aac": true, "mp3": true, "alac": true, "ac3": true, "eac3": true}

// audioFits: audio in codec can be copied into outputMedia's container
// unchanged. Anything unknown is re-encoded to AAC.
func audioFits(codec, outputMedia string) bool {
	switch strings.ToLower(filepath.Ext(outputMedia)) {
	case ".mp4", ".mov", ".m4v":
		return mp4Audio[codec]
	case ".mkv":
		return codec != ""
	}
	return false
}

// Write sends one frame (FrameSize bytes).
func (f *FrameWriter) Write(frame []byte) error {
	_, err := f.w.Write(frame)
	return err
}

// Close ends the input and waits for the file to be finished.
func (f *FrameWriter) Close() error {
	f.w.Close()
	return f.s.wait()
}

// Abort stops the encoder without finishing the file. Closing the input
// instead would make ffmpeg write a valid but truncated video.
func (f *FrameWriter) Abort() {
	_ = f.s.cmd.Process.Kill()
	f.w.Close()
	_ = f.s.wait()
}

// ProxySize is the size of a review copy of a video shaped like info: at
// most maxEdge pixels on its longest edge, even on both sides.
func ProxySize(info VideoInfo, maxEdge int) (w, h int) {
	w, h = info.Width, info.Height
	if long := max(w, h); long > maxEdge {
		w, h = w*maxEdge/long, h*maxEdge/long
	}
	return max(2, w&^1), max(2, h&^1)
}

// MakeProxy writes a small 8-bit copy of mediaPath to outputMP4 for review
// in the app: upright, at most maxEdge pixels on its longest edge, frame for
// frame with DecodeFrames (same constant rate), with the first audio track
// as AAC. The caller removes it when done.
func (c *Client) MakeProxy(ctx context.Context, mediaPath, outputMP4 string, info VideoInfo, maxEdge int) error {
	w, h := ProxySize(info, maxEdge)
	small := VideoInfo{Width: w, Height: h, FrameRate: info.FrameRate, Depth: 8, Codec: "h264"}
	enc, err := c.ChooseEncoder(ctx, small)
	if err != nil {
		return err
	}
	s, err := c.startFFmpeg(ctx, proxyArgs(mediaPath, outputMP4, info, w, h, enc), nil, nil)
	if err != nil {
		return err
	}
	return s.wait()
}

func proxyArgs(mediaPath, outputMP4 string, info VideoInfo, w, h int, enc VideoEncoder) []string {
	args := []string{
		"-i", mediaPath, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn",
		"-fps_mode", "cfr", "-r", info.FrameRate,
		"-vf", fmt.Sprintf("scale=%d:%d:flags=bilinear,format=yuv420p", w, h),
	}
	args = append(args, enc.Args...)
	args = append(args, "-c:a", "aac", "-b:a", "96k", "-ac", "2")
	args = append(args, metadataStripArgs...)
	return append(args, "-movflags", "+faststart", "-y", outputMP4)
}
