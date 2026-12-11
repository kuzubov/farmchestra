package config

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// FileName is the name of the config file.
const FileName = "config.yaml"

//go:embed default.yaml
var defaultConfig string

// Locate finds the config file for a program in exeDir:
//  1. config.yaml next to the program (portable copy, Scoop, development);
//  2. config.yaml one folder up (development: programs in dist/);
//  3. the per-user file: %LOCALAPPDATA%\Farmchestra\config.yaml on Windows,
//     $XDG_CONFIG_HOME/farmchestra/config.yaml (~/.config/...) elsewhere.
//
// The third one may not exist yet: EnsureDefault makes it.
func Locate(exeDir string) string {
	for _, p := range []string{
		filepath.Join(exeDir, FileName),
		filepath.Join(filepath.Dir(exeDir), FileName),
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(UserDir(), FileName)
}

// UserDir is the per-user folder of the config file and, by default, of the
// data folder.
func UserDir() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Farmchestra")
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		if runtime.GOOS == "windows" {
			return filepath.Join(d, "Farmchestra")
		}
		return filepath.Join(d, "farmchestra")
	}
	return "."
}

// EnsureDefault writes the default config file at path when there is none:
// the data folder is a "data" folder next to it. It reports whether a file was
// written.
func EnsureDefault(path string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	text := strings.ReplaceAll(defaultConfig, "\r\n", "\n")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}
