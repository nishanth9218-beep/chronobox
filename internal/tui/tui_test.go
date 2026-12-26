package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nishanth9218-beep/chronobox/internal/interceptor"
)

func TestModelWindowResizeAndSplitRatio(t *testing.T) {
	m := NewModel(Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	got := updated.(Model)

	if got.LeftWidth != 65 || got.RightWidth != 35 {
		t.Fatalf("expected 65/35 split for width 100, got %d/%d", got.LeftWidth, got.RightWidth)
	}
}

func TestModelApprovalModalAllowDenyRollback(t *testing.T) {
	var rolledBackTo string
	m := NewModel(Config{
		RollbackFn: func(hash string) error {
			rolledBackTo = hash
			return nil
		},
	})

	// Seed timeline with an existing snapshot.
	updated, _ := m.Update(TimelineEventMsg(TimelineItem{
		Timestamp:    time.Now(),
		Command:      "initial",
		Decision:     "ALLOW",
		SnapshotHash: "abcdef123456",
	}))
	m = updated.(Model)

	// 1. Test ALLOW transition.
	respCh := make(chan interceptor.Action, 1)
	updated, _ = m.Update(AskMsg(interceptor.ApprovalRequest{
		FullCommand: "rm -rf build",
		Reason:      "Recursive forced deletion",
		ResponseCh:  respCh,
	}))
	m = updated.(Model)
	if m.PendingAsk == nil {
		t.Fatal("expected PendingAsk to be set")
	}
	if !strings.Contains(m.View(), "DESTRUCTIVE COMMAND INTERCEPTED") {
		t.Fatal("expected modal overlay in View()")
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = updated.(Model)
	if got := <-respCh; got != interceptor.ActionAllow {
		t.Fatalf("expected ALLOW, got %s", got)
	}
	if m.PendingAsk != nil {
		t.Fatal("expected PendingAsk to clear after decision")
	}

	// 2. Test DENY transition.
	respCh2 := make(chan interceptor.Action, 1)
	updated, _ = m.Update(AskMsg(interceptor.ApprovalRequest{
		FullCommand: "git push --force",
		Reason:      "Force push",
		ResponseCh:  respCh2,
	}))
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(Model)
	if got := <-respCh2; got != interceptor.ActionDeny {
		t.Fatalf("expected DENY, got %s", got)
	}

	// 3. Test ROLLBACK transition from modal.
	respCh3 := make(chan interceptor.Action, 1)
	updated, _ = m.Update(AskMsg(interceptor.ApprovalRequest{
		FullCommand: "rm -rf src",
		Reason:      "Recursive forced deletion",
		ResponseCh:  respCh3,
	}))
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)
	if got := <-respCh3; got != interceptor.ActionRollback {
		t.Fatalf("expected ROLLBACK, got %s", got)
	}
	if rolledBackTo != "abcdef123456" {
		t.Fatalf("expected rollback to abcdef123456, got %q", rolledBackTo)
	}
}

func TestModelTimelineNavigationAndRollback(t *testing.T) {
	var rolledBackTo string
	m := NewModel(Config{
		RollbackFn: func(hash string) error {
			rolledBackTo = hash
			return nil
		},
	})

	updated, _ := m.Update(TimelineEventMsg(TimelineItem{
		Timestamp:    time.Now(),
		Command:      "snap-1",
		Decision:     "ALLOW",
		SnapshotHash: "hash-1111",
	}))
	m = updated.(Model)
	updated, _ = m.Update(TimelineEventMsg(TimelineItem{
		Timestamp:    time.Now(),
		Command:      "snap-2",
		Decision:     "ALLOW",
		SnapshotHash: "hash-2222",
	}))
	m = updated.(Model)

	// Switch focus to right pane, move up to snap-1, press r.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)

	if rolledBackTo != "hash-1111" {
		t.Fatalf("expected rollback to hash-1111, got %q", rolledBackTo)
	}
}
