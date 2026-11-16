package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/desktop"
	"github.com/JoshJancula/noppler/internal/i18n"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/JoshJancula/noppler/internal/pipeline"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed assets
var assets embed.FS

//go:embed resources/icon.png
var dockIcon []byte

var version = "dev"

type dialogs struct{}

func (dialogs) OpenMedia(ctx context.Context) (string, error) {
	return wr.OpenFileDialog(ctx, wr.OpenDialogOptions{
		Title: i18n.T("en", "dialog.open.title", nil),
		Filters: []wr.FileFilter{
			{DisplayName: "Media", Pattern: "*.mp4;*.mov;*.mkv;*.webm;*.m4v;*.avi;*.wav;*.mp3;*.m4a;*.aac;*.flac;*.ogg;*.aiff;*.aif"},
			{DisplayName: "Audio", Pattern: "*.wav;*.mp3;*.m4a;*.aac;*.flac;*.ogg;*.aiff;*.aif"},
			{DisplayName: "Video", Pattern: "*.mp4;*.mov;*.mkv;*.webm;*.m4v;*.avi"},
		},
	})
}

func (dialogs) OpenScrubFiles(ctx context.Context) ([]string, error) {
	return wr.OpenMultipleFilesDialog(ctx, wr.OpenDialogOptions{
		Title: i18n.T("en", "dialog.scrub.title", nil),
		Filters: []wr.FileFilter{
			{DisplayName: "Photos and video", Pattern: "*.jpg;*.jpeg;*.png;*.webp;*.heic;*.heif;*.avif;*.mp4;*.mov;*.mkv;*.webm;*.m4v;*.avi;*.wav;*.mp3;*.m4a;*.aac;*.flac;*.ogg;*.aiff;*.aif"},
			{DisplayName: "Photos", Pattern: "*.jpg;*.jpeg;*.png;*.webp;*.heic;*.heif;*.avif"},
			{DisplayName: "Video and audio", Pattern: "*.mp4;*.mov;*.mkv;*.webm;*.m4v;*.avi;*.wav;*.mp3;*.m4a;*.aac;*.flac;*.ogg;*.aiff;*.aif"},
		},
	})
}

func (dialogs) SaveMedia(ctx context.Context, name string) (string, error) {
	return wr.SaveFileDialog(ctx, wr.SaveDialogOptions{
		Title:           i18n.T("en", "dialog.save.title", nil),
		DefaultFilename: name,
		Filters: []wr.FileFilter{
			{DisplayName: "Media", Pattern: "*.mp4;*.mov;*.mkv;*.webm;*.m4v;*.wav;*.mp3;*.m4a;*.flac;*.ogg"},
			{DisplayName: "Audio", Pattern: "*.wav;*.mp3;*.m4a;*.flac;*.ogg"},
			{DisplayName: "Video", Pattern: "*.mp4;*.mov;*.mkv;*.webm"},
		},
	})
}

func (dialogs) SaveLogs(ctx context.Context, name string) (string, error) {
	return wr.SaveFileDialog(ctx, wr.SaveDialogOptions{
		Title:           "Export logs",
		DefaultFilename: name,
		Filters:         []wr.FileFilter{{DisplayName: "Zip", Pattern: "*.zip"}},
	})
}

type appCtx struct {
	mu  sync.Mutex
	ctx context.Context
}

func (a *appCtx) set(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.mu.Unlock()
}

func (a *appCtx) get() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

type events struct{ app *appCtx }

func (e *events) Progress(p pipeline.Progress) {
	wr.EventsEmit(e.app.get(), "noppler:progress", p)
}

func (e *events) LogsUpdated(tail string) {
	wr.EventsEmit(e.app.get(), "noppler:logs", tail)
}

type logPublisher struct {
	ev    *events
	dir   string
	mu    sync.Mutex
	timer *time.Timer
}

func (p *logPublisher) schedule() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(250*time.Millisecond, func() {
		text, err := applog.ReadTail(p.dir, applog.DefaultTailBytes)
		if err != nil {
			return
		}
		p.ev.LogsUpdated(text)
	})
}

func main() {
	home, _ := os.UserHomeDir()
	_ = os.MkdirAll(paths.StateDir(os.Getenv, ""), 0o750)

	holder := &appCtx{}
	ev := &events{app: holder}
	logDir := paths.LogDir(os.Getenv, "")
	logPolicy := applog.LoadPolicy(paths.ConfigDir(os.Getenv))
	pub := &logPublisher{ev: ev, dir: logDir}
	logger, err := applog.Setup(applog.Options{
		Dir:     logDir,
		Level:   slog.LevelInfo,
		Policy:  logPolicy,
		OnWrite: pub.schedule,
	})
	if err != nil {
		log.Printf("applog: %v", err)
	} else {
		defer logger.Close()
	}

	frontend, err := fs.Sub(assets, "assets/build/browser")
	if err != nil {
		log.Fatal(err)
	}

	service := desktop.New(filepath.Join(home, ".noppler"), desktop.Dependencies{
		Context: holder.get,
		Dialogs: dialogs{},
		Events:  ev,
		Version: version,
	})

	err = wails.Run(&options.App{
		Title:            fmt.Sprintf("noppler · %s", version),
		Width:            1100,
		Height:           760,
		MinWidth:         880,
		MinHeight:        600,
		BackgroundColour: options.NewRGB(12, 12, 11),
		// Without Mac options, Wails leaves zoomable=false and greys out the
		// traffic-light zoom/fullscreen button.
		Mac: &mac.Options{},
		AssetServer: &assetserver.Options{
			Assets:     frontend,
			Handler:    desktop.MediaHandler(service),
			Middleware: security,
		},
		OnStartup: func(ctx context.Context) {
			holder.set(ctx)
			applyDockIcon(dockIcon)
		},
		Bind: []interface{}{service},
	})
	if err != nil {
		log.Fatal(err)
	}
}

func security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self'; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
