package dsp

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// workerCount is how many goroutines parallelFor uses.
func workerCount() int { return max(1, runtime.GOMAXPROCS(0)) }

// parallelFor calls fn(w, i) for every i in [0, n), spread over
// workerCount() goroutines; w (0 <= w < workerCount()) names the goroutine,
// for per-worker scratch. Results must go to slots indexed by i, so the
// outcome does not depend on scheduling.
func parallelFor(n int, fn func(w, i int)) {
	nw := min(workerCount(), n)
	if nw <= 1 {
		for i := range n {
			fn(0, i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := range nw {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(w, i)
			}
		}()
	}
	wg.Wait()
}
