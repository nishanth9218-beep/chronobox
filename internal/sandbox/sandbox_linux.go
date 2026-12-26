//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type linuxRunner struct {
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
	return &linuxRunner{cfg: cfg}, nil
}

func (r *linuxRunner) WrapCommand(cmd []string) (*exec.Cmd, func(), error) {
	if len(cmd) == 0 {
		return nil, nil, errors.New("command cannot be empty")
	}

	args := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", r.cfg.WorkspaceDir, r.cfg.WorkspaceDir,
	}

	if home, err := os.UserHomeDir(); err == nil {
		chronoboxDir := filepath.Join(home, ".chronobox")
		if info, err := os.Stat(chronoboxDir); err == nil && info.IsDir() {
			args = append(args, "--bind", chronoboxDir, chronoboxDir)
		}
		for _, secretDir := range []string{".ssh", ".aws", ".gnupg"} {
			p := filepath.Join(home, secretDir)
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				args = append(args, "--tmpfs", p)
			}
		}
	}

	if !r.cfg.AllowNet {
		args = append(args, "--unshare-net")
	}

	args = append(args, "--")
	args = append(args, cmd...)

	execCmd := exec.Command("bwrap", args...)
	execCmd.Dir = r.cfg.WorkspaceDir
	if len(r.cfg.ExtraEnv) > 0 {
		execCmd.Env = append(os.Environ(), r.cfg.ExtraEnv...)
	}

	return execCmd, func() {}, nil
}
