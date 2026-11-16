package desktop

import "github.com/JoshJancula/noppler/internal/pipeline"

// mapProgress remaps a local 0–100 percent into the overall window [lo, hi].
func mapProgress(local, lo, hi int) int {
	if hi < lo {
		lo, hi = hi, lo
	}
	if lo < 0 {
		lo = 0
	}
	if hi > 100 {
		hi = 100
	}
	if local < 0 {
		local = 0
	}
	if local > 100 {
		local = 100
	}
	return lo + local*(hi-lo)/100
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
	if i < 0 {
		i = 0
	}
	if i >= n {
		i = n - 1
	}
	width := sp.hi - sp.lo
	return progressSpan{
		lo: sp.lo + i*width/n,
		hi: sp.lo + (i+1)*width/n,
	}
}

// pct remaps a local 0–100 phase window into this span.
func (sp progressSpan) pct(lo, hi int) progressSpan {
	sp = sp.orFull()
	if lo < 0 {
		lo = 0
	}
	if hi > 100 {
		hi = 100
	}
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

func (s *Service) progressCB(sp progressSpan) func(pipeline.Progress) {
	return s.progressCBMsg(sp, "")
}

func (s *Service) progressCBMsg(sp progressSpan, label string) func(pipeline.Progress) {
	return func(p pipeline.Progress) {
		if label != "" {
			p.Message = label
		}
		s.emitMapped(sp, p)
	}
}
