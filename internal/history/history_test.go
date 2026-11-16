package history

import (
	"path/filepath"
	"testing"
)

func TestStoreAddListClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	s := New(path)
	if err := s.Add(Entry{Input: "/a.wav", Output: "/a_noppler.wav", Action: ActionDoppler, Mode: "strip", Kind: "audio"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Entry{
		Input: "/b.heic", Action: ActionInspect, Kind: "image",
		Items: 17, Location: 1, Device: 7, Time: 7, Other: 2,
	}); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Input != "/b.heic" || list[0].Action != ActionInspect || list[0].Location != 1 || list[1].Kind != "audio" {
		t.Fatalf("%+v", list)
	}
	if list[0].Output != "" {
		t.Fatal("inspect history must not invent an output")
	}
	if err := s.Delete(list[0].ID); err != nil {
		t.Fatal(err)
	}
	list, err = s.List()
	if err != nil || len(list) != 1 || list[0].Input != "/a.wav" {
		t.Fatalf("after delete: %v %+v", err, list)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	list, err = s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %+v", err, list)
	}
}
