package ffmpeg

import "testing"

func TestAudioEncodeArgs(t *testing.T) {
	cases := map[string]string{
		"out.wav":  "pcm_s16le",
		"out.mp3":  "libmp3lame",
		"out.flac": "flac",
		"out.m4a":  "aac",
		"out.ogg":  "libvorbis",
	}
	for path, want := range cases {
		args := audioEncodeArgs(path)
		found := false
		for i, a := range args {
			if a == "-c:a" && i+1 < len(args) && args[i+1] == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: %#v", path, args)
		}
	}
}
