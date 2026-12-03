package desktop

import "github.com/JoshJancula/noppler/internal/pipeline"

// mapProgress remaps a local 0–100 percent into the overall window [lo, hi].
func mapProgress(local, lo, hi int) int {
	if hi < lo {
		lo, hi = hi, lo
	}
	lo, hi = max(lo, 0), min(hi, 100)
	return lo + min(max(local, 0), 100)*(hi-lo)/100
}

// progressSpan is an overall percent window for one phase of a Run.
type progressSpan struct {
	lo, hi int
}

func (sp progressSpan) valid() bool {
	return sp.hi > sp.lo
}

func (sp progressSpan) orFull() progressSpan {
	if sp.valid() {
		return sp
	}
	return progressSpan{0, 100}
}

func (sp progressSpan) slice(i, n int) progressSpan {
	sp = sp.orFull()
	if n <= 0 {
		return sp
	}
	i = min(max(i, 0), n-1)
	width := sp.hi - sp.lo
	return progressSpan{
		lo: sp.lo + i*width/n,
		hi: sp.lo + (i+1)*width/n,
	}
}

// pct remaps a local 0–100 phase window into this span.
func (sp progressSpan) pct(lo, hi int) progressSpan {
	sp = sp.orFull()
	lo, hi = max(lo, 0), min(hi, 100)
	if hi < lo {
		lo, hi = hi, lo
	}
	width := sp.hi - sp.lo
	return progressSpan{
		lo: sp.lo + lo*width/100,
		hi: sp.lo + hi*width/100,
	}
}

func (s *Service) emitProgress(p pipeline.Progress) {
	if s.deps.Events == nil {
		return
	}
	s.deps.Events.Progress(p)
}

func (s *Service) emitMapped(sp progressSpan, p pipeline.Progress) {
	sp = sp.orFull()
	p.Percent = mapProgress(p.Percent, sp.lo, sp.hi)
	s.emitProgress(p)
}

func (s *Service) progressCBMsg(sp progressSpan, label string) func(pipeline.Progress) {
	return func(p pipeline.Progress) {
		if label != "" {
			p.Message = label
		}
		s.emitMapped(sp, p)
	}
}
