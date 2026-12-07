package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/redact"
)

func TestOpenVideoRedaction(t *testing.T) {
	src := filepath.Join(t.TempDir(), "clip.mov")
	writeFile(t, src, []byte("video"))
	ev := &fakeEvents{}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}}, Events: ev})
	var dir string
	face := redact.TrackBox{X: 100, Y: 100, Width: 50, Height: 50, Score: 0.9, Source: redact.Detected}
	s.openVideo = func(_ context.Context, path, d string, progress func(int)) (videoOpened, error) {
		if path != src {
			t.Errorf("opened %q", path)
		}
		dir = d
		progress(50)
		progress(50)
		progress(100)
		preview := filepath.Join(d, "preview.mp4")
		writeFile(t, preview, []byte("small copy"))
		long := redact.Track{Start: 5}
		for range 60 {
			long.Boxes = append(long.Boxes, face)
		}
		edge := redact.TrackBox{X: -20, Y: -20, Width: 50, Height: 50, Score: 0.9, Source: redact.Detected}
		short := redact.Track{Start: 0, Boxes: []redact.TrackBox{edge, edge}}
		return videoOpened{
			info:    ffmpeg.VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1"},
			tracks:  []redact.Track{short, long},
			frames:  90,
			preview: preview,
		}, nil
	}
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	dto, err := s.OpenVideoRedaction(0)
	if err != nil {
		t.Fatal(err)
	}
	if dto.Frames != 90 || dto.FrameRate != 30 || dto.DurationSec != 3 || dto.PreviewWidth != 1280 || dto.PreviewHeight != 720 {
		t.Errorf("%+v", dto)
	}
	if len(ev.progress) != 2 || ev.progress[0].Stage != "detect" || ev.progress[1].Percent != 100 {
		t.Errorf("progress %+v, want detect 50 then 100", ev.progress)
	}
	if len(dto.Tracks) != 2 || !dto.Tracks[0].Review || dto.Tracks[1].Review {
		t.Fatalf("tracks %+v: the 2-frame track needs review, the 2-second one does not", dto.Tracks)
	}
	long := dto.Tracks[1]
	if long.Start != 5 || len(long.Boxes) != 4*60 || len(long.Sources) != 60 || long.Detections != 60 {
		t.Errorf("long track %+v", long)
	}
	// Padded by 30% on each side, as rendering will.
	if b := long.Boxes[:4]; b[0] != 85 || b[1] != 85 || b[2] != 80 || b[3] != 80 {
		t.Errorf("cover box %v, want 85 85 80 80", b)
	}
	// Clipped at the frame edge.
	if b := dto.Tracks[0].Boxes[4:8]; b[0] != 0 || b[1] != 0 || b[2] != 45 || b[3] != 45 {
		t.Errorf("edge box %v, want 0 0 45 45", b)
	}

	rec := httptest.NewRecorder()
	MediaHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, dto.PreviewURL, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "small copy" {
		t.Errorf("preview served %d %q", rec.Code, rec.Body.String())
	}

	s.CloseVideoRedaction("stale")
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a stale close must not remove the preview")
	}
	s.CloseVideoRedaction(dto.SessionID)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("preview folder left behind: %v", err)
	}
}

func TestOpenVideoRedactionFailures(t *testing.T) {
	src := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, src, []byte("video"))
	photo := filepath.Join(t.TempDir(), "p.png")
	writeFile(t, photo, []byte("png"))
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src, photo}}, Events: &fakeEvents{}})
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	var dirs []string
	s.openVideo = func(_ context.Context, _, d string, _ func(int)) (videoOpened, error) {
		dirs = append(dirs, d)
		return videoOpened{}, ffmpeg.ErrVideoNeedsLocal
	}
	_, err := s.OpenVideoRedaction(0)
	wantErr(t, err, "error.video_needs_local", nil)
	if _, err := s.OpenVideoRedaction(1); err == nil {
		t.Error("a photo must not open as a video")
	}
	s.openVideo = func(ctx context.Context, _, d string, _ func(int)) (videoOpened, error) {
		dirs = append(dirs, d)
		s.Cancel()
		<-ctx.Done()
		return videoOpened{}, errors.New("signal: killed")
	}
	if dto, err := s.OpenVideoRedaction(0); err != nil || !dto.Cancelled {
		t.Errorf("cancelled open: %+v %v", dto, err)
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temp folder %s left behind", d)
		}
	}
}

func TestFrameRate(t *testing.T) {
	for in, want := range map[string]float64{"30/1": 30, "30000/1001": 30000.0 / 1001, "25": 25, "0/0": 30, "": 30} {
		if got := frameRate(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// openFake opens a 90-frame 1920x1080 video with one found face.
func openFake(t *testing.T, d fakeDialogs) (*Service, VideoRedactionDTO, string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "clip.mov")
	writeFile(t, src, []byte("video"))
	d.scrubFiles = []string{src}
	s := newTestService(t, Dependencies{Dialogs: d, Events: &fakeEvents{}})
	s.openVideo = func(_ context.Context, _, dir string, _ func(int)) (videoOpened, error) {
		preview := filepath.Join(dir, "preview.mp4")
		writeFile(t, preview, []byte("p"))
		tk := redact.Track{Start: 10, Boxes: make([]redact.TrackBox, 30)}
		return videoOpened{info: ffmpeg.VideoInfo{Width: 1920, Height: 1080, FrameRate: "30/1"}, tracks: []redact.Track{tk}, frames: 90, preview: preview}, nil
	}
	if _, err := s.SelectFiles(); err != nil {
		t.Fatal(err)
	}
	dto, err := s.OpenVideoRedaction(0)
	if err != nil {
		t.Fatal(err)
	}
	return s, dto, src
}

func TestSaveVideoRedaction(t *testing.T) {
	var asked string
	out := filepath.Join(t.TempDir(), "chosen")
	s, dto, src := openFake(t, fakeDialogs{saveVideo: func(def string) string { asked = def; return out }})
	var got []redact.FaceCover
	var dest string
	s.renderVideo = func(_ context.Context, v *videoRedaction, covers []redact.FaceCover, d string, progress func(int)) (string, error) {
		got, dest = covers, d
		progress(50)
		progress(100)
		return d, nil
	}
	faces := []VideoFaceDTO{
		{Track: 0, Start: 5, End: 60, Style: "blur"},
		{Track: -1, Start: 70, End: 89, Style: "box", Keys: []VideoKeyDTO{{Frame: 80, X: 10, Y: 10, Width: 50, Height: 50}, {Frame: 70, X: 0, Y: 0, Width: 40, Height: 40}}},
	}
	saved, err := s.SaveVideoRedaction(dto.SessionID, faces)
	if err != nil {
		t.Fatal(err)
	}
	if asked != strings.TrimSuffix(src, ".mov")+"_redacted.mp4" {
		t.Errorf("suggested %q", asked)
	}
	if saved.Path != out+".mp4" || dest != out+".mp4" {
		t.Errorf("saved %q to %q, want %s.mp4", saved.Path, dest, out)
	}
	writeFile(t, saved.Path, []byte("saved video"))
	rec := httptest.NewRecorder()
	MediaHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, saved.PreviewURL, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "saved video" {
		t.Errorf("saved copy served %d %q", rec.Code, rec.Body.String())
	}
	if len(got) != 2 || got[0].Track == nil || got[0].Style != redact.StyleBlur || got[0].Start != 5 {
		t.Fatalf("covers %+v", got)
	}
	if got[1].Track != nil || got[1].Keys[0].Frame != 70 || got[1].Keys[1].Box.X != 10 {
		t.Errorf("added face keys not sorted: %+v", got[1].Keys)
	}
	if h, _ := s.ListHistory(); len(h) != 1 || h[0].Kind != "video" {
		t.Errorf("history %+v", h)
	}
}

func TestSaveVideoRedactionRefuses(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.mp4")
	s, dto, _ := openFake(t, fakeDialogs{saveVideo: func(string) string { return out }})
	rendered := 0
	s.renderVideo = func(context.Context, *videoRedaction, []redact.FaceCover, string, func(int)) (string, error) {
		rendered++
		return out, nil
	}
	for name, faces := range map[string][]VideoFaceDTO{
		"past the end":     {{Track: 0, Start: 0, End: 90, Style: "box"}},
		"backwards":        {{Track: 0, Start: 20, End: 10, Style: "box"}},
		"unknown track":    {{Track: 3, Start: 0, End: 10, Style: "box"}},
		"cloak":            {{Track: 0, Start: 0, End: 10, Style: "cloak"}},
		"added, no boxes":  {{Track: -1, Start: 0, End: 10, Style: "box"}},
		"box off the edge": {{Track: -1, Start: 0, End: 10, Style: "box", Keys: []VideoKeyDTO{{Frame: 0, X: 1900, Y: 0, Width: 50, Height: 50}}}},
	} {
		if _, err := s.SaveVideoRedaction(dto.SessionID, faces); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	_, err := s.SaveVideoRedaction(dto.SessionID, nil)
	wantErr(t, err, "video.save_need_face", nil)
	if _, err := s.SaveVideoRedaction("stale", []VideoFaceDTO{{Track: 0, Start: 0, End: 10, Style: "box"}}); err == nil {
		t.Error("stale session saved")
	}
	if rendered != 0 {
		t.Errorf("rendered %d times", rendered)
	}

	mov := filepath.Join(t.TempDir(), "x.mov")
	s2, dto2, _ := openFake(t, fakeDialogs{saveVideo: func(string) string { return mov }})
	_, err = s2.SaveVideoRedaction(dto2.SessionID, []VideoFaceDTO{{Track: 0, Start: 0, End: 10, Style: "box"}})
	wantErr(t, err, "error.redact_extension", map[string]string{"ext": ".mp4"})

	s3, dto3, _ := openFake(t, fakeDialogs{saveVideo: func(string) string { return out }})
	s3.renderVideo = func(ctx context.Context, _ *videoRedaction, _ []redact.FaceCover, _ string, _ func(int)) (string, error) {
		s3.Cancel()
		<-ctx.Done()
		return "", errors.New("signal: killed")
	}
	if saved, err := s3.SaveVideoRedaction(dto3.SessionID, []VideoFaceDTO{{Track: 0, Start: 0, End: 10, Style: "box"}}); err != nil || !saved.Cancelled {
		t.Errorf("cancelled save: %+v %v", saved, err)
	}
	s3.renderVideo = func(context.Context, *videoRedaction, []redact.FaceCover, string, func(int)) (string, error) {
		return "", fmt.Errorf("choose: %w", ffmpeg.ErrNoVideoEncoder)
	}
	_, err = s3.SaveVideoRedaction(dto3.SessionID, []VideoFaceDTO{{Track: 0, Start: 0, End: 10, Style: "box"}})
	wantErr(t, err, "error.video_no_encoder", nil)
}

func TestCheckVideoSaved(t *testing.T) {
	out := filepath.Join(t.TempDir(), "chosen.mp4")
	s, dto, _ := openFake(t, fakeDialogs{saveVideo: func(string) string { return out }})
	s.renderVideo = func(_ context.Context, _ *videoRedaction, _ []redact.FaceCover, d string, _ func(int)) (string, error) {
		return d, nil
	}
	if _, err := s.CheckVideoSaved(out); err == nil {
		t.Error("checked a file this session did not save")
	}
	saved, err := s.SaveVideoRedaction(dto.SessionID, []VideoFaceDTO{{Track: 0, Start: 0, End: 10, Style: "blur"}})
	if err != nil {
		t.Fatal(err)
	}
	var gotCovers []redact.FaceCover
	s.recogniseVideo = func(_ context.Context, _ *videoRedaction, path string, covers []redact.FaceCover, progress func(int)) (redact.VideoCheck, error) {
		gotCovers = covers
		progress(40)
		return redact.VideoCheck{
			Covers:  []redact.CoverCheck{{Frames: 5, Found: 2, Matches: 1, Similarity: 0.4}},
			Visible: []redact.VisibleFace{{Start: 3, End: 9, Frame: 5, Box: redact.TrackBox{X: 1, Y: 2, Width: 30, Height: 40}, Likely: true}},
		}, nil
	}
	res, err := s.CheckVideoSaved(saved.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotCovers) != 1 || gotCovers[0].Style != redact.StyleBlur {
		t.Errorf("checked with covers %+v, want the ones saved", gotCovers)
	}
	if len(res.Faces) != 1 || res.Faces[0].Matches != 1 || res.Faces[0].Similarity < 0.39 {
		t.Errorf("faces %+v", res.Faces)
	}
	if len(res.Visible) != 1 || res.Visible[0].Width != 30 || !res.Visible[0].Likely {
		t.Errorf("visible %+v", res.Visible)
	}
	if res.Threshold != redact.SFaceMatch || res.Samples != redact.VideoCheckSamples || res.Recognizer == "" {
		t.Errorf("check facts %+v", res)
	}

	s.recogniseVideo = func(ctx context.Context, _ *videoRedaction, _ string, _ []redact.FaceCover, _ func(int)) (redact.VideoCheck, error) {
		return redact.VideoCheck{}, context.Canceled
	}
	if res, err := s.CheckVideoSaved(saved.Path); err != nil || !res.Cancelled {
		t.Errorf("cancelled check: %+v %v", res, err)
	}
}
