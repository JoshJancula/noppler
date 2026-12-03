package i18n

import "testing"

func TestT(t *testing.T) {
	if got := T("en", "app.name", nil); got != "Noppler" {
		t.Fatalf("%q", got)
	}
	if got := T("en", "process.done", map[string]string{"path": "/x"}); got != "Wrote /x" {
		t.Fatalf("%q", got)
	}
}
