package redact

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/JoshJancula/noppler/internal/scrub"
)

// ExtensionError means a chosen output name has an extension that does not
// match the output format. Want is the extension to use, such as ".jpg".
type ExtensionError struct{ Want string }

func (e *ExtensionError) Error() string {
	return fmt.Sprintf("redact: save the file with the %s extension", e.Want)
}

// DefaultOutput is <name>_redacted with the output format's extension, beside
// source. A JPEG source keeps its .jpg or .jpeg spelling; a HEIC source gets
// .jpg.
func (s *Snapshot) DefaultOutput(source string) string {
	ext := filepath.Ext(source)
	base := strings.TrimSuffix(source, ext)
	if !s.extOK(ext) {
		ext = s.defaultExt()
	}
	return base + "_redacted" + ext
}

// OutputPath checks a chosen output path: one with no extension gets the
// output format's, and one with another format's extension is refused with
// an *ExtensionError.
func (s *Snapshot) OutputPath(path string) (string, error) {
	ext := filepath.Ext(path)
	switch {
	case ext == "":
		return path + s.defaultExt(), nil
	case s.extOK(ext):
		return path, nil
	default:
		return "", &ExtensionError{Want: s.defaultExt()}
	}
}

func (s *Snapshot) defaultExt() string {
	if s.Output() == scrub.FormatJPEG {
		return ".jpg"
	}
	return ".png"
}

func (s *Snapshot) extOK(ext string) bool {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return s.Output() == scrub.FormatJPEG
	case ".png":
		return s.Output() == scrub.FormatPNG
	}
	return false
}

// writeNew is paths.WriteNew; tests replace it to take the name in between.
var writeNew = paths.WriteNew

// saveAttempts bounds retries when another program keeps taking the name.
const saveAttempts = 20

// Save renders masks and writes the export to dest, or to the next unused
// name beside it, and never replaces a file. The staged file is read back and
// checked with Verify before it is published. It returns the path written.
// dest's extension is not checked; use OutputPath first.
func (s *Snapshot) Save(dest string, masks []Mask) (string, error) {
	return s.SaveContext(context.Background(), dest, masks, nil)
}

// SaveContext is Save with cloaks that can be cancelled; see RenderContext.
// A cancelled save writes nothing.
func (s *Snapshot) SaveContext(ctx context.Context, dest string, masks []Mask, progress func(CloakProgress)) (string, error) {
	data, err := s.RenderContext(ctx, masks, progress)
	if err != nil {
		return "", err
	}
	check := func(staged string) error {
		written, err := os.ReadFile(staged)
		if err != nil {
			return err
		}
		return s.Verify(written)
	}
	for range saveAttempts {
		dest = paths.Unused(dest)
		err := writeNew(dest, 0o644, bytes.NewReader(data), check)
		if err == nil {
			return dest, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("redact: no unused name beside %s", dest)
}
