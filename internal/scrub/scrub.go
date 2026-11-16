package scrub

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/JoshJancula/noppler/internal/ffmpeg"
	"github.com/JoshJancula/noppler/internal/paths"
)

// Format is the detected file family.
type Format string

const (
	FormatJPEG  Format = "jpeg"
	FormatPNG   Format = "png"
	FormatWebP  Format = "webp"
	FormatHEIF  Format = "heif"
	FormatMedia Format = "media" // video or audio via ffmpeg
)

// maxImageBytes bounds in-memory image rewriting.
const maxImageBytes = 512 << 20

// Detect identifies the format from leading bytes (not the file extension).
func Detect(head []byte) Format {
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return FormatJPEG
	case bytes.HasPrefix(head, pngSig):
		return FormatPNG
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return FormatWebP
	case isHEIF(head):
		return FormatHEIF
	default:
		return FormatMedia
	}
}

// Image rewrites image bytes without metadata. It returns the clean bytes and
// what was found in the input.
func Image(data []byte, keepOrientation bool) ([]byte, Format, []Finding, error) {
	f := Detect(data)
	var (
		out []byte
		fs  []Finding
		err error
	)
	switch f {
	case FormatJPEG:
		out, fs, err = stripJPEG(data, keepOrientation)
	case FormatPNG:
		out, fs, err = stripPNG(data, keepOrientation)
	case FormatWebP:
		out, fs, err = stripWebP(data, keepOrientation)
	case FormatHEIF:
		out, fs, err = stripHEIF(data)
	default:
		return nil, f, nil, fmt.Errorf("scrub: not a supported image")
	}
	return out, f, fs, err
}

// Media is the ffmpeg seam (real client or test fake).
type Media interface {
	Metadata(ctx context.Context, path string) (ffmpeg.MediaMeta, error)
	StripMetadata(ctx context.Context, in, out string, videoCodecs []string) error
}

// Options configures one scrub run.
type Options struct {
	Input  string
	Output string // empty: <input>_clean<ext> beside the input
	// InspectOnly reports findings without writing anything.
	InspectOnly bool
	// DropOrientation also removes the orientation flag. By default a minimal
	// orientation-only block is kept so photos are not displayed rotated.
	DropOrientation bool
	// ReplaceOriginal writes via a temp file then renames over the destination,
	// overwriting if it already exists. Empty Output means the destination is
	// Input (in-place). When Output is set (e.g. combined anti-doppler then
	// scrub), that path is overwritten instead.
	ReplaceOriginal bool
	Image           string // Docker runtime image override (media only)
	Media           Media  // optional; constructed for media when nil
	Logger          *slog.Logger
}

// Result describes one scrubbed (or inspected) file.
type Result struct {
	Input    string        `json:"input"`
	Output   string        `json:"output,omitempty"`
	Format   Format        `json:"format"`
	Found    []Finding     `json:"found"`
	Verified bool          `json:"verified"`
	Duration time.Duration `json:"duration"`
}

// Run scrubs one file. The output is re-checked after writing; if anything
// identifying is still detected the run fails and no output is left behind.
func Run(ctx context.Context, opt Options) (Result, error) {
	start := time.Now()
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	if opt.Input == "" {
		return Result{}, fmt.Errorf("scrub: input is required")
	}
	inAbs, err := filepath.Abs(opt.Input)
	if err != nil {
		return Result{}, err
	}
	st, err := os.Stat(inAbs)
	if err != nil || st.IsDir() {
		return Result{}, fmt.Errorf("scrub: input not found: %s", opt.Input)
	}
	res := Result{Input: inAbs}
	if !opt.InspectOnly {
		if opt.ReplaceOriginal {
			res.Output = opt.Output
			if res.Output == "" {
				res.Output = inAbs
			} else if res.Output, err = filepath.Abs(res.Output); err != nil {
				return Result{}, err
			}
		} else {
			res.Output = opt.Output
			if res.Output == "" {
				res.Output = DefaultOutputPath(inAbs)
			}
			if res.Output, err = filepath.Abs(res.Output); err != nil {
				return Result{}, err
			}
			if res.Output == inAbs {
				return Result{}, fmt.Errorf("scrub: output must differ from input")
			}
			res.Output = paths.Unused(res.Output)
		}
	}

	head, err := readHead(inAbs, 64)
	if err != nil {
		return Result{}, err
	}
	res.Format = Detect(head)
	if res.Format == FormatMedia {
		err = runMedia(ctx, opt, &res)
	} else {
		err = runImage(opt, st.Size(), &res)
	}
	res.Duration = time.Since(start)
	if err != nil {
		log.Warn("scrub failed", "format", res.Format, "err", err)
		return res, err
	}
	log.Info("scrub", "format", res.Format, "found", len(res.Found), "location", HasLocation(res.Found),
		"inspect_only", opt.InspectOnly, "verified", res.Verified)
	return res, nil
}

func runImage(opt Options, size int64, res *Result) error {
	if size > maxImageBytes {
		return fmt.Errorf("scrub: image larger than %d MB", maxImageBytes>>20)
	}
	data, err := os.ReadFile(res.Input)
	if err != nil {
		return err
	}
	clean, _, found, err := Image(data, !opt.DropOrientation)
	if err != nil {
		return err
	}
	res.Found = found
	if opt.InspectOnly {
		return nil
	}
	_, _, left, err := Image(clean, !opt.DropOrientation)
	if err != nil {
		return fmt.Errorf("scrub: verify output: %w", err)
	}
	if len(left) > 0 {
		return leftoverError(left)
	}
	res.Verified = true
	res.Output, err = writeAtomic(res.Output, opt.ReplaceOriginal, func(w io.Writer) error {
		_, err := w.Write(clean)
		return err
	})
	return err
}

func runMedia(ctx context.Context, opt Options, res *Result) error {
	work, err := os.MkdirTemp("", "noppler-scrub-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()

	media := opt.Media
	if media == nil {
		client, err := ffmpeg.New(ffmpeg.Options{Image: opt.Image, WorkDir: work})
		if err != nil {
			return err
		}
		media = client
	}
	staged := filepath.Join(work, "input"+extOr(res.Input, ".mp4"))
	if err := copyFile(res.Input, staged); err != nil {
		return fmt.Errorf("scrub: stage input: %w", err)
	}
	meta, err := media.Metadata(ctx, staged)
	if err != nil {
		return err
	}
	timedKeys, timedVals := scanQuickTimeMetadata(staged)
	res.Found = mediaFindings(meta, timedKeys, timedVals)
	if opt.InspectOnly {
		return nil
	}
	outExt := extOr(res.Output, extOr(res.Input, ".mp4"))
	stagedOut := filepath.Join(work, "output"+outExt)
	if err := media.StripMetadata(ctx, staged, stagedOut, meta.VideoCodecs()); err != nil {
		return err
	}
	after, err := media.Metadata(ctx, stagedOut)
	if err != nil {
		return fmt.Errorf("scrub: verify output: %w", err)
	}
	afterKeys, afterVals := scanQuickTimeMetadata(stagedOut)
	if left := mediaFindings(after, afterKeys, afterVals); len(left) > 0 {
		return leftoverError(left)
	}
	res.Verified = true
	res.Output, err = writeAtomic(res.Output, opt.ReplaceOriginal, func(w io.Writer) error {
		f, err := os.Open(stagedOut)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(w, f)
		return err
	})
	return err
}

func leftoverError(left []Finding) error {
	names := make([]string, 0, len(left))
	for _, f := range left {
		names = append(names, f.Detail)
	}
	return fmt.Errorf("scrub: verification still found metadata (%s); output not written", strings.Join(names, ", "))
}

// benignMediaTags are structural tags written by muxers that carry no
// identifying information.
var benignMediaTags = map[string]bool{
	"major_brand": true, "minor_version": true, "compatible_brands": true,
	"handler_name": true, "vendor_id": true, "language": true, "duration": true,
}

func mediaFindings(m ffmpeg.MediaMeta, timedKeys []string, timedValues map[string]string) []Finding {
	var fs []Finding
	seen := map[string]bool{}
	add := func(container, key, val string) {
		k := strings.ToLower(key)
		if benignMediaTags[k] || strings.HasPrefix(k, "_statistics") || strings.HasPrefix(k, "number_of_") {
			return
		}
		// ffmpeg's own muxer/encoder tag (Lavf/Lavc) says nothing about the source device.
		if k == "encoder" && (strings.HasPrefix(val, "Lavf") || strings.HasPrefix(val, "Lavc")) {
			return
		}
		if seen[k] {
			// Prefer a non-empty value when the same key appears again.
			if val != "" {
				for i := range fs {
					if strings.EqualFold(fs[i].Detail, key) && fs[i].Value == "" {
						cat := classifyMediaKey(k)
						if cat == CatLocation {
							val = formatISO6709(val)
						}
						fs[i].Value = cleanText([]byte(val))
						break
					}
				}
			}
			return
		}
		seen[k] = true
		cat := classifyMediaKey(k)
		if cat == CatLocation {
			val = formatISO6709(val)
		}
		fs = append(fs, Finding{Container: container, Category: cat, Detail: key, Value: cleanText([]byte(val))})
	}
	for k, v := range m.FormatTags {
		add("tag", k, v)
	}
	dataTracks := 0
	for _, s := range m.Streams {
		if s.CodecType == "data" {
			dataTracks++
			for k, v := range s.Tags {
				add("stream tag", k, v)
			}
			continue
		}
		if s.CodecType == "attachment" {
			fs = append(fs, Finding{Container: "stream", Category: CatOther, Detail: "attachment"})
			continue
		}
		for k, v := range s.Tags {
			add("stream tag", k, v)
		}
	}
	for _, key := range timedKeys {
		add("timed metadata", key, timedValues[key])
	}
	if timedValues != nil {
		for key, val := range timedValues {
			add("timed metadata", key, val)
		}
	}
	if dataTracks > 0 && len(timedKeys) == 0 {
		fs = append(fs, Finding{
			Container: "stream",
			Category:  CatOther,
			Detail:    "data track (timed metadata)",
		})
	}
	if m.Chapters > 0 {
		fs = append(fs, Finding{Container: "chapters", Category: CatOther, Detail: "chapters"})
	}
	return fs
}

func classifyMediaKey(k string) Category {
	k = strings.ToLower(k)
	// Prefer the leaf of reverse-DNS keys so "quicktime" does not match "time".
	leaf := k
	if i := strings.LastIndex(k, "."); i >= 0 && i+1 < len(k) {
		leaf = k[i+1:]
	}
	switch {
	case strings.Contains(k, "location"), strings.Contains(k, "iso6709"),
		strings.Contains(k, "gps"), strings.Contains(leaf, "xyz"):
		return CatLocation
	case strings.Contains(leaf, "make"), strings.Contains(leaf, "model"),
		strings.Contains(leaf, "software"), strings.Contains(leaf, "encoder"),
		strings.Contains(leaf, "device"), strings.Contains(leaf, "android"),
		strings.Contains(leaf, "serial"), strings.Contains(leaf, "lens"):
		return CatDevice
	case strings.Contains(leaf, "time"), strings.Contains(leaf, "date"):
		return CatTime
	default:
		return CatOther
	}
}

// mdtaKeyRe finds QuickTime metadata key names (mdta + reverse-DNS / leaf).
var mdtaKeyRe = regexp.MustCompile(`mdta([A-Za-z0-9._-]{3,120})`)

// DefaultOutputPath is <dir>/<name>_clean<ext>.
func DefaultOutputPath(input string) string {
	ext := filepath.Ext(input)
	return strings.TrimSuffix(input, ext) + "_clean" + ext
}

func extOr(path, def string) string {
	if e := filepath.Ext(path); e != "" {
		return e
	}
	return def
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, n)
	m, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	return buf[:m], nil
}

// writeAtomic writes via a temp file in the destination directory so a failed
// run never leaves a partial output. New files carry no source xattrs.
// When replace is false and dest already exists, the write lands on an Unused
// sibling (-1, -2, …). When replace is true, dest is overwritten via rename.
func writeAtomic(dest string, replace bool, write func(io.Writer) error) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return "", err
	}
	if !replace {
		dest = paths.Unused(dest)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".noppler-*"+filepath.Ext(dest))
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if err := write(tmp); err != nil {
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(name, dest); err != nil {
		// Windows cannot rename over an existing file; remove then retry.
		if removeErr := os.Remove(dest); removeErr != nil {
			return "", err
		}
		if err = os.Rename(name, dest); err != nil {
			return "", err
		}
	}
	ok = true
	return dest, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

var iso6709 = regexp.MustCompile(`^([+-]\d+(?:\.\d+)?)([+-]\d+(?:\.\d+)?)([+-]\d+(?:\.\d+)?)?/?$`)

// formatISO6709 turns "+37.7749-122.4194+010.000/" into "37.774900 N, 122.419400 W, 10 m".
// Other strings are returned unchanged.
func formatISO6709(v string) string {
	m := iso6709.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return v
	}
	lat, err1 := strconv.ParseFloat(m[1], 64)
	lon, err2 := strconv.ParseFloat(m[2], 64)
	if err1 != nil || err2 != nil {
		return v
	}
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	out := fmt.Sprintf("%.6f %s, %.6f %s", lat, ns, lon, ew)
	if m[3] != "" {
		if alt, err := strconv.ParseFloat(m[3], 64); err == nil {
			out += fmt.Sprintf(", %.0f m", alt)
		}
	}
	return out
}
