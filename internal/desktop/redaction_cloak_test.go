package desktop

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/redact"
)

func TestCloakLevelsOffered(t *testing.T) {
	levels := cloakLevels()
	if len(levels) == 0 {
		t.Fatal("no levels")
	}
	for _, l := range levels {
		if _, ok := redact.CloakLevels[redact.CloakLevel(l.ID)]; !ok || l.EstimateSeconds <= 0 {
			t.Fatalf("%+v", l)
		}
	}
	if levels[0].ID != "light" {
		t.Fatalf("order: %+v", levels)
	}
}

func TestCloakProgressEvents(t *testing.T) {
	ev := &fakeEvents{}
	s := newTestService(t, Dependencies{Events: ev})
	fn := s.cloakProgress()
	fn(redact.CloakProgress{Face: 1, Faces: 2, Step: 1, Steps: 4})
	fn(redact.CloakProgress{Face: 1, Faces: 2, Step: 1, Steps: 4})
	fn(redact.CloakProgress{Face: 2, Faces: 2, Step: 4, Steps: 4})
	want := []pipeline.Progress{
		{Stage: "cloak", Percent: 12, Item: 1, Items: 2},
		{Stage: "cloak", Percent: 100, Item: 2, Items: 2},
	}
	if len(ev.progress) != len(want) || ev.progress[0] != want[0] || ev.progress[1] != want[1] {
		t.Fatalf("got %+v", ev.progress)
	}
}

func TestExportCloakNoFaceAndCheck(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 120, 100, color.NRGBA{90, 90, 90, 255})
	out := filepath.Join(dir, "out.png")
	calls := &saveCalls{answer: func() string { return out }}
	s := newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	box := RedactBox{X: 10, Y: 10, Width: 60, Height: 60, Style: "cloak", Level: "light"}
	ok, err := s.CheckCloak(dto.SessionID, []RedactBox{box})
	if err != nil || len(ok) != 1 || ok[0] {
		t.Fatalf("check: %v %v", ok, err)
	}
	if _, err := s.CheckCloak("stale", nil); err == nil {
		t.Fatal("stale session must be refused")
	}
	_, err = s.ExportRedaction(dto.SessionID, []RedactBox{{X: 0, Y: 0, Width: 5, Height: 5, Style: "box", Opacity: 1}, box})
	wantErr(t, err, "error.redact_cloak_noface", map[string]string{"n": "2"})
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("a failed export wrote a file")
	}
	bad := box
	bad.Level = "extreme"
	if _, err := s.ExportRedaction(dto.SessionID, []RedactBox{bad}); err == nil {
		t.Fatal("unknown level must be rejected")
	}
}

func TestExportCancelKeepsSession(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.png")
	writePhoto(t, src, 64, 48, color.NRGBA{200, 150, 100, 255})
	out := filepath.Join(dir, "out.png")
	var s *Service
	calls := &saveCalls{answer: func() string { s.Cancel(); return out }}
	s = newTestService(t, Dependencies{Dialogs: fakeDialogs{scrubFiles: []string{src}, savePhoto: calls.fn}})
	dto, err := openFirst(t, s)
	if err != nil {
		t.Fatal(err)
	}
	box := []RedactBox{{X: 0, Y: 0, Width: 8, Height: 8, Style: "box", Opacity: 1}}
	saved, err := s.ExportRedaction(dto.SessionID, box)
	if err != nil || !saved.Cancelled || saved.Path != "" {
		t.Fatalf("got %+v %v", saved, err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("a cancelled save wrote a file")
	}
	calls.answer = func() string { return out }
	if saved, err = s.ExportRedaction(dto.SessionID, box); err != nil || saved.Path == "" {
		t.Fatalf("session must stay open: %+v %v", saved, err)
	}
}
