package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"
	"github.com/nishanth9218-beep/chronobox/internal/interceptor"
	"github.com/nishanth9218-beep/chronobox/internal/sandbox"
	"github.com/nishanth9218-beep/chronobox/internal/snapshot"
	"github.com/nishanth9218-beep/chronobox/internal/trace"
	"github.com/nishanth9218-beep/chronobox/internal/tui"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "run":
		err = runCmd(os.Args[2:])
	case "rollback":
		err = rollbackCmd(os.Args[2:])
	case "replay":
		err = replayCmd(os.Args[2:])
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "chronobox: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage:
  chronobox run [--allow-net] [--policy path] -- <command...>
  chronobox rollback <snapshot-hash>
  chronobox replay [session-id]`)
}

func runCmd(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	allowNet := fs.Bool("allow-net", false, "Allow outbound network access inside the sandbox")
	policyPath := fs.String("policy", "policy.yaml", "Path to policy YAML file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	agentArgs := fs.Args()
	if len(agentArgs) == 0 {
		return errors.New("missing agent command; usage: chronobox run [--allow-net] [--policy path] -- <command...>")
	}

	workspace, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getwd: %w", err)
	}

	policy, err := loadPolicyOrDefault(*policyPath)
	if err != nil {
		return err
	}

	snapMgr, err := snapshot.NewManager(workspace)
	if err != nil {
		return err
	}
	if err := snapMgr.Init(); err != nil {
		return err
	}
	initialSnap, err := snapMgr.TakeSnapshot("session-start")
	if err != nil {
		return fmt.Errorf("initial snapshot: %w", err)
	}

	store, err := trace.OpenDefault()
	if err != nil {
		return err
	}
	defer store.Close()

	sess, err := store.StartSession("", workspace)
	if err != nil {
		return err
	}
	_, _ = store.LogEvent(trace.Event{
		SessionID:    sess.ID,
		Timestamp:    time.Now().UTC(),
		Command:      "session-start",
		Decision:     "SNAPSHOT",
		SnapshotHash: initialSnap,
	})

	srv, err := interceptor.NewServer(sess.ID, policy)
	if err != nil {
		return err
	}

	timelineCh := make(chan tui.TimelineItem, 64)
	timelineCh <- tui.TimelineItem{
		Timestamp:    time.Now(),
		Command:      "session-start",
		Decision:     "SNAPSHOT",
		SnapshotHash: initialSnap,
	}

	var mu sync.Mutex
	lastSnap := initialSnap

	srv.BeforeAllow = func(req interceptor.CheckRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		hash, err := snapMgr.TakeSnapshot(req.FullCommand())
		if err != nil {
			return "", err
		}
		lastSnap = hash
		return hash, nil
	}

	srv.OnDecision = func(req interceptor.CheckRequest, resp interceptor.CheckResponse) {
		mu.Lock()
		prev := lastSnap
		mu.Unlock()

		diffSummary := ""
		if resp.SnapshotHash != "" && prev != "" && resp.SnapshotHash != prev {
			if d, err := snapMgr.Diff(prev, resp.SnapshotHash); err == nil {
				diffSummary = d
			}
		}

		_, _ = store.LogEvent(trace.Event{
			SessionID:    sess.ID,
			Timestamp:    time.Now().UTC(),
			Command:      req.FullCommand(),
			Decision:     string(resp.Decision),
			SnapshotHash: resp.SnapshotHash,
			DiffSummary:  diffSummary,
		})

		select {
		case timelineCh <- tui.TimelineItem{
			Timestamp:    time.Now(),
			Command:      req.FullCommand(),
			Decision:     string(resp.Decision),
			SnapshotHash: resp.SnapshotHash,
		}:
		default:
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srvErrCh := make(chan error, 1)
	go func() {
		srvErrCh <- srv.Start(ctx)
	}()
	defer srv.Close()

	var extraEnv []string
	origPath := os.Getenv("PATH")
	if shimBin, err := findShimBinary(); err == nil {
		shimDir, shimCleanup, err := interceptor.PrepareShimDir(shimBin, nil)
		if err != nil {
			return err
		}
		defer shimCleanup()
		extraEnv = append(extraEnv,
			"PATH="+shimDir+string(os.PathListSeparator)+origPath,
			"CHRONOBOX_REAL_PATH="+origPath,
			"CHRONOBOX_SOCK="+srv.SocketPath,
		)
	} else {
		extraEnv = append(extraEnv, "CHRONOBOX_SOCK="+srv.SocketPath)
	}

	runner, err := sandbox.NewRunner(sandbox.Config{
		WorkspaceDir: workspace,
		AllowNet:     *allowNet,
		ExtraEnv:     extraEnv,
	})
	if err != nil {
		return err
	}

	execCmd, sandboxCleanup, err := runner.WrapCommand(agentArgs)
	if err != nil {
		return err
	}
	defer sandboxCleanup()

	ptmx, err := pty.Start(execCmd)
	if err != nil {
		return fmt.Errorf("start sandboxed pty: %w", err)
	}
	defer ptmx.Close()

	model := tui.NewModel(tui.Config{
		PTYFile:    ptmx,
		AskCh:      srv.AskCh,
		TimelineCh: timelineCh,
		RollbackFn: snapMgr.Rollback,
	})
	prog := tea.NewProgram(model, tea.WithAltScreen())

	go func() {
		buf := make([]byte, 4096)
		for {
			n, readErr := ptmx.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				prog.Send(tui.PTYOutputMsg(chunk))
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					// PTY closed when child exits.
				}
				return
			}
		}
	}()

	go func() {
		waitErr := execCmd.Wait()
		prog.Send(tui.PTYExitMsg{Err: waitErr})
	}()

	if _, err := prog.Run(); err != nil {
		return fmt.Errorf("tui error: %w", err)
	}

	return nil
}

func rollbackCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: chronobox rollback <snapshot-hash>")
	}
	workspace, err := os.Getwd()
	if err != nil {
		return err
	}
	mgr, err := snapshot.NewManager(workspace)
	if err != nil {
		return err
	}
	if err := mgr.Init(); err != nil {
		return err
	}
	if err := mgr.Rollback(args[0]); err != nil {
		return err
	}
	fmt.Printf("Rolled back %s to snapshot %s\n", workspace, args[0])
	return nil
}

func replayCmd(args []string) error {
	store, err := trace.OpenDefault()
	if err != nil {
		return err
	}
	defer store.Close()

	if len(args) == 0 {
		sessions, err := store.ListSessions()
		if err != nil {
			return err
		}
		if len(sessions) == 0 {
			fmt.Println("No sessions recorded.")
			return nil
		}
		for _, s := range sessions {
			fmt.Printf("%s  %s  %s\n", s.ID, s.StartedAt.Format(time.RFC3339), s.Workspace)
		}
		return nil
	}

	events, err := store.GetSessionEvents(args[0])
	if err != nil {
		return err
	}
	if len(events) == 0 {
		fmt.Printf("No events found for session %s\n", args[0])
		return nil
	}
	for _, ev := range events {
		fmt.Printf("[%s] %-8s %s", ev.Timestamp.Format("15:04:05"), ev.Decision, ev.Command)
		if ev.SnapshotHash != "" {
			fmt.Printf(" (snap:%s)", ev.SnapshotHash)
		}
		fmt.Println()
		if ev.DiffSummary != "" {
			fmt.Println(ev.DiffSummary)
		}
	}
	return nil
}

func loadPolicyOrDefault(path string) (*interceptor.Policy, error) {
	if _, err := os.Stat(path); err == nil {
		return interceptor.LoadPolicy(path)
	} else if !errors.Is(err, os.ErrNotExist) || path != "policy.yaml" {
		return nil, fmt.Errorf("policy file %s: %w", path, err)
	}
	return interceptor.ParsePolicy([]byte("default: ALLOW\nrules: []\n"))
}

func findShimBinary() (string, error) {
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), "chronobox-shim")
		if _, err := os.Stat(sibling); err == nil {
			return sibling, nil
		}
	}
	return exec.LookPath("chronobox-shim")
}
