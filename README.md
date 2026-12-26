# chronobox

[![CI](https://github.com/nishanth9218-beep/chronobox/actions/workflows/ci.yml/badge.svg)](https://github.com/nishanth9218-beep/chronobox/actions/workflows/ci.yml)

Run local AI coding agents inside an OS sandbox with shadow Git snapshots, command interception, and instant rollback. Written in Go with zero CGO.

## What it does

- **OS-level sandboxing:** Uses Seatbelt (`sandbox-exec`) on macOS and `bubblewrap` (`bwrap`) on Linux. Grants read/write access to the workspace (and `/tmp` on macOS, or a fresh `/tmp` tmpfs on Linux), masks `~/.ssh`, `~/.aws`, and `~/.gnupg`, and blocks outbound networking unless `--allow-net` is passed.
- **Shadow filesystem snapshots:** Stores snapshots in a bare Git repo under `~/.chronobox/snapshots/<project-hash>/` using `GIT_DIR` and `GIT_WORK_TREE`. Leaves your repo's `.git/` untouched.
- **Destructive command interceptor:** Matches commands against regex rules in `policy.yaml` (`ALLOW`, `ASK`, `DENY`). A shim on `PATH` checks with the controller over a Unix domain socket before running the command. For `ASK` rules, execution pauses until you allow, deny, or roll back; allowing takes a pre-execution snapshot first.
- **Split-pane TUI & trace replay:** Left pane runs the agent PTY; right pane shows the snapshot timeline and approval modal. Events are logged to SQLite (`modernc.org/sqlite`) for replay.

## Requirements

- Go 1.23+
- macOS (`sandbox-exec`, built in) or Linux (`bubblewrap` / `bwrap`)

## Build

    git clone https://github.com/nishanth9218-beep/chronobox.git
    cd chronobox
    make build

This produces `bin/chronobox` and `bin/chronobox-shim`. Run the test suite with `make test`.

## Usage

    # Run a shell or coding agent inside the sandbox
    ./bin/chronobox run --policy ./policy.yaml -- /bin/sh

    # Allow outbound network access (e.g., for API-backed agents)
    ./bin/chronobox run --allow-net --policy ./policy.yaml -- opencode

    # List recorded sessions
    ./bin/chronobox replay

    # Replay events for a specific session
    ./bin/chronobox replay <session-id>

    # Roll back the current workspace to a snapshot hash
    ./bin/chronobox rollback <snapshot-hash>

### TUI keybindings

- `Tab`: switch focus between the PTY pane and the timeline pane
- `r`: roll back the workspace to the selected snapshot
- `A` / `D` / `R`: Allow, Deny, or Rollback when the approval modal is open
- `Ctrl+Q`: quit

## Default policy (`policy.yaml`)

| Pattern | Action | Reason |
| :--- | :--- | :--- |
| `rm -rf` | `ASK` | Recursive forced deletion |
| `git push.*--force\|git push.*-f` | `ASK` | Force push overwrites remote history |
| `git reset --hard` | `ASK` | Discards uncommitted changes |
| `curl.*\|.*sh\|wget.*\|.*sh` | `DENY` | Piped remote script execution |
| `chmod 777` | `ASK` | Overly permissive file permissions |

## Notes and limits

The interceptor inspects commands invoked through the `PATH` shim against YAML regex rules. It catches accidental destructive shell calls from coding agents, not adversarial escapes—use a container or VM if you are running untrusted code.

## License

MIT
