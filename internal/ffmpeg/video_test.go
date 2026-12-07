package ffmpeg

import (
	"slices"
	"strings"
	"testing"
)

func TestParseVideoProbe(t *testing.T) {
	raw := []byte(`{"format":{"duration":"5.02"},"streams":[
	 {"codec_type":"video","codec_name":"mjpeg","width":100,"height":100,"avg_frame_rate":"0/0","disposition":{"attached_pic":1}},
	 {"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"pix_fmt":"yuv420p10le",
	  "r_frame_rate":"30/1","avg_frame_rate":"30/1","nb_frames":"150","bit_rate":"9000000",
	  "color_transfer":"arib-std-b67","color_primaries":"bt2020","color_space":"bt2020nc","color_range":"tv",
	  "side_data_list":[{"side_data_type":"Display Matrix","rotation":-90}],"disposition":{"attached_pic":0}},
	 {"codec_type":"audio","codec_name":"aac"}]}`)
	v, err := parseVideoProbe(raw)
	if err != nil {
		t.Fatal(err)
	}
	if v.Width != 1080 || v.Height != 1920 || v.Rotation != -90 {
		t.Errorf("size %dx%d rotation %d, want upright 1080x1920", v.Width, v.Height, v.Rotation)
	}
	if v.Codec != "hevc" || v.Depth != 10 || !v.HDR || v.VFR || !v.HasAudio || v.AudioCodec != "aac" || v.Frames != 150 || v.BitRate != 9000000 || v.DurationSec != 5.02 {
		t.Errorf("parsed %+v", v)
	}
	if got, want := v.FrameSize(), (1080*1920+2*540*960)*2; got != want {
		t.Errorf("frame size %d, want %d", got, want)
	}
	odd := VideoInfo{Width: 641, Height: 361, Depth: 8}
	if got, want := odd.FrameSize(), 641*361+2*321*181; got != want {
		t.Errorf("odd frame size %d, want %d", got, want)
	}

	vfr, err := parseVideoProbe([]byte(`{"format":{},"streams":[{"codec_type":"video","codec_name":"h264","width":640,"height":480,"pix_fmt":"yuv420p","r_frame_rate":"60/1","avg_frame_rate":"29.4"}]}`))
	if err != nil || !vfr.VFR || vfr.FrameRate != "29.4" || vfr.Depth != 8 || vfr.HDR {
		t.Errorf("vfr: %+v %v", vfr, err)
	}
	if _, err := parseVideoProbe([]byte(`{"format":{},"streams":[{"codec_type":"audio"}]}`)); err == nil {
		t.Error("an audio-only file must be refused")
	}
}

func TestEncoderCandidates(t *testing.T) {
	list := func(names ...string) string {
		s := " V..... = Video\n ------\n"
		for _, n := range names {
			s += " V....D " + n + "  description\n"
		}
		return s
	}
	names := func(encs []VideoEncoder) []string {
		var out []string
		for _, e := range encs {
			out = append(out, e.Name)
		}
		return out
	}
	all := list("h264_videotoolbox", "hevc_videotoolbox", "libsvtav1")
	sdr := VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1", Depth: 8, Codec: "h264", BitRate: 8_000_000}
	sdrHEVC := VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1", Depth: 8, Codec: "hevc", BitRate: 8_000_000}
	hdr := VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1", Depth: 10, HDR: true, Codec: "hevc"}
	for _, tc := range []struct {
		name string
		list string
		info VideoInfo
		want []string
	}{
		{"sdr h264", all, sdr, []string{"h264_videotoolbox", "libsvtav1"}},
		{"sdr hevc falls back to h264", all, sdrHEVC, []string{"hevc_videotoolbox", "h264_videotoolbox", "libsvtav1"}},
		{"hdr never h264", all, hdr, []string{"hevc_videotoolbox", "libsvtav1"}},
		{"windows", list("h264_mf", "hevc_mf", "libsvtav1"), sdr, []string{"h264_mf", "libsvtav1"}},
		{"linux", list("libsvtav1"), hdr, []string{"libsvtav1"}},
		{"none", list("mpeg4"), sdr, nil},
		{"own ffmpeg with x264", list("libx264", "libsvtav1"), sdr, []string{"libx264", "libsvtav1"}},
		{"x264 is 8-bit only", list("libx264", "libsvtav1"), hdr, []string{"libsvtav1"}},
	} {
		if got := names(encoderCandidates(tc.list, tc.info)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	has := func(encs []VideoEncoder, name string, args ...string) {
		t.Helper()
		for _, e := range encs {
			if e.Name != name {
				continue
			}
			for _, a := range args {
				if !slices.Contains(e.Args, a) {
					t.Errorf("%s args %v lack %q", name, e.Args, a)
				}
			}
			return
		}
		t.Errorf("no %s", name)
	}
	has(encoderCandidates(all, sdr), "h264_videotoolbox", "-b:v", "8000000", "-allow_sw", "0", "nv12")
	has(encoderCandidates(all, hdr), "hevc_videotoolbox", "main10", "p010le", "hvc1")
	has(encoderCandidates(all, hdr), "libsvtav1", "yuv420p10le")
	// No source bitrate: estimated from size and rate.
	has(encoderCandidates(all, VideoInfo{Width: 1000, Height: 1000, FrameRate: "30/1", Depth: 8}), "h264_videotoolbox", "3000000")
}

func TestVideoArgs(t *testing.T) {
	info := VideoInfo{Width: 641, Height: 361, FrameRate: "30000/1001", Depth: 10, AudioCodec: "aac",
		ColorPrimaries: "bt2020", ColorTransfer: "arib-std-b67", ColorSpace: "bt2020nc", ColorRange: "unknown"}
	dec := decodeArgs("in.mov", info)
	for _, want := range [][]string{{"-fps_mode", "cfr"}, {"-r", "30000/1001"}, {"-pix_fmt", "yuv420p10le"}, {"-map", "0:v:0"}} {
		if !containsSeq(dec, want) {
			t.Errorf("decode args %v lack %v", dec, want)
		}
	}
	enc := VideoEncoder{Name: "x", Args: []string{"-c:v", "x"}}
	args := encodeArgs("out.mp4", info, enc, EncodeOptions{AudioFrom: "in.mov"})
	pipe := slices.Index(args, "pipe:0")
	for _, want := range [][]string{{"-color_trc", "arib-std-b67"}, {"-color_primaries", "bt2020"}} {
		if i := indexSeq(args, want); i < 0 || i > pipe {
			t.Errorf("colour tag %v must come before the frame input: %v", want, args)
		}
	}
	if slices.Contains(args, "-color_range") {
		t.Errorf("an unknown range must not be tagged: %v", args)
	}
	for _, want := range [][]string{{"-map", "1:a:0?"}, {"-c:a", "copy"}, {"-map_metadata", "-1"}, {"-movflags", "+faststart"}, {"-y", "out.mp4"}} {
		if !containsSeq(args, want) {
			t.Errorf("encode args %v lack %v", args, want)
		}
	}
	if !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "crop=") }) {
		t.Errorf("odd size not cropped: %v", args)
	}
	if indexSeq(args, []string{"-i", "in.mov"}) > indexSeq(args, []string{"-map", "0:v:0"}) {
		t.Errorf("inputs must come before -map: %v", args)
	}
	wav := encodeArgs("out.mkv", VideoInfo{Width: 640, Height: 360, FrameRate: "30/1", Depth: 8}, enc, EncodeOptions{AudioFrom: "in.mov", AudioWAV: "a.wav"})
	if !containsSeq(wav, []string{"-i", "a.wav"}) || !containsSeq(wav, []string{"-c:a", "aac"}) || slices.Contains(wav, "in.mov") || slices.Contains(wav, "-movflags") {
		t.Errorf("processed audio args %v", wav)
	}
	for codec, want := range map[string]string{"aac": "copy", "mp3": "copy", "opus": "aac", "flac": "aac", "pcm_s16le": "aac", "vorbis": "aac", "": "aac"} {
		got := encodeArgs("out.mp4", VideoInfo{Width: 640, Height: 360, FrameRate: "30/1", Depth: 8, AudioCodec: codec}, enc, EncodeOptions{AudioFrom: "in.mov"})
		if !containsSeq(got, []string{"-c:a", want}) {
			t.Errorf("%q audio into MP4: want -c:a %s in %v", codec, want, got)
		}
	}
	if none := encodeArgs("out.mp4", VideoInfo{Width: 640, Height: 360, FrameRate: "30/1", Depth: 8}, enc, EncodeOptions{}); slices.Contains(none, "-c:a") {
		t.Errorf("no audio args %v", none)
	}
}

func indexSeq(s, seq []string) int {
	for i := 0; i+len(seq) <= len(s); i++ {
		if slices.Equal(s[i:i+len(seq)], seq) {
			return i
		}
	}
	return -1
}

func containsSeq(s, seq []string) bool { return indexSeq(s, seq) >= 0 }

func TestProxy(t *testing.T) {
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{1920, 1080, 1280, 720},
		{1080, 1920, 720, 1280},
		{641, 361, 640, 360},
		{3840, 2160, 1280, 720},
	} {
		if w, h := ProxySize(VideoInfo{Width: tc.w, Height: tc.h}, 1280); w != tc.wantW || h != tc.wantH {
			t.Errorf("%dx%d: %dx%d, want %dx%d", tc.w, tc.h, w, h, tc.wantW, tc.wantH)
		}
	}
	args := proxyArgs("in.mov", "p.mp4", VideoInfo{FrameRate: "30000/1001"}, 1280, 720, VideoEncoder{Args: []string{"-c:v", "x"}})
	for _, want := range [][]string{{"-r", "30000/1001"}, {"-fps_mode", "cfr"}, {"-map", "0:a:0?"}, {"-c:v", "x"}, {"-y", "p.mp4"}} {
		if !containsSeq(args, want) {
			t.Errorf("proxy args %v lack %v", args, want)
		}
	}
}
