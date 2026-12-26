package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/creack/pty"
	"github.com/nishanth9218-beep/chronobox/internal/interceptor"
)

// TimelineItem represents an entry in the right-hand timeline pane.
type TimelineItem struct {
	Timestamp    time.Time
	Command      string
	Decision     string
	SnapshotHash string
}

// PTYOutputMsg delivers raw bytes read from the child PTY.
type PTYOutputMsg []byte

// PTYExitMsg signals that the sandboxed child process has exited.
type PTYExitMsg struct {
	Err error
}

// TimelineEventMsg appends a new snapshot or intercepted command to the timeline.
type TimelineEventMsg TimelineItem

// AskMsg delivers an ASK approval request from the interceptor server.
type AskMsg interceptor.ApprovalRequest

// RollbackFunc restores the workspace to the given snapshot hash.
type RollbackFunc func(hash string) error

// Config configures the split-pane TUI model.
type Config struct {
	PTYFile    *os.File
	AskCh      <-chan interceptor.ApprovalRequest
	TimelineCh <-chan TimelineItem
	RollbackFn RollbackFunc
}

// Model is the Bubble Tea state machine for Chronobox's split-pane UI.
type Model struct {
	Width       int
	Height      int
	LeftWidth   int
	RightWidth  int
	PTYFile     *os.File
	AskCh       <-chan interceptor.ApprovalRequest
	TimelineCh  <-chan TimelineItem
	RollbackFn  RollbackFunc
	PTYLines    []string
	Timeline    []TimelineItem
	SelectedIdx int
	FocusRight  bool
	PendingAsk  *interceptor.ApprovalRequest
	StatusMsg   string
	Exited      bool
	ExitErr     error
}

// NewModel constructs a new TUI Model from cfg.
func NewModel(cfg Config) Model {
	return Model{
		Width:      120,
		Height:     36,
		LeftWidth:  78,
		RightWidth: 42,
		PTYFile:    cfg.PTYFile,
		AskCh:      cfg.AskCh,
		TimelineCh: cfg.TimelineCh,
		RollbackFn: cfg.RollbackFn,
		PTYLines:   []string{""},
	}
}

func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.AskCh != nil {
		cmds = append(cmds, waitForAsk(m.AskCh))
	}
	if m.TimelineCh != nil {
		cmds = append(cmds, waitForTimeline(m.TimelineCh))
	}
	return tea.Batch(cmds...)
}

func waitForAsk(ch <-chan interceptor.ApprovalRequest) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return nil
		}
		return AskMsg(req)
	}
}

func waitForTimeline(ch <-chan TimelineItem) tea.Cmd {
	return func() tea.Msg {
		item, ok := <-ch
		if !ok {
			return nil
		}
		return TimelineEventMsg(item)
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.Width = msg.Width
		m.Height = msg.Height
		if m.Width < 20 {
			m.Width = 20
		}
		if m.Height < 10 {
			m.Height = 10
		}
		m.LeftWidth = int(float64(m.Width) * 0.65)
		m.RightWidth = m.Width - m.LeftWidth
		if m.PTYFile != nil {
			rows := uint16(maxInt(m.Height-4, 4))
			cols := uint16(maxInt(m.LeftWidth-4, 10))
			_ = pty.Setsize(m.PTYFile, &pty.Winsize{Rows: rows, Cols: cols})
		}
		return m, nil

	case AskMsg:
		req := interceptor.ApprovalRequest(msg)
		m.PendingAsk = &req
		return m, nil

	case TimelineEventMsg:
		item := TimelineItem(msg)
		m.Timeline = append(m.Timeline, item)
		m.SelectedIdx = len(m.Timeline) - 1
		if m.TimelineCh != nil {
			return m, waitForTimeline(m.TimelineCh)
		}
		return m, nil

	case PTYOutputMsg:
		m.appendPTYOutput(string(msg))
		return m, nil

	case PTYExitMsg:
		m.Exited = true
		m.ExitErr = msg.Err
		if msg.Err != nil {
			m.StatusMsg = fmt.Sprintf("Agent exited: %v", msg.Err)
		} else {
			m.StatusMsg = "Agent exited (0)"
		}
		return m, tea.Quit

	case tea.KeyMsg:
		if m.PendingAsk != nil {
			return m.handleModalKey(msg)
		}

		if msg.Type == tea.KeyCtrlQ {
			return m, tea.Quit
		}
		if msg.Type == tea.KeyTab {
			m.FocusRight = !m.FocusRight
			return m, nil
		}

		if m.FocusRight {
			return m.handleTimelineKey(msg)
		}

		if m.PTYFile != nil {
			if b := keyToBytes(msg); len(b) > 0 {
				_, _ = m.PTYFile.Write(b)
			}
		}
		return m, nil
	}

	return m, nil
}

func (m Model) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	req := m.PendingAsk
	var nextCmd tea.Cmd
	if m.AskCh != nil {
		nextCmd = waitForAsk(m.AskCh)
	}

	switch strings.ToLower(msg.String()) {
	case "a":
		req.ResponseCh <- interceptor.ActionAllow
		m.PendingAsk = nil
		m.StatusMsg = "Allowed: " + req.FullCommand
		return m, nextCmd
	case "d":
		req.ResponseCh <- interceptor.ActionDeny
		m.PendingAsk = nil
		m.StatusMsg = "Denied: " + req.FullCommand
		return m, nextCmd
	case "r":
		req.ResponseCh <- interceptor.ActionRollback
		m.PendingAsk = nil
		if hash := m.latestSnapshotHash(); hash != "" && m.RollbackFn != nil {
			if err := m.RollbackFn(hash); err != nil {
				m.StatusMsg = fmt.Sprintf("Rollback failed: %v", err)
			} else {
				m.StatusMsg = "Rolled back to " + shortHash(hash)
				m.Timeline = append(m.Timeline, TimelineItem{
					Timestamp:    time.Now(),
					Command:      "rollback -> " + shortHash(hash),
					Decision:     string(interceptor.ActionRollback),
					SnapshotHash: hash,
				})
				m.SelectedIdx = len(m.Timeline) - 1
			}
		} else {
			m.StatusMsg = "Rollback requested (no previous snapshot)"
		}
		return m, nextCmd
	}
	return m, nil
}

func (m Model) handleTimelineKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "up", "k":
		if m.SelectedIdx > 0 {
			m.SelectedIdx--
		}
	case "down", "j":
		if m.SelectedIdx < len(m.Timeline)-1 {
			m.SelectedIdx++
		}
	case "r":
		if len(m.Timeline) > 0 && m.SelectedIdx >= 0 && m.SelectedIdx < len(m.Timeline) {
			item := m.Timeline[m.SelectedIdx]
			if item.SnapshotHash != "" && m.RollbackFn != nil {
				if err := m.RollbackFn(item.SnapshotHash); err != nil {
					m.StatusMsg = fmt.Sprintf("Rollback failed: %v", err)
				} else {
					m.StatusMsg = "Rolled back to " + shortHash(item.SnapshotHash)
					m.Timeline = append(m.Timeline, TimelineItem{
						Timestamp:    time.Now(),
						Command:      "rollback -> " + shortHash(item.SnapshotHash),
						Decision:     string(interceptor.ActionRollback),
						SnapshotHash: item.SnapshotHash,
					})
					m.SelectedIdx = len(m.Timeline) - 1
				}
			}
		}
	}
	return m, nil
}

func (m *Model) appendPTYOutput(chunk string) {
	normalized := strings.ReplaceAll(chunk, "\r\n", "\n")
	parts := strings.Split(normalized, "\n")
	if len(m.PTYLines) == 0 {
		m.PTYLines = []string{""}
	}
	m.PTYLines[len(m.PTYLines)-1] += parts[0]
	if len(parts) > 1 {
		m.PTYLines = append(m.PTYLines, parts[1:]...)
	}
	const maxLines = 500
	if len(m.PTYLines) > maxLines {
		m.PTYLines = m.PTYLines[len(m.PTYLines)-maxLines:]
	}
}

func (m Model) latestSnapshotHash() string {
	for i := len(m.Timeline) - 1; i >= 0; i-- {
		if m.Timeline[i].SnapshotHash != "" {
			return m.Timeline[i].SnapshotHash
		}
	}
	return ""
}

func (m Model) View() string {
	paneHeight := maxInt(m.Height-3, 6)
	leftInnerW := maxInt(m.LeftWidth-4, 10)
	rightInnerW := maxInt(m.RightWidth-4, 10)

	leftBorderColor := lipgloss.Color("63")
	rightBorderColor := lipgloss.Color("240")
	if m.FocusRight {
		leftBorderColor = lipgloss.Color("240")
		rightBorderColor = lipgloss.Color("63")
	}

	leftStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(leftBorderColor).
		Width(maxInt(m.LeftWidth-2, 10)).
		Height(paneHeight).
		Padding(0, 1)

	rightStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(rightBorderColor).
		Width(maxInt(m.RightWidth-2, 10)).
		Height(paneHeight).
		Padding(0, 1)

	visibleLines := m.PTYLines
	maxVisible := maxInt(paneHeight-2, 1)
	if len(visibleLines) > maxVisible {
		visibleLines = visibleLines[len(visibleLines)-maxVisible:]
	}
	for i, l := range visibleLines {
		if len(l) > leftInnerW {
			visibleLines[i] = l[:leftInnerW]
		}
	}
	leftContent := lipgloss.NewStyle().Bold(true).Render("Agent PTY") + "\n" + strings.Join(visibleLines, "\n")

	var tlLines []string
	tlLines = append(tlLines, lipgloss.NewStyle().Bold(true).Render("Timeline & Snapshots"))
	for i, item := range m.Timeline {
		prefix := "  "
		if i == m.SelectedIdx {
			prefix = "> "
		}
		badge := decisionBadge(item.Decision)
		ts := item.Timestamp.Format("15:04:05")
		cmd := item.Command
		avail := rightInnerW - 18
		if avail > 3 && len(cmd) > avail {
			cmd = cmd[:avail-3] + "..."
		}
		line := fmt.Sprintf("%s%s %s %s", prefix, ts, badge, cmd)
		tlLines = append(tlLines, line)
	}
	if len(tlLines) > maxVisible {
		tlLines = tlLines[len(tlLines)-maxVisible:]
	}
	rightContent := strings.Join(tlLines, "\n")

	panes := lipgloss.JoinHorizontal(lipgloss.Top, leftStyle.Render(leftContent), rightStyle.Render(rightContent))

	footerText := "Tab: switch pane | r: rollback selected | Ctrl+Q: quit"
	if m.StatusMsg != "" {
		footerText = m.StatusMsg + "  |  " + footerText
	}
	footer := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(footerText)
	base := panes + "\n" + footer

	if m.PendingAsk != nil {
		modalStyle := lipgloss.NewStyle().
			Border(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color("196")).
			Background(lipgloss.Color("52")).
			Foreground(lipgloss.Color("255")).
			Padding(1, 2).
			Width(maxInt(m.Width/2, 44))

		modalBody := fmt.Sprintf(
			"DESTRUCTIVE COMMAND INTERCEPTED\n\nCommand: %s\nReason:  %s\n\n[A] Allow   [D] Deny   [R] Rollback to previous snapshot",
			m.PendingAsk.FullCommand,
			m.PendingAsk.Reason,
		)
		modal := modalStyle.Render(modalBody)
		return lipgloss.Place(m.Width, m.Height, lipgloss.Center, lipgloss.Center, modal)
	}

	return base
}

func decisionBadge(decision string) string {
	switch decision {
	case string(interceptor.ActionAllow):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true).Render("[ALLOW]")
	case string(interceptor.ActionDeny):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true).Render("[DENY]")
	case string(interceptor.ActionRollback):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true).Render("[ROLLBACK]")
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("39")).Bold(true).Render("[" + decision + "]")
	}
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func keyToBytes(msg tea.KeyMsg) []byte {
	switch msg.Type {
	case tea.KeyRunes:
		return []byte(string(msg.Runes))
	case tea.KeySpace:
		return []byte(" ")
	case tea.KeyEnter:
		return []byte("\r")
	case tea.KeyBackspace:
		return []byte{0x7f}
	case tea.KeyEsc:
		return []byte{0x1b}
	case tea.KeyUp:
		return []byte("\x1b[A")
	case tea.KeyDown:
		return []byte("\x1b[B")
	case tea.KeyRight:
		return []byte("\x1b[C")
	case tea.KeyLeft:
		return []byte("\x1b[D")
	case tea.KeyCtrlC:
		return []byte{0x03}
	case tea.KeyCtrlD:
		return []byte{0x04}
	default:
		return nil
	}
}
