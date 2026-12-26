//go:build darwin

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type darwinRunner struct {
	cfg Config
}

func newPlatformRunner(cfg Config) (Runner, error) {
	if cfg.WorkspaceDir == "" {
		return nil, errors.New("WorkspaceDir is required")
	}
	absWork, err := filepath.Abs(cfg.WorkspaceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace dir: %w", err)
	}
	cfg.WorkspaceDir = filepath.Clean(absWork)
	return &darwinRunner{cfg: cfg}, nil
}

func (r *darwinRunner) WrapCommand(cmd []string) (*exec.Cmd, func(), error) {
	if len(cmd) == 0 {
		return nil, nil, errors.New("command cannot be empty")
	}

	profile, err := r.buildSeatbeltProfile()
	if err != nil {
		return nil, nil, err
	}

	tmpFile, err := os.CreateTemp("", "chronobox-seatbelt-*.sb")
	if err != nil {
		return nil, nil, fmt.Errorf("create seatbelt profile: %w", err)
	}
	profilePath := tmpFile.Name()
	if _, err := tmpFile.WriteString(profile); err != nil {
		tmpFile.Close()
		os.Remove(profilePath)
		return nil, nil, fmt.Errorf("write seatbelt profile: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		os.Remove(profilePath)
		return nil, nil, fmt.Errorf("close seatbelt profile: %w", err)
	}

	cleanup := func() {
		_ = os.Remove(profilePath)
	}

	args := append([]string{"-f", profilePath}, cmd...)
	execCmd := exec.Command("sandbox-exec", args...)
	execCmd.Dir = r.cfg.WorkspaceDir
	if len(r.cfg.ExtraEnv) > 0 {
		execCmd.Env = append(os.Environ(), r.cfg.ExtraEnv...)
	}

	return execCmd, cleanup, nil
}

func (r *darwinRunner) buildSeatbeltProfile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}

	chronoboxDir := filepath.Join(home, ".chronobox")

	rwPaths := uniqueResolvedPaths(
		r.cfg.WorkspaceDir,
		"/tmp",
		"/private/tmp",
		chronoboxDir,
	)

	denyReadPaths := uniqueResolvedPaths(
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".aws"),
		filepath.Join(home, ".gnupg"),
	)

	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	b.WriteString("(deny file-write*)\n")

	// Allow writes to standard device nodes needed by interactive shells and PTYs.
	b.WriteString("(allow file-write*\n")
	b.WriteString("    (literal \"/dev/null\")\n")
	b.WriteString("    (literal \"/dev/zero\")\n")
	b.WriteString("    (literal \"/dev/tty\")\n")
	b.WriteString("    (literal \"/dev/ptmx\")\n")
	b.WriteString("    (regex #\"^/dev/ttys[0-9]+$\")\n")
	for _, p := range rwPaths {
		b.WriteString(fmt.Sprintf("    (subpath %q)\n", p))
	}
	b.WriteString(")\n")

	// Explicitly deny reads to sensitive credential directories.
	b.WriteString("(deny file-read*\n")
	for _, p := range denyReadPaths {
		b.WriteString(fmt.Sprintf("    (subpath %q)\n", p))
	}
	b.WriteString(")\n")

	if !r.cfg.AllowNet {
		b.WriteString("(deny network-outbound)\n")
		b.WriteString("(allow network-outbound (remote unix))\n")
	}

	return b.String(), nil
}

func uniqueResolvedPaths(paths ...string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; !ok {
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			resolved = filepath.Clean(resolved)
			if _, ok := seen[resolved]; !ok {
				seen[resolved] = struct{}{}
				out = append(out, resolved)
			}
		}
	}
	return out
}
