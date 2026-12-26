package trace

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTraceStoreLifecycle(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	store, err := OpenDefault()
	if err != nil {
		t.Fatalf("OpenDefault: %v", err)
	}
	defer store.Close()

	dbPath := filepath.Join(homeDir, ".chronobox", "traces.db")
	_ = dbPath

	sess1, err := store.StartSession("sess-1", "/tmp/ws1")
	if err != nil {
		t.Fatalf("StartSession 1: %v", err)
	}
	if sess1.ID != "sess-1" || sess1.Workspace != "/tmp/ws1" {
		t.Fatalf("unexpected session 1: %+v", sess1)
	}

	// Ensure distinct timestamps for ordering.
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Second)
	t2 := t0.Add(4 * time.Second)

	// Log out of order by timestamp to verify chronological retrieval.
	if _, err := store.LogEvent(Event{
		SessionID:    sess1.ID,
		Timestamp:    t2,
		Command:      "rm -rf build",
		Decision:     "DENY",
		SnapshotHash: "hash-2",
		DiffSummary:  "0 files changed",
	}); err != nil {
		t.Fatalf("LogEvent t2: %v", err)
	}
	if _, err := store.LogEvent(Event{
		SessionID:    sess1.ID,
		Timestamp:    t0,
		Command:      "git status",
		Decision:     "ALLOW",
		SnapshotHash: "hash-0",
		DiffSummary:  "initial",
	}); err != nil {
		t.Fatalf("LogEvent t0: %v", err)
	}
	if _, err := store.LogEvent(Event{
		SessionID:    sess1.ID,
		Timestamp:    t1,
		Command:      "touch main.go",
		Decision:     "ALLOW",
		SnapshotHash: "hash-1",
		DiffSummary:  "+1 file",
	}); err != nil {
		t.Fatalf("LogEvent t1: %v", err)
	}

	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "sess-1" {
		t.Fatalf("unexpected sessions list: %+v", sessions)
	}

	events, err := store.GetSessionEvents("sess-1")
	if err != nil {
		t.Fatalf("GetSessionEvents: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}
	wantCmds := []string{"git status", "touch main.go", "rm -rf build"}
	for i, want := range wantCmds {
		if events[i].Command != want {
			t.Errorf("event[%d].Command = %q, want %q", i, events[i].Command, want)
		}
	}
}
