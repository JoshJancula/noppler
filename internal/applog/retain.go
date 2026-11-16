package applog

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultTailBytes is how much of the active log the UI loads.
const DefaultTailBytes = 256 << 10 // 256 KiB

type logFile struct {
	path    string
	modTime time.Time
	size    int64
}

// RotateIfNeeded renames the active log when it is over the policy rotate size.
func RotateIfNeeded(dir string, now time.Time, policy Policy) error {
	policy = policy.Clamp()
	path := filepath.Join(dir, defaultFileName)
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.Size() < policy.RotateBytes() {
		return nil
	}
	rotated := filepath.Join(dir, fmt.Sprintf("noppler-%s.log", now.UTC().Format("20060102-150405")))
	return os.Rename(path, rotated)
}

// Purge deletes every rotated log and empties the active log file.
// The active file is truncated (not removed) so an open logger can keep writing.
func Purge(dir string) error {
	if dir == "" {
		return fmt.Errorf("applog: empty log directory")
	}
	files, err := listLogs(dir)
	if err != nil {
		return err
	}
	active := filepath.Join(dir, defaultFileName)
	for _, f := range files {
		if f.path == active {
			continue
		}
		_ = os.Remove(f.path)
	}
	// Truncate in place so an open O_APPEND logger keeps writing to the same file.
	if err := os.Truncate(active, 0); err != nil {
		if os.IsNotExist(err) {
			return os.WriteFile(active, nil, 0o640)
		}
		return err
	}
	return nil
}

// Prune deletes aged log files and trims total size to the policy cap.
func Prune(dir string, now time.Time, policy Policy) error {
	policy = policy.Clamp()
	files, err := listLogs(dir)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -policy.RetainDays)
	var kept []logFile
	for _, f := range files {
		if filepath.Base(f.path) == defaultFileName {
			kept = append(kept, f)
			continue
		}
		if f.modTime.Before(cutoff) {
			_ = os.Remove(f.path)
			continue
		}
		kept = append(kept, f)
	}
	sort.Slice(kept, func(i, j int) bool {
		return kept[i].modTime.Before(kept[j].modTime)
	})
	var total int64
	for _, f := range kept {
		total += f.size
	}
	for total > policy.MaxTotalBytes && len(kept) > 0 {
		f := kept[0]
		if filepath.Base(f.path) == defaultFileName && len(kept) == 1 {
			break
		}
		if filepath.Base(f.path) == defaultFileName {
			kept = append(kept[1:], f)
			continue
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
		kept = kept[1:]
	}
	return nil
}

// ReadTail returns the last maxBytes of the active log file.
func ReadTail(dir string, maxBytes int64) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("applog: empty log directory")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultTailBytes
	}
	path := filepath.Join(dir, defaultFileName)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
	}
	if _, err := f.Seek(start, 0); err != nil {
		return "", err
	}
	buf := make([]byte, size-start)
	n, err := f.Read(buf)
	if err != nil {
		return "", err
	}
	text := string(buf[:n])
	if start > 0 {
		if i := strings.IndexByte(text, '\n'); i >= 0 && i+1 < len(text) {
			text = text[i+1:]
		}
		text = "…\n" + text
	}
	return text, nil
}

func listLogs(dir string) ([]logFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []logFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, logFile{
			path:    filepath.Join(dir, e.Name()),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
	}
	return out, nil
}
