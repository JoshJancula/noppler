// Package applog configures slog sinks and log export for diagnostics.
package applog

import (
	"archive/zip"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultFileName = "noppler.log"

// Options control logger setup.
type Options struct {
	Dir    string
	Level  slog.Level
	JSON   bool
	Stderr io.Writer
	// Policy controls rotate/prune. Empty fields use defaults.
	Policy Policy
	// OnWrite is invoked after bytes are appended to the log file (best-effort).
	OnWrite func()
}

// Logger owns the active slog default and the open log file.
type Logger struct {
	Dir    string
	File   string
	logger *slog.Logger
	file   *os.File
}

// Setup creates the log directory, opens the log file, and sets slog defaults.
func Setup(opts Options) (*Logger, error) {
	if opts.Dir == "" {
		return nil, fmt.Errorf("applog: empty log directory")
	}
	if err := os.MkdirAll(opts.Dir, 0o750); err != nil {
		return nil, err
	}
	policy := opts.Policy.OrDefault()
	now := time.Now()
	_ = RotateIfNeeded(opts.Dir, now, policy)
	_ = Prune(opts.Dir, now, policy)
	path := filepath.Join(opts.Dir, defaultFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, err
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	level := opts.Level
	var fileSink io.Writer = f
	if opts.OnWrite != nil {
		fileSink = hookWriter{w: f, on: opts.OnWrite}
	}
	multi := io.MultiWriter(fileSink, stderr)
	var handler slog.Handler
	hopts := &slog.HandlerOptions{Level: level}
	if opts.JSON {
		handler = slog.NewJSONHandler(multi, hopts)
	} else {
		handler = slog.NewTextHandler(multi, hopts)
	}
	l := &Logger{Dir: opts.Dir, File: path, logger: slog.New(handler), file: f}
	slog.SetDefault(l.logger)
	return l, nil
}

type hookWriter struct {
	w  io.Writer
	on func()
}

func (h hookWriter) Write(p []byte) (int, error) {
	n, err := h.w.Write(p)
	if n > 0 && h.on != nil {
		h.on()
	}
	return n, err
}

// Close closes the log file.
func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

// Logger returns the configured slog logger.
func (l *Logger) Logger() *slog.Logger {
	if l == nil || l.logger == nil {
		return slog.Default()
	}
	return l.logger
}

// ExportZip writes a zip of *.log files from the log directory to destPath.
func ExportZip(logDir, destPath string) error {
	if logDir == "" {
		return fmt.Errorf("applog: empty log directory")
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
		return err
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	defer zw.Close()
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		srcPath := filepath.Join(logDir, e.Name())
		if err := addFile(zw, srcPath, e.Name()); err != nil {
			return err
		}
		count++
	}
	if count == 0 {
		w, err := zw.Create("README.txt")
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, "No Noppler log files were present at export time.\n")
		return err
	}
	return nil
}

func addFile(zw *zip.Writer, srcPath, name string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	hdr, err := zip.FileInfoHeader(st)
	if err != nil {
		return err
	}
	hdr.Name = name
	hdr.Method = zip.Deflate
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}

// DefaultExportName returns a timestamped zip filename.
func DefaultExportName(now time.Time) string {
	return fmt.Sprintf("noppler-logs-%s.zip", now.UTC().Format("20060102-150405"))
}
