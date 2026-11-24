// Package desktop exposes the Wails-bound Service adapter.
package desktop

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/dsp"
	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/history"
	"github.com/JoshJancula/noppler/internal/i18n"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// Dialogs are native host dialogs. Paths must not be invented by JavaScript.
type Dialogs interface {
	OpenMedia(ctx context.Context) (string, error)
	OpenScrubFiles(ctx context.Context) ([]string, error)
	SaveMedia(ctx context.Context, defaultName string) (string, error)
	SaveLogs(ctx context.Context, defaultName string) (string, error)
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
	History  *history.Store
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
	home string
	deps Dependencies
	hist *history.Store

	mu     sync.Mutex
	files  []fileItem
	cancel context.CancelFunc
	busy   bool
	media  mediaTokens

	// analyze runs one file's analysis; nil uses pipeline.Analyze.
	analyze func(context.Context, pipeline.AnalyzeOptions) (pipeline.AnalyzeResult, error)
	// process runs anti-doppler on one file; nil uses pipeline.Process.
	process func(context.Context, pipeline.Options) (pipeline.Result, error)
}

// New constructs a Service.
func New(home string, deps Dependencies) *Service {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.OpenPath == nil {
		deps.OpenPath = openPath
	}
	hist := deps.History
	if hist == nil {
		hist = history.New(history.DefaultPath(paths.StateDir(deps.Getenv, "")))
	}
	return &Service{home: home, deps: deps, hist: hist}
}

func (s *Service) ctx() context.Context {
	if s.deps.Context != nil {
		return s.deps.Context()
	}
	return context.Background()
}

func (s *Service) lang() string { return "en" }

// GetVersion returns the stamped build version.
func (s *Service) GetVersion() string {
	if s.deps.Version == "" {
		return "dev"
	}
	return s.deps.Version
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

func inputsOf(items []fileItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.input
	}
	return out
}

// SelectFiles opens a native multi-file picker (photos + media) and remembers paths.
func (s *Service) SelectFiles() ([]FileItemDTO, error) {
	if s.deps.Dialogs == nil {
		return nil, fmt.Errorf("dialogs unavailable")
	}
	files, err := s.deps.Dialogs.OpenScrubFiles(s.ctx())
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
		return nil, fmt.Errorf("dialogs unavailable")
	}
	files, err := s.deps.Dialogs.OpenScrubFiles(s.ctx())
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

// SelectInput opens a native media picker and remembers the path (single file).
func (s *Service) SelectInput() (string, error) {
	if s.deps.Dialogs == nil {
		return "", fmt.Errorf("dialogs unavailable")
	}
	path, err := s.deps.Dialogs.OpenMedia(s.ctx())
	if err != nil || path == "" {
		return path, err
	}
	s.mu.Lock()
	s.files = []fileItem{{input: path}}
	s.mu.Unlock()
	return path, nil
}

// SelectFileOutput opens a save dialog for one remembered file's output.
// When preferDoppler is true the default name uses _noppler; otherwise _clean.
func (s *Service) SelectFileOutput(index int, preferDoppler bool) (string, error) {
	if s.deps.Dialogs == nil {
		return "", fmt.Errorf("dialogs unavailable")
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
	def := "output" + suffix + ".mp4"
	if in != "" {
		ext := filepath.Ext(in)
		def = strings.TrimSuffix(filepath.Base(in), ext) + suffix + ext
	}
	path, err := s.deps.Dialogs.SaveMedia(s.ctx(), def)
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

// SelectOutput opens a save dialog for the first file (legacy bridge).
func (s *Service) SelectOutput(preferDoppler bool) (string, error) {
	return s.SelectFileOutput(0, preferDoppler)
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

// RunFile runs actions on one remembered file by index.
func (s *Service) RunFile(index int, req RunRequest) (RunResultDTO, error) {
	s.mu.Lock()
	if index < 0 || index >= len(s.files) {
		s.mu.Unlock()
		return RunResultDTO{}, fmt.Errorf("file index out of range")
	}
	item := s.files[index]
	s.mu.Unlock()
	return s.runItems(req, []fileItem{item})
}

// begin marks the service busy and returns a cancellable context and the
// function that ends the run.
func (s *Service) begin() (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil, nil, fmt.Errorf("already processing")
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

	if err := validateRun(req, items); err != nil {
		return RunResultDTO{}, err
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
	var comparisons []AnalyzeCompareDTO
	var scrubResults []ScrubResultDTO
	var firstErr error

	for i, it := range items {
		if err := ctx.Err(); err != nil {
			dto.Comparisons = comparisons
			dto.ScrubResults = scrubResults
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

		var (
			path string
			err  error
		)
		if withScrub {
			before, aerr := s.analyzeBefore(ctx, it.input, fileSpan.pct(0, 15), label)
			if aerr != nil {
				if firstErr == nil {
					firstErr = aerr
				}
				continue
			}
			var scrubDTO ScrubResultDTO
			path, scrubDTO, err = s.processThenScrub(ctx, it.input, out, fileReq, dropOrientation, fileSpan.pct(15, 70), fileSpan.pct(70, 80), label)
			if scrubDTO.Input != "" || scrubDTO.Error != "" {
				scrubResults = append(scrubResults, scrubDTO)
			}
			if err != nil {
				if ctx.Err() != nil {
					dto.Comparisons = comparisons
					dto.ScrubResults = scrubResults
					return dto, ctx.Err()
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			comps, cerr := s.analyzeAfter(ctx, it.input, path, before, fileSpan.pct(80, 100), label)
			if cerr != nil {
				if firstErr == nil {
					firstErr = cerr
				}
				continue
			}
			comparisons = append(comparisons, comps...)
		} else {
			before, aerr := s.analyzeBefore(ctx, it.input, fileSpan.pct(0, 20), label)
			if aerr != nil {
				if firstErr == nil {
					firstErr = aerr
				}
				continue
			}
			path, err = s.processOne(ctx, it.input, out, fileReq, fileSpan.pct(20, 75), label)
			if err != nil {
				if ctx.Err() != nil {
					dto.Comparisons = comparisons
					return dto, ctx.Err()
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			comps, cerr := s.analyzeAfter(ctx, it.input, path, before, fileSpan.pct(75, 100), label)
			if cerr != nil {
				if firstErr == nil {
					firstErr = cerr
				}
				continue
			}
			comparisons = append(comparisons, comps...)
		}
	}

	dto.Comparisons = comparisons
	dto.ScrubResults = scrubResults
	if len(comparisons) == 1 {
		dto.Output = comparisons[0].Output
	} else if len(scrubResults) == 1 && scrubResults[0].Output != "" {
		dto.Output = scrubResults[0].Output
	}
	s.emitMapped(overall, pipeline.Progress{Stage: "done", Percent: 100})
	return dto, firstErr
}

func validateRun(req RunRequest, items []fileItem) error {
	if len(items) == 0 {
		return fmt.Errorf("choose files first")
	}
	if req.Analyze {
		if req.Scrub || req.Doppler {
			return fmt.Errorf("analyze only combines with check, not with actions that write files")
		}
		for _, it := range items {
			if isMediaPath(it.input) {
				return nil
			}
		}
		return fmt.Errorf("analyze works on video and audio files only")
	}
	if !req.Inspect && !req.Scrub && !req.Doppler {
		return fmt.Errorf("choose at least one action")
	}
	if req.Inspect && req.Scrub {
		return fmt.Errorf("check and scrub cannot both be selected")
	}
	if req.Inspect && req.Doppler {
		return fmt.Errorf("check cannot be combined with anti-doppler")
	}
	if req.Doppler {
		if req.Strength < 0 || req.Strength > 1 {
			return fmt.Errorf("strength must be between 0 and 1")
		}
		for _, it := range items {
			if !isMediaPath(it.input) {
				return fmt.Errorf("anti-doppler requires video or audio files only")
			}
		}
	}
	return nil
}

func isMediaPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi",
		".wav", ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".aiff", ".aif":
		return true
	default:
		return false
	}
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

func defaultSibling(path, suffix string) string {
	ext := filepath.Ext(path)
	return paths.Unused(strings.TrimSuffix(path, ext) + suffix + ext)
}

// Process runs the pipeline on the first remembered file (legacy bridge).
func (s *Service) Process(mode, strategy string) (string, error) {
	res, err := s.Run(RunRequest{Doppler: true, Mode: mode, Strategy: strategy, KeepOrientation: true, Mono: true})
	return res.Output, err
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
		action := e.Action
		if action == "" {
			action = history.ActionDoppler
		}
		out = append(out, HistoryEntryDTO{
			ID: e.ID, Input: e.Input, Output: e.Output, Action: action,
			Mode: e.Mode, Strategy: e.Strategy, Kind: e.Kind,
			FinishedAt: e.FinishedAt, DurationMs: e.DurationMs,
			Items: e.Items, Location: e.Location, Device: e.Device, Time: e.Time, Other: e.Other,
		})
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
		return fmt.Errorf("input not found")
	}
	s.mu.Lock()
	s.files = []fileItem{{input: path}}
	s.mu.Unlock()
	return nil
}

// DoctorReportDTO is returned to the UI. Fields carry no json tags on purpose:
// Wails serializes with encoding/json, and the TypeScript models use the Go
// field names.
type DoctorReportDTO struct {
	OK        bool
	Mode      string
	Image     string
	DockerOK  bool
	ImageOK   bool
	FFmpegOK  bool
	FFmpegVer string
	Notes     []string
	LogDir    string
	StateDir  string
}

// Doctor runs readiness checks.
func (s *Service) Doctor() (DoctorReportDTO, error) {
	r := ffmpeg.DefaultDoctor(s.ctx(), s.deps.Getenv)
	return DoctorReportDTO{
		OK: r.OK, Mode: r.Mode, Image: r.Image,
		DockerOK: r.DockerOK, ImageOK: r.ImageOK, FFmpegOK: r.FFmpegOK,
		FFmpegVer: r.FFmpegVer, Notes: r.Notes,
		LogDir: paths.LogDir(s.deps.Getenv, ""), StateDir: paths.StateDir(s.deps.Getenv, ""),
	}, nil
}

// ExportLogs writes a zip via a native save dialog.
func (s *Service) ExportLogs() (string, error) {
	if s.deps.Dialogs == nil {
		return "", fmt.Errorf("dialogs unavailable")
	}
	dest, err := s.deps.Dialogs.SaveLogs(s.ctx(), applog.DefaultExportName(time.Now()))
	if err != nil || dest == "" {
		return dest, err
	}
	if err := applog.ExportZip(paths.LogDir(s.deps.Getenv, ""), dest); err != nil {
		return "", err
	}
	return dest, nil
}

// RevealLogDir opens the log directory in the system file manager.
func (s *Service) RevealLogDir() error {
	dir := paths.LogDir(s.deps.Getenv, "")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	return s.deps.OpenPath(dir)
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

// LogDir returns the log directory path.
func (s *Service) LogDir() string {
	return paths.LogDir(s.deps.Getenv, "")
}

// T exposes a locale string for native dialogs.
func (s *Service) T(key string) string {
	return i18n.T(s.lang(), key, nil)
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

// SelectScrubInputs is an alias for SelectFiles inputs only (legacy bridge name).
func (s *Service) SelectScrubInputs() ([]string, error) {
	items, err := s.SelectFiles()
	if err != nil {
		return nil, err
	}
	return inputsOf(dtoToItems(items)), nil
}

func dtoToItems(dtos []FileItemDTO) []fileItem {
	items := make([]fileItem, len(dtos))
	for i, d := range dtos {
		items[i] = fileItem{input: d.Input, output: d.Output}
	}
	return items
}

// Scrub inspects or cleans the remembered files (legacy bridge).
func (s *Service) Scrub(inspectOnly, dropOrientation bool) ([]ScrubResultDTO, error) {
	res, err := s.Run(RunRequest{
		Inspect:         inspectOnly,
		Scrub:           !inspectOnly,
		KeepOrientation: !dropOrientation,
	})
	return res.ScrubResults, err
}

// ScrubFile cleans one remembered file by index and returns its result.
func (s *Service) ScrubFile(index int, keepOrientation bool) (ScrubResultDTO, error) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return ScrubResultDTO{}, fmt.Errorf("already processing")
	}
	if index < 0 || index >= len(s.files) {
		s.mu.Unlock()
		return ScrubResultDTO{}, fmt.Errorf("file index out of range")
	}
	item := s.files[index]
	s.busy = true
	ctx, cancel := context.WithCancel(s.ctx())
	s.cancel = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.cancel = nil
		s.mu.Unlock()
		cancel()
	}()

	s.emitMapped(progressSpan{0, 100}, pipeline.Progress{
		Stage: "scrub", Percent: 0, Message: filepath.Base(item.input),
	})
	opt := scrub.Options{
		Input:           item.input,
		DropOrientation: !keepOrientation,
		Logger:          slog.Default(),
	}
	if item.output != "" {
		opt.Output = item.output
	}
	res, err := scrub.Run(ctx, opt)
	dto := scrubToDTO(item.input, res, err)
	if err == nil {
		s.recordScrubHistory([]ScrubResultDTO{dto}, history.ActionScrub)
	}
	s.emitMapped(progressSpan{0, 100}, pipeline.Progress{Stage: "done", Percent: 100})
	return dto, err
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
			sg.Items = append(sg.Items, ScrubItem{Label: it.Label, Value: it.Value})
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
	case ".wav", ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".aiff", ".aif":
		return "audio"
	default:
		return "video"
	}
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
	kind := "audio"
	if res.Info.HasVideo {
		kind = "video"
	}
	_ = s.hist.Add(history.Entry{
		Input:      in,
		Output:     res.Output,
		Action:     history.ActionDoppler,
		Mode:       string(opt.Mode),
		Strategy:   string(opt.Strategy),
		Kind:       kind,
		DurationMs: res.Duration.Milliseconds(),
	})
	return res.Output, nil
}

func (s *Service) processThenScrub(ctx context.Context, in, out string, req RunRequest, dropOrientation bool, processSpan, scrubSpan progressSpan, label string) (string, ScrubResultDTO, error) {
	if _, _, err := parseProcessMode(req.Mode, req.Strategy); err != nil {
		return "", ScrubResultDTO{}, err
	}
	replace := req.ReplaceOriginal
	if replace {
		out = in
	} else if out == "" {
		out = defaultSibling(in, "_noppler")
	}
	outAbs, err := filepath.Abs(out)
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

	scrubMsg := label
	if scrubMsg == "" {
		scrubMsg = filepath.Base(outAbs)
	}
	s.emitMapped(scrubSpan, pipeline.Progress{
		Stage: "scrub", Percent: 0, Message: scrubMsg,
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
	written := scrubRes.Output
	if written == "" {
		written = outAbs
	}
	dto.Output = written

	kind := "audio"
	if res.Info.HasVideo {
		kind = "video"
	}
	items, location, device, timeN, other := scrubSummaryCounts(dto)
	_ = s.hist.Add(history.Entry{
		Input:      in,
		Output:     written,
		Action:     history.ActionBoth,
		Mode:       string(opt.Mode),
		Strategy:   string(opt.Strategy),
		Kind:       kind,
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
