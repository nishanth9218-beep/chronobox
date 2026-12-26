package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Manager manages a bare shadow Git repository for sub-second workspace snapshots
// and rollbacks without modifying the target workspace's .git directory.
type Manager struct {
	WorkspaceDir string
	ShadowDir    string
	ProjectHash  string
}

// NewManager creates a Manager for workspaceDir, storing shadow snapshots under
// ~/.chronobox/snapshots/<sha256-of-abs-workspace>.
func NewManager(workspaceDir string) (*Manager, error) {
	absWork, err := filepath.Abs(workspaceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace path: %w", err)
	}
	absWork = filepath.Clean(absWork)

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}

	sum := sha256.Sum256([]byte(absWork))
	hash := hex.EncodeToString(sum[:])
	shadowDir := filepath.Join(home, ".chronobox", "snapshots", hash)

	return &Manager{
		WorkspaceDir: absWork,
		ShadowDir:    shadowDir,
		ProjectHash:  hash,
	}, nil
}

// Init initializes the bare shadow Git repository if missing and configures it
// to ignore .git/ in the working tree.
func (m *Manager) Init() error {
	if err := os.MkdirAll(filepath.Dir(m.ShadowDir), 0o755); err != nil {
		return fmt.Errorf("create snapshots parent dir: %w", err)
	}

	headFile := filepath.Join(m.ShadowDir, "HEAD")
	if _, err := os.Stat(headFile); errors.Is(err, os.ErrNotExist) {
		if _, err := m.runGitNoWorkTree("init", "--bare", m.ShadowDir); err != nil {
			return fmt.Errorf("init bare shadow repo: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("stat shadow HEAD: %w", err)
	}

	// Ensure git commit-tree works even in environments without global git identity.
	if _, err := m.runGitNoWorkTree("--git-dir", m.ShadowDir, "config", "user.name", "chronobox"); err != nil {
		return fmt.Errorf("configure git user.name: %w", err)
	}
	if _, err := m.runGitNoWorkTree("--git-dir", m.ShadowDir, "config", "user.email", "chronobox@local"); err != nil {
		return fmt.Errorf("configure git user.email: %w", err)
	}

	// Configure info/exclude to strictly ignore .git/ in the target workspace.
	infoDir := filepath.Join(m.ShadowDir, "info")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		return fmt.Errorf("create shadow info dir: %w", err)
	}
	excludePath := filepath.Join(infoDir, "exclude")
	excludeContent := ".git\n.git/\n"
	if err := os.WriteFile(excludePath, []byte(excludeContent), 0o644); err != nil {
		return fmt.Errorf("write shadow exclude file: %w", err)
	}

	return nil
}

// TakeSnapshot stages all workspace changes into the shadow index, writes a tree,
// creates a commit object with label, and returns the commit hash.
func (m *Manager) TakeSnapshot(label string) (string, error) {
	if label == "" {
		label = "snapshot"
	}

	if _, err := m.runGit("add", "-A"); err != nil {
		return "", fmt.Errorf("git add -A: %w", err)
	}

	treeOut, err := m.runGit("write-tree")
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	treeHash := strings.TrimSpace(treeOut)

	args := []string{"commit-tree", treeHash}
	if parent, err := m.headHash(); err == nil && parent != "" {
		args = append(args, "-p", parent)
	}
	args = append(args, "-m", label)

	commitOut, err := m.runGit(args...)
	if err != nil {
		return "", fmt.Errorf("git commit-tree: %w", err)
	}
	commitHash := strings.TrimSpace(commitOut)

	if _, err := m.runGit("update-ref", "HEAD", commitHash); err != nil {
		return "", fmt.Errorf("git update-ref HEAD: %w", err)
	}

	return commitHash, nil
}

// Diff returns a unified diff between two snapshot hashes.
func (m *Manager) Diff(hashA, hashB string) (string, error) {
	out, err := m.runGit("diff", "--no-color", hashA, hashB)
	if err != nil {
		return "", fmt.Errorf("git diff %s %s: %w", hashA, hashB, err)
	}
	return out, nil
}

// Rollback restores the workspace to the exact state of snapshot hash without
// touching .git/ in the target workspace.
func (m *Manager) Rollback(hash string) error {
	if hash == "" {
		return errors.New("rollback hash cannot be empty")
	}

	if _, err := m.runGit("read-tree", "--reset", "-u", hash); err != nil {
		return fmt.Errorf("git read-tree --reset -u %s: %w", hash, err)
	}

	if _, err := m.runGit("clean", "-fd", "-e", ".git"); err != nil {
		return fmt.Errorf("git clean -fd: %w", err)
	}

	if _, err := m.runGit("update-ref", "HEAD", hash); err != nil {
		return fmt.Errorf("git update-ref HEAD: %w", err)
	}

	return nil
}

func (m *Manager) headHash() (string, error) {
	out, err := m.runGit("rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (m *Manager) runGit(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = m.WorkspaceDir
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+m.ShadowDir,
		"GIT_WORK_TREE="+m.WorkspaceDir,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func (m *Manager) runGitNoWorkTree(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
