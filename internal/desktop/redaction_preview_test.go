package desktop

import (
	"context"
	"errors"
	"image/color"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JoshJancula/noppler/internal/redact"
)

func previewService(t *testing.T) (*Service, string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "photo.png")
	writePhoto(t, src, 120, 100, color.NRGBA{90, 90, 90, 255})
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}}, Events: &fakeEvents{}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	return s, dto.SessionID
}

func withPreview(t *testing.T, fn func(context.Context, *redact.Snapshot, redact.Mask, func(redact.CloakProgress)) (redact.CloakPreview, error)) {
	t.Helper()
	old := previewCloak
	previewCloak = fn
	t.Cleanup(func() { previewCloak = old })
}

var cloakBox = RedactBox{X: 10, Y: 10, Width: 40, Height: 40, Style: "cloak", Level: "light", FaintBlur: true}

func TestPreviewCloak(t *testing.T) {
	s, id := previewService(t)
	var got redact.Mask
	withPreview(t, func(_ context.Context, _ *redact.Snapshot, m redact.Mask, progress func(redact.CloakProgress)) (redact.CloakPreview, error) {
		got = m
		progress(redact.CloakProgress{Face: 1, Faces: 1, Step: 1, Steps: 2})
		return redact.CloakPreview{Before: []byte("b"), After: []byte("a"), Change: []byte("c"), Region: redact.Rect{X: 1, Y: 2, Width: 3, Height: 4}}, nil
	})
	dto, err := s.PreviewCloak(id, cloakBox)
	if err != nil {
		t.Fatal(err)
	}
	if got.Level != redact.CloakLight || !got.FaintBlur || got.Width != 40 {
		t.Fatalf("mask %+v", got)
	}
	if string(dto.Before) != "b" || string(dto.After) != "a" || string(dto.Change) != "c" || dto.ChangeGain != redact.ChangeGain || dto.X != 1 || dto.Height != 4 || dto.Cancelled {
		t.Fatalf("%+v", dto)
	}
	ev := s.deps.Events.(*fakeEvents)
	if len(ev.progress) != 1 || ev.progress[0].Stage != "cloak" || ev.progress[0].Percent != 50 {
		t.Fatalf("progress %+v", ev.progress)
	}
	// The busy flag is released, so a save or another preview can follow.
	if _, err := s.PreviewCloak(id, cloakBox); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewCloakRejects(t *testing.T) {
	s, id := previewService(t)
	withPreview(t, func(context.Context, *redact.Snapshot, redact.Mask, func(redact.CloakProgress)) (redact.CloakPreview, error) {
		t.Fatal("engine ran")
		return redact.CloakPreview{}, nil
	})
	_, err := s.PreviewCloak("stale", cloakBox)
	wantErr(t, err, "error.redact_session", nil)
	_, err = s.PreviewCloak(id, RedactBox{X: 10, Y: 10, Width: 40, Height: 40, Style: "box", Opacity: 1, Blur: 0.1})
	wantErr(t, err, "error.redact_preview_style", nil)
	out := cloakBox
	out.Width = 500
	if _, err := s.PreviewCloak(id, out); err == nil {
		t.Fatal("box outside the photo accepted")
	}
	// Never beside another long operation.
	_, done, err := s.begin()
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	_, err = s.PreviewCloak(id, cloakBox)
	wantErr(t, err, "error.busy", nil)
}

func TestPreviewCloakNoFaceAndCancel(t *testing.T) {
	s, id := previewService(t)
	withPreview(t, func(context.Context, *redact.Snapshot, redact.Mask, func(redact.CloakProgress)) (redact.CloakPreview, error) {
		return redact.CloakPreview{}, &redact.CloakBoxError{Index: 0, Err: redact.ErrNoFace}
	})
	_, err := s.PreviewCloak(id, cloakBox)
	wantErr(t, err, "error.redact_preview_noface", nil)

	withPreview(t, func(ctx context.Context, _ *redact.Snapshot, _ redact.Mask, _ func(redact.CloakProgress)) (redact.CloakPreview, error) {
		s.Cancel()
		<-ctx.Done()
		return redact.CloakPreview{}, errors.New("stopped")
	})
	dto, err := s.PreviewCloak(id, cloakBox)
	if err != nil || !dto.Cancelled || dto.Before != nil {
		t.Fatalf("%+v %v", dto, err)
	}
}

func TestCloakBoxesRunsAllWithAggregateProgressAndPerBoxFailures(t *testing.T) {
	s, id := previewService(t)
	var inflight, peak atomic.Int32
	withPreview(t, func(ctx context.Context, _ *redact.Snapshot, m redact.Mask, progress func(redact.CloakProgress)) (redact.CloakPreview, error) {
		n := inflight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		defer inflight.Add(-1)
		time.Sleep(20 * time.Millisecond)
		if m.X == 70 {
			return redact.CloakPreview{}, &redact.CloakBoxError{Index: 0, Err: redact.ErrNoFace}
		}
		progress(redact.CloakProgress{Face: 1, Faces: 1, Step: 1, Steps: 1})
		return redact.CloakPreview{After: []byte{byte(m.X)}, Region: redact.Rect{X: m.X}}, nil
	})
	boxes := []RedactBox{}
	for _, x := range []int{0, 10, 20, 30, 40, 70} {
		b := cloakBox
		b.X, b.Width, b.Height, b.Variant = x, 25, 25, 2
		boxes = append(boxes, b)
	}
	got, err := s.CloakBoxes(id, boxes)
	if err != nil || got.Cancelled || len(got.Results) != 6 {
		t.Fatalf("%+v %v", got, err)
	}
	for i, r := range got.Results[:5] {
		if r.Reason != "" || r.Preview.X != boxes[i].X || len(r.Preview.After) != 1 {
			t.Fatalf("result %d: %+v", i, r)
		}
	}
	if r := got.Results[5]; r.Reason != "noface" || r.Error == "" || r.Preview.After != nil {
		t.Fatalf("failed box: %+v", r)
	}
	if peak.Load() > cloakWorkers || peak.Load() < 2 {
		t.Fatalf("peak concurrency %d", peak.Load())
	}
	ev := s.deps.Events.(*fakeEvents)
	last := ev.progress[len(ev.progress)-1]
	if last.Stage != "cloak" || last.Percent != 100 || last.Items != 6 {
		t.Fatalf("progress %+v", ev.progress)
	}
}

func TestCloakBoxesPassesVariantAndCancels(t *testing.T) {
	s, id := previewService(t)
	var variant int
	withPreview(t, func(ctx context.Context, _ *redact.Snapshot, m redact.Mask, _ func(redact.CloakProgress)) (redact.CloakPreview, error) {
		variant = m.Variant
		s.Cancel()
		<-ctx.Done()
		return redact.CloakPreview{}, ctx.Err()
	})
	b := cloakBox
	b.Variant = 3
	got, err := s.CloakBoxes(id, []RedactBox{b})
	if err != nil || !got.Cancelled || got.Results != nil || variant != 3 {
		t.Fatalf("%+v %v variant %d", got, err, variant)
	}
	_, err = s.CloakBoxes("stale", nil)
	wantErr(t, err, "error.redact_session", nil)
}
