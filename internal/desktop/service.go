// Package desktop exposes the Wails-bound Service adapter. Each exported
// Service method is a call the Angular UI can make. Paths come only from
// native dialogs, and progress goes back to the UI through Events.
package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/i18n"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/places"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// Dialogs are native host dialogs. Paths must not be invented by JavaScript.
// lang is the UI language for titles and filter names.
type Dialogs interface {
	OpenScrubFiles(ctx context.Context, lang string) ([]string, error)
	SaveMedia(ctx context.Context, lang, defaultName string) (string, error)
	SaveLogs(ctx context.Context, lang, defaultName string) (string, error)
	// SavePhoto picks where a redacted photo goes. defaultPath is the
	// suggested folder and name; format ("jpeg" or "png") sets the filter.
	SavePhoto(ctx context.Context, lang, defaultPath, format string) (string, error)
	// OpenPhoto picks one photo to read; "" when the dialog is dismissed.
	OpenPhoto(ctx context.Context, lang string) (string, error)
	// SaveVideo picks where a redacted video goes. defaultPath is the
	// suggested folder and name.
	SaveVideo(ctx context.Context, lang, defaultPath string) (string, error)
}

// Events emits progress and diagnostics updates to the UI.
type Events interface {
	Progress(pipeline.Progress)
	// LogsUpdated pushes a fresh log-tail snapshot to the settings view.
	LogsUpdated(tail string)
}

// Dependencies are trusted host wiring.
type Dependencies struct {
	Context  func() context.Context
	Dialogs  Dialogs
	Events   Events
	Version  string
	Getenv   func(string) string
	OpenPath func(string) error
	// OpenURL opens an https URL in the system browser.
	OpenURL func(string) error
	History *history.Store
}

type fileItem struct {
	input  string
	output string
}

// FileItemDTO is one selected input and its optional output override.
type FileItemDTO struct {
	Input  string
	Output string
}

// Service is bound to the Angular bridge.
type Service struct {
	deps Dependencies
	hist *history.Store

	mu     sync.Mutex
	files  []fileItem
	cancel context.CancelFunc
	busy   bool
	media  mediaTokens
	lang   atomic.Pointer[string]
	// redaction is the one open photo, or nil.
	redaction *redaction
	// video is the one open video for redaction, or nil.
	video *videoRedaction
	// openVideo finds faces in a video; nil uses openVideo.
	openVideo videoOpener
	// renderVideo writes a redacted video; nil uses renderVideo.
	renderVideo    videoRenderer
	recogniseVideo videoChecker
	// addresses looks up street addresses online; nil until first used.
	addresses addressLooker
	// savedRedactions are the copies this session wrote, by path, so the
	// recognition check can be asked for only those.
	savedRedactions map[string]savedRedaction

	// analyze runs one file's analysis; nil uses pipeline.Analyze.
	analyze func(context.Context, pipeline.AnalyzeOptions) (pipeline.AnalyzeResult, error)
	// process runs anti-doppler on one file; nil uses pipeline.Process.
	process func(context.Context, pipeline.Options) (pipeline.Result, error)
}

// New constructs a Service.
func New(deps Dependencies) *Service {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.OpenPath == nil {
		deps.OpenPath = openPath
	}
	if deps.OpenURL == nil {
		deps.OpenURL = openPath
	}
	hist := deps.History
	if hist == nil {
		hist = history.New(history.DefaultPath(paths.StateDir(deps.Getenv, "")))
	}
	return &Service{deps: deps, hist: hist}
}

func (s *Service) ctx() context.Context {
	if s.deps.Context != nil {
		return s.deps.Context()
	}
	return context.Background()
}

// SetLocale sets the UI language used for native dialogs and error messages.
func (s *Service) SetLocale(lang string) {
	s.lang.Store(&lang)
}

func (s *Service) locale() string {
	if p := s.lang.Load(); p != nil {
		return *p
	}
	return "en"
}

// errorf returns a user-facing error in the UI language.
func (s *Service) errorf(key string) error {
	return errors.New(i18n.T(s.locale(), key, nil))
}

// GetVersion returns the stamped build version.
func (s *Service) GetVersion() string {
	return cmp.Or(s.deps.Version, "dev")
}

// Platform returns GOOS/GOARCH for error relay.
func (s *Service) Platform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

func fileDTOs(items []fileItem) []FileItemDTO {
	out := make([]FileItemDTO, len(items))
	for i, it := range items {
		out[i] = FileItemDTO{Input: it.input, Output: it.output}
	}
	return out
}

// SelectFiles opens a native multi-file picker (photos + media) and remembers paths.
func (s *Service) SelectFiles() ([]FileItemDTO, error) {
	if s.deps.Dialogs == nil {
		return nil, s.errorf("error.dialogs")
	}
	files, err := s.deps.Dialogs.OpenScrubFiles(s.ctx(), s.locale())
	if err != nil || len(files) == 0 {
		return nil, err
	}
	items := make([]fileItem, 0, len(files))
	for _, f := range files {
		items = append(items, fileItem{input: f})
	}
	s.mu.Lock()
	s.files = items
	s.mu.Unlock()
	return fileDTOs(items), nil
}

// AddFiles opens a multi-file picker and appends new paths to the selection.
func (s *Service) AddFiles() ([]FileItemDTO, error) {
	if s.deps.Dialogs == nil {
		return nil, s.errorf("error.dialogs")
	}
	files, err := s.deps.Dialogs.OpenScrubFiles(s.ctx(), s.locale())
	if err != nil || len(files) == 0 {
		s.mu.Lock()
		cur := fileDTOs(s.files)
		s.mu.Unlock()
		return cur, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{}, len(s.files))
	for _, it := range s.files {
		seen[it.input] = struct{}{}
	}
	for _, f := range files {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		s.files = append(s.files, fileItem{input: f})
	}
	return fileDTOs(s.files), nil
}

// ClearFiles forgets the remembered selection and outputs.
func (s *Service) ClearFiles() {
	s.mu.Lock()
	s.files = nil
	s.mu.Unlock()
}

// RemoveFile drops one remembered selection by index.
func (s *Service) RemoveFile(index int) ([]FileItemDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.files) {
		return fileDTOs(s.files), fmt.Errorf("file index out of range")
	}
	s.files = append(s.files[:index], s.files[index+1:]...)
	return fileDTOs(s.files), nil
}

// SelectFileOutput opens a save dialog for one remembered file's output.
// When preferDoppler is true the default name uses _noppler; otherwise _clean.
func (s *Service) SelectFileOutput(index int, preferDoppler bool) (string, error) {
	if s.deps.Dialogs == nil {
		return "", s.errorf("error.dialogs")
	}
	s.mu.Lock()
	if index < 0 || index >= len(s.files) {
		s.mu.Unlock()
		return "", fmt.Errorf("file index out of range")
	}
	in := s.files[index].input
	s.mu.Unlock()
	suffix := "_clean"
	if preferDoppler {
		suffix = "_noppler"
	}
	def := paths.WithSuffix(filepath.Base(cmp.Or(in, "output.mp4")), suffix)
	path, err := s.deps.Dialogs.SaveMedia(s.ctx(), s.locale(), def)
	if err != nil || path == "" {
		return path, err
	}
	s.mu.Lock()
	if index >= 0 && index < len(s.files) {
		s.files[index].output = path
	}
	s.mu.Unlock()
	return path, nil
}

// ClearFileOutput clears a per-file output override so the sibling default is used.
func (s *Service) ClearFileOutput(index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.files) {
		return fmt.Errorf("file index out of range")
	}
	s.files[index].output = ""
	return nil
}

// RunRequest configures a combined desktop run.
type RunRequest struct {
	Inspect bool
	Scrub   bool
	Doppler bool
	// Analyze reports the audio location cues in each video or audio file
	// and changes nothing. It combines with Inspect (both only read), not
	// with the actions that write files.
	Analyze         bool
	Mode            string
	Strategy        string
	KeepOrientation bool
	// Mono averages channels before anti-doppler so stereo time and level
	// differences cannot be read as a bearing.
	Mono bool
	// Strength is the destroy strength in (0, 1]; 0 uses the default.
	Strength float64
	// Decoy adds false passes (both modes).
	Decoy bool
	// ReplaceOriginal overwrites inputs after a temp-file write. Ignored for
	// inspect-only runs. When ReplaceFiles matches the file count, it overrides
	// this flag per index.
	ReplaceOriginal bool
	ReplaceFiles    []bool
}

func replaceFor(req RunRequest, index int) bool {
	if index >= 0 && index < len(req.ReplaceFiles) {
		return req.ReplaceFiles[index]
	}
	return req.ReplaceOriginal
}

// RunResultDTO is returned after Run.
type RunResultDTO struct {
	Output       string
	ScrubResults []ScrubResultDTO
	DidDoppler   bool
	DidScrub     bool
	InspectOnly  bool
	// AnalyzeResults is set for an analyze run, one per file.
	AnalyzeResults []AnalyzeResultDTO
	// Comparisons is set for an anti-doppler run on media: the audio cues
	// of each file before and after processing.
	Comparisons []AnalyzeCompareDTO
}

// Run orchestrates inspect/scrub/anti-doppler from the remembered file list.
func (s *Service) Run(req RunRequest) (RunResultDTO, error) {
	s.mu.Lock()
	items := append([]fileItem(nil), s.files...)
	s.mu.Unlock()
	return s.runItems(req, items)
}

// begin marks the service busy and returns a cancellable context and the
// function that ends the run.
func (s *Service) begin() (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil, nil, s.errorf("error.busy")
	}
	s.busy = true
	ctx, cancel := context.WithCancel(s.ctx())
	s.cancel = cancel
	return ctx, func() {
		s.mu.Lock()
		s.busy = false
		s.cancel = nil
		s.mu.Unlock()
		cancel()
	}, nil
}

func (s *Service) runItems(req RunRequest, items []fileItem) (RunResultDTO, error) {
	ctx, done, err := s.begin()
	if err != nil {
		return RunResultDTO{}, err
	}
	defer done()

	if key := validateRun(req, items); key != "" {
		return RunResultDTO{}, s.errorf(key)
	}
	if req.Analyze {
		var dto RunResultDTO
		analyzeSpan := progressSpan{0, 100}
		if req.Inspect {
			results, err := s.scrubFiles(ctx, items, true, !req.KeepOrientation, req, progressSpan{0, 25})
			dto.ScrubResults, dto.InspectOnly = results, true
			if err != nil {
				return dto, err
			}
			s.recordScrubHistory(results, history.ActionInspect)
			analyzeSpan = progressSpan{25, 100}
		}
		var media []fileItem
		for _, it := range items {
			if isMediaPath(it.input) {
				media = append(media, it)
			}
		}
		results, err := s.analyzeFiles(ctx, media, true, analyzeSpan, "")
		dto.AnalyzeResults = results
		return dto, err
	}

	dto := RunResultDTO{
		DidDoppler:  req.Doppler,
		DidScrub:    req.Scrub,
		InspectOnly: req.Inspect,
	}
	dropOrientation := !req.KeepOrientation

	switch {
	case req.Inspect || (req.Scrub && !req.Doppler):
		results, err := s.scrubFiles(ctx, items, req.Inspect, dropOrientation, req, progressSpan{0, 100})
		dto.ScrubResults = results
		if err != nil {
			return dto, err
		}
		if !req.Inspect && len(results) == 1 {
			dto.Output = results[0].Output
		}
		action := history.ActionScrub
		if req.Inspect {
			action = history.ActionInspect
		}
		s.recordScrubHistory(results, action)
		return dto, nil

	case req.Doppler && !req.Scrub:
		return s.runDopplerBatch(ctx, items, req, dto, false, dropOrientation)

	default: // scrub + doppler
		return s.runDopplerBatch(ctx, items, req, dto, true, dropOrientation)
	}
}

// runDopplerBatch processes each media file in turn: analyze → process
// (→ scrub) → re-analyze. Progress is remapped across files so the UI meter
// stays a single 0–100 journey with "i of n" labels.
func (s *Service) runDopplerBatch(ctx context.Context, items []fileItem, req RunRequest, dto RunResultDTO, withScrub, dropOrientation bool) (RunResultDTO, error) {
	n := len(items)
	overall := progressSpan{0, 100}
	var firstErr error
	keep := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return dto, err
		}
		fileSpan := overall.slice(i, n)
		label := fmt.Sprintf("%d/%d %s", i+1, n, filepath.Base(it.input))
		s.emitMapped(fileSpan, pipeline.Progress{Stage: "validate", Percent: 0, Message: label})

		fileReq := req
		fileReq.ReplaceOriginal = replaceFor(req, i)
		out := it.output
		if fileReq.ReplaceOriginal {
			out = it.input
		}
		// Analyze before, process (and scrub), analyze after.
		spans := [3]progressSpan{fileSpan.pct(0, 20), fileSpan.pct(20, 75), fileSpan.pct(75, 100)}
		if withScrub {
			spans = [3]progressSpan{fileSpan.pct(0, 15), fileSpan.pct(15, 70), fileSpan.pct(80, 100)}
		}

		before, err := s.analyzeBefore(ctx, it.input, spans[0], label)
		if err != nil {
			keep(err)
			continue
		}
		var path string
		if withScrub {
			var scrubDTO ScrubResultDTO
			path, scrubDTO, err = s.processThenScrub(ctx, it.input, out, fileReq, dropOrientation, spans[1], fileSpan.pct(70, 80), label)
			if scrubDTO.Input != "" || scrubDTO.Error != "" {
				dto.ScrubResults = append(dto.ScrubResults, scrubDTO)
			}
		} else {
			path, err = s.processOne(ctx, it.input, out, fileReq, spans[1], label)
		}
		if err != nil {
			if ctx.Err() != nil {
				return dto, ctx.Err()
			}
			keep(err)
			continue
		}
		comps, err := s.analyzeAfter(ctx, it.input, path, before, spans[2], label)
		if err != nil {
			keep(err)
			continue
		}
		dto.Comparisons = append(dto.Comparisons, comps...)
	}

	if len(dto.Comparisons) == 1 {
		dto.Output = dto.Comparisons[0].Output
	} else if len(dto.ScrubResults) == 1 && dto.ScrubResults[0].Output != "" {
		dto.Output = dto.ScrubResults[0].Output
	}
	s.emitMapped(overall, pipeline.Progress{Stage: "done", Percent: 100})
	return dto, firstErr
}

// validateRun returns the i18n key of the first problem with req, or "".
func validateRun(req RunRequest, items []fileItem) string {
	if len(items) == 0 {
		return "error.choose_files"
	}
	if req.Analyze {
		if req.Scrub || req.Doppler {
			return "error.analyze_combine"
		}
		if slices.ContainsFunc(items, func(it fileItem) bool { return isMediaPath(it.input) }) {
			return ""
		}
		return "error.analyze_media"
	}
	if !req.Inspect && !req.Scrub && !req.Doppler {
		return "error.no_action"
	}
	if req.Inspect && req.Scrub {
		return "error.check_scrub"
	}
	if req.Inspect && req.Doppler {
		return "error.check_doppler"
	}
	if req.Doppler {
		if req.Strength < 0 || req.Strength > 1 {
			return "error.strength"
		}
		if slices.ContainsFunc(items, func(it fileItem) bool { return !isMediaPath(it.input) }) {
			return "error.doppler_media"
		}
	}
	return ""
}

func parseProcessMode(mode, strategy string) (pipeline.Mode, dsp.DestroyStrategy, error) {
	switch mode {
	case "strip", "":
		return pipeline.ModeStrip, "", nil
	case "destroy":
		strat := dsp.StrategyAuto
		switch strategy {
		case "noise":
			strat = dsp.StrategyNoise
		case "warp":
			strat = dsp.StrategyWarp
		}
		return pipeline.ModeDestroy, strat, nil
	default:
		return "", "", fmt.Errorf("unknown mode %q", mode)
	}
}

// dopplerOptions builds the pipeline options shared by every anti-doppler run.
// sp remaps the pipeline's local 0–100 progress into the overall Run meter.
// label, when set, is attached to every progress event (e.g. "1/3 clip.mov").
func (s *Service) dopplerOptions(req RunRequest, in, out string, sp progressSpan, label string) (pipeline.Options, error) {
	pmode, strat, err := parseProcessMode(req.Mode, req.Strategy)
	if err != nil {
		return pipeline.Options{}, err
	}
	opt := pipeline.Options{
		Input:           in,
		Output:          out,
		Mode:            pmode,
		Strategy:        strat,
		Mono:            req.Mono,
		ReplaceOriginal: req.ReplaceOriginal,
		Logger:          slog.Default(),
		OnProgress:      s.progressCBMsg(sp, label),
		Decoy:           req.Decoy,
	}
	if pmode == pipeline.ModeDestroy {
		opt.Strength = req.Strength
	}
	return opt, nil
}

// Cancel aborts an in-flight Process.
func (s *Service) Cancel() {
	s.mu.Lock()
	c := s.cancel
	s.mu.Unlock()
	if c != nil {
		c()
	}
}

// HistoryEntryDTO mirrors history.Entry without json tags (the on-disk entry is
// snake_case; the UI uses Go field names). Summary counts never include values.
type HistoryEntryDTO struct {
	ID         string
	Input      string
	Output     string
	Action     string
	Mode       string
	Strategy   string
	Kind       string
	FinishedAt string
	DurationMs int64
	Items      int
	Location   int
	Device     int
	Time       int
	Other      int
}

// ListHistory returns newest-first process history.
func (s *Service) ListHistory() ([]HistoryEntryDTO, error) {
	entries, err := s.hist.List()
	if err != nil {
		return nil, err
	}
	out := make([]HistoryEntryDTO, 0, len(entries))
	for _, e := range entries {
		e.Action = cmp.Or(e.Action, history.ActionDoppler)
		out = append(out, HistoryEntryDTO(e))
	}
	return out, nil
}

// ClearHistory deletes all history entries.
func (s *Service) ClearHistory() error {
	return s.hist.Clear()
}

// DeleteHistory removes one history entry by ID.
func (s *Service) DeleteHistory(id string) error {
	return s.hist.Delete(id)
}

// RevealPath opens a file or folder in the system file manager.
func (s *Service) RevealPath(path string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	return s.deps.OpenPath(path)
}

// ReuseInput sets the remembered file list from a history entry.
func (s *Service) ReuseInput(path string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return s.errorf("error.not_found")
	}
	s.mu.Lock()
	s.files = []fileItem{{input: path}}
	s.mu.Unlock()
	return nil
}

// ExportLogs writes a zip via a native save dialog.
func (s *Service) ExportLogs() (string, error) {
	if s.deps.Dialogs == nil {
		return "", s.errorf("error.dialogs")
	}
	dest, err := s.deps.Dialogs.SaveLogs(s.ctx(), s.locale(), applog.DefaultExportName(time.Now()))
	if err != nil || dest == "" {
		return dest, err
	}
	if err := applog.ExportZip(paths.LogDir(s.deps.Getenv, ""), dest); err != nil {
		return "", err
	}
	return dest, nil
}

// ReadLogs returns the tail of the active log for in-app viewing.
func (s *Service) ReadLogs() (string, error) {
	return applog.ReadTail(paths.LogDir(s.deps.Getenv, ""), applog.DefaultTailBytes)
}

// LogPolicyDTO is the diagnostics retention policy for the UI.
type LogPolicyDTO struct {
	RetainDays int
	MaxTotalMB int
	MaxDays    int
	MaxMB      int
	MinDays    int
	MinMB      int
}

// GetLogPolicy returns the saved (or default) log retention policy.
func (s *Service) GetLogPolicy() LogPolicyDTO {
	p := applog.LoadPolicy(paths.ConfigDir(s.deps.Getenv))
	return LogPolicyDTO{
		RetainDays: p.RetainDays,
		MaxTotalMB: p.MaxTotalMB(),
		MaxDays:    applog.MaxRetainDays,
		MaxMB:      applog.MaxTotalMBLimit,
		MinDays:    applog.MinRetainDays,
		MinMB:      applog.MinTotalMB,
	}
}

// SetLogPolicy saves retention settings and prunes logs immediately.
func (s *Service) SetLogPolicy(dto LogPolicyDTO) (LogPolicyDTO, error) {
	p := applog.Policy{
		RetainDays:    dto.RetainDays,
		MaxTotalBytes: int64(dto.MaxTotalMB) << 20,
	}.OrDefault()
	cfg := paths.ConfigDir(s.deps.Getenv)
	if err := applog.SavePolicy(cfg, p); err != nil {
		return LogPolicyDTO{}, err
	}
	logDir := paths.LogDir(s.deps.Getenv, "")
	now := time.Now()
	_ = applog.RotateIfNeeded(logDir, now, p)
	_ = applog.Prune(logDir, now, p)
	return s.GetLogPolicy(), nil
}

// PurgeLogs deletes rotated diagnostics logs and empties the active log.
func (s *Service) PurgeLogs() error {
	logDir := paths.LogDir(s.deps.Getenv, "")
	if err := applog.Purge(logDir); err != nil {
		return err
	}
	if s.deps.Events != nil {
		tail, _ := applog.ReadTail(logDir, applog.DefaultTailBytes)
		s.deps.Events.LogsUpdated(tail)
	}
	return nil
}

func openPath(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("explorer", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	return cmd.Start()
}

// ScrubItem is one metadata entry. Value is for on-screen review only (the UI
// hides it until the user reveals it) and is never logged.
type ScrubItem struct {
	Label string
	Value string
	// Lat and Lon, in decimal degrees (south and west negative), are set for
	// a location Value that names a position. Never logged.
	Lat *float64 `json:",omitempty"`
	Lon *float64 `json:",omitempty"`
	// Place is the town nearest Lat, Lon, looked up offline. Never logged.
	Place *PlaceDTO `json:",omitempty"`
}

// PlaceDTO is the populated place nearest a position: its name, state or
// province (may be empty), country, and how far its centre is, in km.
// Within is true when the position is likely inside the place.
type PlaceDTO struct {
	Name    string
	Region  string
	Country string
	Km      float64
	Within  bool
}

// ScrubGroup lists metadata items of one category that were found.
type ScrubGroup struct {
	Category string
	Items    []ScrubItem
}

// ScrubResultDTO is one file's outcome. Exported field names are used as-is
// by the UI bridge. Items name what was present, never the values.
type ScrubResultDTO struct {
	Input       string
	Output      string
	Format      string
	Groups      []ScrubGroup
	HasLocation bool
	Verified    bool
	Error       string
}

func (s *Service) scrubFiles(ctx context.Context, items []fileItem, inspectOnly, dropOrientation bool, req RunRequest, sp progressSpan) ([]ScrubResultDTO, error) {
	sp = sp.orFull()
	results := make([]ScrubResultDTO, 0, len(items))
	for i, it := range items {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		local := 0
		if len(items) > 0 {
			local = i * 100 / len(items)
		}
		s.emitMapped(sp, pipeline.Progress{
			Stage: "scrub", Percent: local, Message: filepath.Base(it.input),
		})
		replace := replaceFor(req, i) && !inspectOnly
		opt := scrub.Options{
			Input:           it.input,
			InspectOnly:     inspectOnly,
			DropOrientation: dropOrientation,
			ReplaceOriginal: replace,
			Logger:          slog.Default(),
		}
		if !inspectOnly && !replace && it.output != "" {
			opt.Output = it.output
		}
		res, err := scrub.Run(ctx, opt)
		results = append(results, scrubToDTO(it.input, res, err))
	}
	s.emitMapped(sp, pipeline.Progress{Stage: "done", Percent: 100})
	return results, nil
}

func scrubToDTO(in string, res scrub.Result, err error) ScrubResultDTO {
	dto := ScrubResultDTO{
		Input:       in,
		Output:      res.Output,
		Format:      string(res.Format),
		HasLocation: scrub.HasLocation(res.Found),
		Verified:    res.Verified,
	}
	if err != nil {
		dto.Output = ""
		dto.Error = err.Error()
	}
	for _, g := range scrub.Grouped(res.Found) {
		sg := ScrubGroup{Category: string(g.Category)}
		for _, it := range g.Items {
			item := ScrubItem{Label: it.Label, Value: it.Value}
			c := it.Coord
			if c == nil && g.Category == scrub.CatLocation {
				c = scrub.ParseGPS(it.Value)
			}
			if c != nil {
				item.Lat, item.Lon = &c.Lat, &c.Lon
				if p, ok := places.Nearest(c.Lat, c.Lon); ok {
					item.Place = &PlaceDTO{Name: p.Name, Region: p.Region, Country: p.Country, Km: p.Km, Within: p.Within}
				}
			}
			sg.Items = append(sg.Items, item)
		}
		dto.Groups = append(dto.Groups, sg)
	}
	return dto
}

// preferFindings keeps the richer pre-process report when anti-doppler already
// stripped tags from the intermediate file the scrubber actually reads.
func preferFindings(preferred, fallback []scrub.Finding) []scrub.Finding {
	if len(preferred) > 0 {
		return preferred
	}
	return fallback
}

func (s *Service) recordScrubHistory(results []ScrubResultDTO, action string) {
	for _, r := range results {
		if r.Error != "" {
			continue
		}
		items, location, device, timeN, other := scrubSummaryCounts(r)
		_ = s.hist.Add(history.Entry{
			Input:    r.Input,
			Output:   r.Output,
			Action:   action,
			Kind:     fileKind(r.Input, r.Format),
			Items:    items,
			Location: location,
			Device:   device,
			Time:     timeN,
			Other:    other,
		})
	}
}

func scrubSummaryCounts(r ScrubResultDTO) (items, location, device, timeN, other int) {
	for _, g := range r.Groups {
		n := len(g.Items)
		items += n
		switch g.Category {
		case "location":
			location += n
		case "device":
			device += n
		case "time":
			timeN += n
		default:
			other += n
		}
	}
	return
}

func fileKind(path, format string) string {
	switch strings.ToLower(format) {
	case "jpeg", "png", "webp", "heif", "heic", "avif":
		return "image"
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".heif", ".avif":
		return "image"
	}
	if strings.HasPrefix(mediaType(path), "audio/") {
		return "audio"
	}
	return "video"
}

func (s *Service) processOne(ctx context.Context, in, out string, req RunRequest, sp progressSpan, label string) (string, error) {
	opt, err := s.dopplerOptions(req, in, out, sp, label)
	if err != nil {
		return "", err
	}
	res, err := s.runProcess(ctx, opt)
	if err != nil {
		return "", err
	}
	_ = s.hist.Add(history.Entry{
		Input:      in,
		Output:     res.Output,
		Action:     history.ActionDoppler,
		Mode:       string(opt.Mode),
		Strategy:   string(opt.Strategy),
		Kind:       mediaKind(res.Info),
		DurationMs: res.Duration.Milliseconds(),
	})
	return res.Output, nil
}

func (s *Service) processThenScrub(ctx context.Context, in, out string, req RunRequest, dropOrientation bool, processSpan, scrubSpan progressSpan, label string) (string, ScrubResultDTO, error) {
	if _, _, err := parseProcessMode(req.Mode, req.Strategy); err != nil {
		return "", ScrubResultDTO{}, err
	}
	replace := req.ReplaceOriginal
	outAbs, err := filepath.Abs(cmp.Or(out, paths.WithSuffix(in, "_noppler")))
	if err != nil {
		return "", ScrubResultDTO{}, err
	}
	if !replace {
		outAbs = paths.Unused(outAbs)
	}
	dir := filepath.Dir(outAbs)
	tmp := filepath.Join(dir, ".noppler-tmp-"+filepath.Base(outAbs))
	_ = os.Remove(tmp)
	defer func() { _ = os.Remove(tmp) }()

	start := time.Now()
	// Inspect the original before anti-doppler: remux/process often drops tags, so
	// scrubbing the intermediate would report "no metadata" even when the source had plenty.
	pre, _ := scrub.Run(ctx, scrub.Options{
		Input:       in,
		InspectOnly: true,
		Logger:      slog.Default(),
	})

	// Doppler always writes the intermediate to tmp; ReplaceOriginal applies on the final scrub.
	dopplerReq := req
	dopplerReq.ReplaceOriginal = false
	opt, err := s.dopplerOptions(dopplerReq, in, tmp, processSpan, label)
	if err != nil {
		return "", ScrubResultDTO{}, err
	}
	res, err := s.runProcess(ctx, opt)
	if err != nil {
		return "", ScrubResultDTO{}, err
	}

	s.emitMapped(scrubSpan, pipeline.Progress{
		Stage: "scrub", Percent: 0, Message: cmp.Or(label, filepath.Base(outAbs)),
	})
	scrubRes, scrubErr := scrub.Run(ctx, scrub.Options{
		Input:           tmp,
		Output:          outAbs,
		DropOrientation: dropOrientation,
		ReplaceOriginal: replace,
		Logger:          slog.Default(),
	})
	scrubRes.Found = preferFindings(pre.Found, scrubRes.Found)
	dto := scrubToDTO(in, scrubRes, scrubErr)
	if scrubErr != nil {
		return "", dto, scrubErr
	}
	written := cmp.Or(scrubRes.Output, outAbs)
	dto.Output = written

	items, location, device, timeN, other := scrubSummaryCounts(dto)
	_ = s.hist.Add(history.Entry{
		Input:      in,
		Output:     written,
		Action:     history.ActionBoth,
		Mode:       string(opt.Mode),
		Strategy:   string(opt.Strategy),
		Kind:       mediaKind(res.Info),
		DurationMs: time.Since(start).Milliseconds(),
		Items:      items,
		Location:   location,
		Device:     device,
		Time:       timeN,
		Other:      other,
	})
	// End of scrub window only — analyzeAfter owns the remainder of the meter.
	s.emitMapped(scrubSpan, pipeline.Progress{Stage: "scrub", Percent: 100, Message: filepath.Base(written)})
	return written, dto, nil
}
