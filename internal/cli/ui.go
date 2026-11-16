package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
)

func uiCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "ui",
		Short: "Launch the desktop UI",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := resolveDesktop()
			if err != nil {
				return err
			}
			child := exec.CommandContext(cmd.Context(), path)
			child.Env = os.Environ()
			if err := child.Start(); err != nil {
				return err
			}
			if err := child.Process.Release(); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Opened noppler desktop.")
			return err
		},
	}
}

func resolveDesktop() (string, error) {
	if p := os.Getenv("NOPPLER_DESKTOP_BIN"); p != "" {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
		return "", fmt.Errorf("NOPPLER_DESKTOP_BIN=%q not found", p)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	home, _ := os.UserHomeDir()
	return desktopExecutable(filepath.Dir(exe), home, runtime.GOOS)
}

func desktopExecutable(binDir, home, goos string) (string, error) {
	var names []string
	switch goos {
	case "darwin":
		appInstall := os.Getenv("NOPPLER_APP_INSTALL_DIR")
		if appInstall == "" && home != "" {
			appInstall = filepath.Join(home, "Applications")
		}
		names = []string{
			filepath.Join(binDir, "noppler.app", "Contents", "MacOS", "noppler-desktop"),
			filepath.Join(binDir, "..", "MacOS", "noppler-desktop"),
		}
		if appInstall != "" {
			names = append(names, filepath.Join(appInstall, "noppler.app", "Contents", "MacOS", "noppler-desktop"))
		}
		names = append(names, "/Applications/noppler.app/Contents/MacOS/noppler-desktop")
		if home != "" {
			names = append(names, filepath.Join(home, "Applications", "noppler.app", "Contents", "MacOS", "noppler-desktop"))
		}
		// Dev checkout next to CLI when run from repo bin/.
		names = append(names, "bin/noppler.app/Contents/MacOS/noppler-desktop")
	case "windows":
		names = []string{
			filepath.Join(binDir, "noppler-desktop.exe"),
		}
	default:
		names = []string{
			filepath.Join(binDir, "noppler-desktop"),
		}
	}
	for _, path := range names {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	if p, err := exec.LookPath("noppler-desktop"); err == nil {
		return p, nil
	}
	return "", errors.New("desktop UI not found; install with ./scripts/build/build-with-docker.sh --desktop --install (or set NOPPLER_DESKTOP_BIN)")
}
