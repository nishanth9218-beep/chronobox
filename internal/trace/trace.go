package trace

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Session represents a recorded chronobox run.
type Session struct {
	ID        string
	Workspace string
	StartedAt time.Time
}

// Event represents a single intercepted command or snapshot event in a session.
type Event struct {
	ID           int64
	SessionID    string
	Timestamp    time.Time
	Command      string
	Decision     string
	SnapshotHash string
	DiffSummary  string
}

// Store persists sessions and events in a zero-CGO SQLite database.
type Store struct {
	db *sql.DB
}

// OpenDefault opens ~/.chronobox/traces.db.
func OpenDefault() (*Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home dir: %w", err)
	}
	dbPath := filepath.Join(home, ".chronobox", "traces.db")
	return Open(dbPath)
}

// Open opens or creates the SQLite trace database at dbPath and initializes tables.
func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("dbPath cannot be empty")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create trace db dir: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func initSchema(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	workspace TEXT NOT NULL,
	started_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	timestamp TEXT NOT NULL,
	command TEXT NOT NULL,
	decision TEXT NOT NULL,
	snapshot_hash TEXT NOT NULL DEFAULT '',
	diff_summary TEXT NOT NULL DEFAULT '',
	FOREIGN KEY(session_id) REFERENCES sessions(id)
);

CREATE INDEX IF NOT EXISTS idx_events_session_ts ON events(session_id, timestamp, id);
`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("initialize trace schema: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// StartSession creates and persists a new session record.
func (s *Store) StartSession(id, workspace string) (Session, error) {
	if id == "" {
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return Session{}, fmt.Errorf("generate session id: %w", err)
		}
		id = hex.EncodeToString(buf[:])
	}
	now := time.Now().UTC()
	_, err := s.db.Exec(
		`INSERT INTO sessions (id, workspace, started_at) VALUES (?, ?, ?)`,
		id, workspace, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return Session{
		ID:        id,
		Workspace: workspace,
		StartedAt: now,
	}, nil
}

// LogEvent inserts an event for a session and returns its row ID.
func (s *Store) LogEvent(ev Event) (int64, error) {
	if ev.SessionID == "" {
		return 0, errors.New("SessionID is required")
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	res, err := s.db.Exec(
		`INSERT INTO events (session_id, timestamp, command, decision, snapshot_hash, diff_summary) VALUES (?, ?, ?, ?, ?, ?)`,
		ev.SessionID, ts.UTC().Format(time.RFC3339Nano), ev.Command, ev.Decision, ev.SnapshotHash, ev.DiffSummary,
	)
	if err != nil {
		return 0, fmt.Errorf("insert event: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	return id, nil
}

// ListSessions returns all recorded sessions ordered by most recent first.
func (s *Store) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, workspace, started_at FROM sessions ORDER BY started_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var sess Session
		var startedStr string
		if err := rows.Scan(&sess.ID, &sess.Workspace, &startedStr); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		t, err := time.Parse(time.RFC3339Nano, startedStr)
		if err != nil {
			return nil, fmt.Errorf("parse started_at %q: %w", startedStr, err)
		}
		sess.StartedAt = t
		sessions = append(sessions, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sessions: %w", err)
	}
	return sessions, nil
}

// GetSessionEvents returns all events for sessionID in chronological order.
func (s *Store) GetSessionEvents(sessionID string) ([]Event, error) {
	rows, err := s.db.Query(
		`SELECT id, session_id, timestamp, command, decision, snapshot_hash, diff_summary
		 FROM events WHERE session_id = ? ORDER BY timestamp ASC, id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query session events: %w", err)
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var ev Event
		var tsStr string
		if err := rows.Scan(&ev.ID, &ev.SessionID, &tsStr, &ev.Command, &ev.Decision, &ev.SnapshotHash, &ev.DiffSummary); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		t, err := time.Parse(time.RFC3339Nano, tsStr)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp %q: %w", tsStr, err)
		}
		ev.Timestamp = t
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}
	return events, nil
}
