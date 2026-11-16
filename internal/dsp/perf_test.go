package dsp

import (
	"os"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// TestLongRecordingResources is opt-in (NOPPLER_PERF=1): it processes a long
// stereo recording and reports time and peak heap.
func TestLongRecordingResources(t *testing.T) {
	if os.Getenv("NOPPLER_PERF") == "" {
		t.Skip("set NOPPLER_PERF=1 to run")
	}
	debug.SetGCPercent(10)               // measure live data, not GC slack
	in := speechLike(48000, 600, 0.2, 1) // 10 minutes
	st := PCM{SampleRate: 48000, Channels: 2, Samples: make([]float64, 2*len(in.Samples))}
	for i, v := range in.Samples {
		st.Samples[2*i], st.Samples[2*i+1] = v, v*0.9
	}
	for name, run := range map[string]func() error{
		"strip":        func() error { _, err := Strip(st, StripOptions{}); return err },
		"destroy":      func() error { _, err := Destroy(st, DestroyOptions{}); return err },
		"strip mono":   func() error { _, err := Strip(st, StripOptions{Downmix: true}); return err },
		"destroy mono": func() error { _, err := Destroy(st, DestroyOptions{Downmix: true}); return err },
	} {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		var peak uint64
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			var m runtime.MemStats
			for {
				select {
				case <-stop:
					return
				case <-time.After(25 * time.Millisecond):
					runtime.ReadMemStats(&m)
					peak = max(peak, m.HeapAlloc)
				}
			}
		}()
		start := time.Now()
		if err := run(); err != nil {
			t.Fatal(err)
		}
		close(stop)
		<-done
		runtime.ReadMemStats(&after)
		t.Logf("%s: %s for 10 min stereo 48 kHz; peak heap %.0f MB (input %.0f MB, output %.0f MB); total allocated %.0f MB",
			name, time.Since(start).Round(time.Millisecond), float64(peak)/1e6,
			float64(len(st.Samples)*8)/1e6, float64(len(st.Samples)*8)/1e6,
			float64(after.TotalAlloc-before.TotalAlloc)/1e6)
	}
}
