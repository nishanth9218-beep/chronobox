package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxAllowsWorkspaceWriteAndDeniesSecrets(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	// Create a mock ~/.ssh/id_rsa file that must be unreadable inside the sandbox.
	sshDir := filepath.Join(homeDir, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}
	secretFile := filepath.Join(sshDir, "id_rsa")
	if err := os.WriteFile(secretFile, []byte("TOP-SECRET-KEY\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	// Create a mock outside-workspace file to verify writes outside workspace are blocked.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.txt")

	workspace := t.TempDir()
	runner, err := NewRunner(Config{
		WorkspaceDir: workspace,
		AllowNet:     false,
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}

	// 1. Verify sandboxed command CAN write inside WorkspaceDir.
	targetFile := filepath.Join(workspace, "allowed.txt")
	cmd, cleanup, err := runner.WrapCommand([]string{"sh", "-c", "echo 'inside workspace' > " + targetFile})
	if err != nil {
		t.Fatalf("WrapCommand write: %v", err)
	}
	out, err := cmd.CombinedOutput()
	cleanup()
	if err != nil {
		t.Fatalf("expected workspace write to succeed, got err=%v output=%s", err, string(out))
	}
	got, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if strings.TrimSpace(string(got)) != "inside workspace" {
		t.Errorf("unexpected file content: %q", string(got))
	}

	// 2. Verify sandboxed command FAILS when attempting to read ~/.ssh/id_rsa.
	readCmd, readCleanup, err := runner.WrapCommand([]string{"cat", secretFile})
	if err != nil {
		t.Fatalf("WrapCommand read secret: %v", err)
	}
	readOut, readErr := readCmd.CombinedOutput()
	readCleanup()
	if readErr == nil {
		t.Fatalf("expected reading %s to fail inside sandbox, but it succeeded with output: %q", secretFile, string(readOut))
	}
	if strings.Contains(string(readOut), "TOP-SECRET-KEY") {
		t.Fatalf("secret leaked in output: %q", string(readOut))
	}

	// 3. Verify sandboxed command FAILS when attempting to write outside WorkspaceDir.
	writeOutCmd, writeOutCleanup, err := runner.WrapCommand([]string{"sh", "-c", "echo 'escape' > " + outsideFile})
	if err != nil {
		t.Fatalf("WrapCommand outside write: %v", err)
	}
	_, writeOutErr := writeOutCmd.CombinedOutput()
	writeOutCleanup()
	if writeOutErr == nil {
		t.Fatalf("expected writing outside workspace (%s) to fail, but it succeeded", outsideFile)
	}
}
