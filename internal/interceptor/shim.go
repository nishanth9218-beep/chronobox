package interceptor

import (
	"fmt"
	"os"
	"path/filepath"
)

// DefaultShimmedBinaries lists dangerous commands wrapped by chronobox-shim.
var DefaultShimmedBinaries = []string{
	"rm",
	"git",
	"chmod",
	"curl",
	"wget",
}

// PrepareShimDir creates a temporary directory populated with symlinks to
// shimBinaryPath for each binary in binaries. It returns the directory path
// and a cleanup function.
func PrepareShimDir(shimBinaryPath string, binaries []string) (string, func(), error) {
	if len(binaries) == 0 {
		binaries = DefaultShimmedBinaries
	}
	absShim, err := filepath.Abs(shimBinaryPath)
	if err != nil {
		return "", nil, fmt.Errorf("resolve shim binary path: %w", err)
	}
	if _, err := os.Stat(absShim); err != nil {
		return "", nil, fmt.Errorf("stat shim binary %s: %w", absShim, err)
	}

	dir, err := os.MkdirTemp("", "chronobox-shim-*")
	if err != nil {
		return "", nil, fmt.Errorf("create shim temp dir: %w", err)
	}
	cleanup := func() {
		_ = os.RemoveAll(dir)
	}

	for _, name := range binaries {
		linkPath := filepath.Join(dir, name)
		if err := os.Symlink(absShim, linkPath); err != nil {
			cleanup()
			return "", nil, fmt.Errorf("symlink %s -> %s: %w", linkPath, absShim, err)
		}
	}

	return dir, cleanup, nil
}
