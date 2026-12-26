package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nishanth9218-beep/chronobox/internal/interceptor"
)

func main() {
	cmdName := filepath.Base(os.Args[0])
	args := os.Args[1:]

	sockPath := os.Getenv("CHRONOBOX_SOCK")
	if sockPath != "" {
		cwd, _ := os.Getwd()
		resp, err := interceptor.Check(sockPath, interceptor.CheckRequest{
			Command: cmdName,
			Args:    args,
			Cwd:     cwd,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "[chronobox] interceptor error: %v\n", err)
			os.Exit(126)
		}
		if resp.Decision != interceptor.ActionAllow {
			fmt.Fprintf(os.Stderr, "[chronobox] %s (%s): %s\n", resp.Decision, cmdName, resp.Reason)
			os.Exit(126)
		}
	}

	realBin, err := findRealBinary(cmdName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[chronobox] %v\n", err)
		os.Exit(127)
	}

	argv := append([]string{cmdName}, args...)
	if err := syscall.Exec(realBin, argv, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "[chronobox] exec %s: %v\n", realBin, err)
		os.Exit(126)
	}
}

func findRealBinary(name string) (string, error) {
	searchPath := os.Getenv("CHRONOBOX_REAL_PATH")
	if searchPath == "" {
		searchPath = os.Getenv("PATH")
	}
	selfDir := filepath.Clean(filepath.Dir(os.Args[0]))

	for _, dir := range filepath.SplitList(searchPath) {
		if dir == "" {
			continue
		}
		if filepath.Clean(dir) == selfDir {
			continue
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}

	// Fallback: check standard system locations if PATH was stripped.
	for _, dir := range strings.Split("/usr/bin:/bin:/usr/local/bin", ":") {
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("real binary %q not found in PATH", name)
}
