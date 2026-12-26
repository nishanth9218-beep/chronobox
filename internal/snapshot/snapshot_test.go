package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotLifecycleAndRollback(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	workspace := t.TempDir()

	// Create a mock .git directory in the workspace to verify it is never touched.
	gitDir := filepath.Join(workspace, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	gitHeadPath := filepath.Join(gitDir, "HEAD")
	const originalGitHead = "ref: refs/heads/custom-unmodified\n"
	if err := os.WriteFile(gitHeadPath, []byte(originalGitHead), 0o644); err != nil {
		t.Fatalf("write .git/HEAD: %v", err)
	}

	// Create initial workspace files.
	fileA := filepath.Join(workspace, "a.txt")
	fileB := filepath.Join(workspace, "b.txt")
	if err := os.WriteFile(fileA, []byte("hello world\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("keep me\n"), 0o644); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}

	mgr, err := NewManager(workspace)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if !strings.HasPrefix(mgr.ShadowDir, filepath.Join(homeDir, ".chronobox", "snapshots")) {
		t.Fatalf("unexpected shadow dir: %s", mgr.ShadowDir)
	}
	if err := mgr.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	snap1, err := mgr.TakeSnapshot("initial")
	if err != nil {
		t.Fatalf("TakeSnapshot initial: %v", err)
	}
	if snap1 == "" {
		t.Fatal("expected non-empty snapshot hash")
	}

	// Mutate workspace: modify a.txt, delete b.txt, create c.txt.
	if err := os.WriteFile(fileA, []byte("modified world\n"), 0o644); err != nil {
		t.Fatalf("modify a.txt: %v", err)
	}
	if err := os.Remove(fileB); err != nil {
		t.Fatalf("remove b.txt: %v", err)
	}
	fileC := filepath.Join(workspace, "c.txt")
	if err := os.WriteFile(fileC, []byte("new file\n"), 0o644); err != nil {
		t.Fatalf("write c.txt: %v", err)
	}

	snap2, err := mgr.TakeSnapshot("after mutations")
	if err != nil {
		t.Fatalf("TakeSnapshot second: %v", err)
	}
	if snap2 == snap1 {
		t.Fatalf("expected different snapshot hash after mutations, got %s", snap2)
	}

	// Verify Diff between snap1 and snap2.
	diff, err := mgr.Diff(snap1, snap2)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	for _, expected := range []string{"a.txt", "b.txt", "c.txt", "-hello world", "+modified world", "+new file"} {
		if !strings.Contains(diff, expected) {
			t.Errorf("diff missing %q:\n%s", expected, diff)
		}
	}

	// Rollback to snap1.
	if err := mgr.Rollback(snap1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	// Verify exact file restoration.
	gotA, err := os.ReadFile(fileA)
	if err != nil {
		t.Fatalf("read a.txt after rollback: %v", err)
	}
	if string(gotA) != "hello world\n" {
		t.Errorf("a.txt = %q, want %q", string(gotA), "hello world\n")
	}

	gotB, err := os.ReadFile(fileB)
	if err != nil {
		t.Fatalf("read b.txt after rollback: %v", err)
	}
	if string(gotB) != "keep me\n" {
		t.Errorf("b.txt = %q, want %q", string(gotB), "keep me\n")
	}

	if _, err := os.Stat(fileC); !os.IsNotExist(err) {
		t.Errorf("expected c.txt to be removed after rollback, got err=%v", err)
	}

	// Verify .git/ was untouched.
	gotGitHead, err := os.ReadFile(gitHeadPath)
	if err != nil {
		t.Fatalf("read .git/HEAD after rollback: %v", err)
	}
	if string(gotGitHead) != originalGitHead {
		t.Errorf(".git/HEAD modified! got %q, want %q", string(gotGitHead), originalGitHead)
	}
}
