package desktop

import "testing"

func TestMapProgress(t *testing.T) {
	cases := []struct {
		local, lo, hi, want int
	}{
		{0, 0, 100, 0},
		{100, 0, 100, 100},
		{50, 20, 75, 47},
		{0, 20, 75, 20},
		{100, 20, 75, 75},
		{100, 75, 100, 100},
		{0, 70, 80, 70},
		{100, 70, 80, 80},
		{150, 0, 100, 100},
		{-10, 0, 100, 0},
		{50, 80, 20, 50}, // swapped bounds
	}
	for _, c := range cases {
		if got := mapProgress(c.local, c.lo, c.hi); got != c.want {
			t.Fatalf("mapProgress(%d,%d,%d)=%d want %d", c.local, c.lo, c.hi, got, c.want)
		}
	}
}

func TestProgressSpanSlice(t *testing.T) {
	sp := progressSpan{25, 100}
	if got := sp.slice(0, 2); got != (progressSpan{25, 62}) {
		t.Fatalf("file 0: %+v", got)
	}
	if got := sp.slice(1, 2); got != (progressSpan{62, 100}) {
		t.Fatalf("file 1: %+v", got)
	}
	if got := (progressSpan{}).orFull(); got != (progressSpan{0, 100}) {
		t.Fatalf("orFull: %+v", got)
	}
}

func TestProgressSpanPct(t *testing.T) {
	sp := progressSpan{0, 50}
	if got := sp.pct(0, 20); got != (progressSpan{0, 10}) {
		t.Fatalf("pct 0-20: %+v", got)
	}
	if got := sp.pct(20, 75); got != (progressSpan{10, 37}) {
		t.Fatalf("pct 20-75: %+v", got)
	}
	if got := sp.pct(75, 100); got != (progressSpan{37, 50}) {
		t.Fatalf("pct 75-100: %+v", got)
	}
}
