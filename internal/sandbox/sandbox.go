package sandbox

import "os/exec"

// Config configures the OS-level sandbox for an agent command.
type Config struct {
	WorkspaceDir string
	AllowNet     bool
	ExtraEnv     []string
}

// Runner wraps a command with OS-level filesystem and network isolation.
type Runner interface {
	// WrapCommand returns an *exec.Cmd configured to run cmd inside the sandbox,
	// along with a cleanup function that removes any temporary profile files.
	WrapCommand(cmd []string) (*exec.Cmd, func(), error)
}

// NewRunner returns the platform-specific sandbox Runner for cfg.
func NewRunner(cfg Config) (Runner, error) {
	return newPlatformRunner(cfg)
}
