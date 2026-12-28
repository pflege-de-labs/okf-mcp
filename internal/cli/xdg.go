package cli

import (
	"os"
	"path/filepath"
	"runtime"
)

// configHome returns the XDG base directory for user configuration.
func configHome() string {
	return xdgDir("XDG_CONFIG_HOME", ".config", os.UserConfigDir, ".")
}

// cacheHome returns the XDG base directory for user caches.
func cacheHome() string {
	return xdgDir("XDG_CACHE_HOME", ".cache", os.UserCacheDir, os.TempDir())
}

// xdgDir resolves an XDG base directory. os.UserConfigDir and os.UserCacheDir
// ignore XDG_* on macOS, which would hide the variables from users who set them.
func xdgDir(env, homeSubdir string, platformDir func() (string, error), fallback string) string {
	if runtime.GOOS == "windows" {
		if dir, err := platformDir(); err == nil {
			return dir
		}
		return fallback
	}

	// The spec says to ignore relative paths.
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, homeSubdir)
	}
	return fallback
}
