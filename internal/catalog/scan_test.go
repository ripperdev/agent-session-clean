package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/filelock"
	"agent-session-clean/internal/sqlitex"
)

const (
	indexedID = "01990000-0000-7000-8000-000000000001"
	orphanID  = "01990000-0000-7000-8000-000000000002"
	missingID = "01990000-0000-7000-8000-000000000003"
)

func TestScanMergesFilesIndexesAndState(t *testing.T) {
	home := t.TempDir()
	sessionsDir := filepath.Join(home, "sessions", "2026", "12", "20")
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	indexedPath := filepath.Join(sessionsDir, "rollout-2026-12-20T10-00-00-"+indexedID+".jsonl")
	writeRolloutFixture(t, indexedPath, indexedID, "/work/indexed", "Indexed user prompt", "2026-12-20T10:00:00Z")
	orphanPath := filepath.Join(sessionsDir, "rollout-2026-12-21T10-00-00-"+orphanID+".jsonl")
	writeRolloutFixture(t, orphanPath, orphanID, "/work/orphan", "Orphan user prompt", "2026-12-21T10:00:00Z")

	indexedTime := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	orphanTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(indexedPath, indexedTime, indexedTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(orphanPath, orphanTime, orphanTime); err != nil {
		t.Fatal(err)
	}

	indexData := strings.Join([]string{
		`{"id":"` + indexedID + `","thread_name":"State indexed name","updated_at":"2026-12-20T12:00:00Z"}`,
		`{"id":"` + missingID + `","thread_name":"Missing name","updated_at":"2026-12-19T12:00:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(indexData), 0o600); err != nil {
		t.Fatal(err)
	}

	createStateFixture(t, filepath.Join(home, "state_5.sqlite"), indexedPath, indexedTime, missingID)

	lockDir := filepath.Join(home, "thread-writer-locks")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	activeLock, err := filelock.Acquire(filepath.Join(lockDir, indexedID+".lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer activeLock.Release()

	catalog, err := Scan(Locations{
		CodexHome: home,
		AgyHome:   filepath.Join(home, "missing-agy"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Sessions) != 3 {
		t.Fatalf("got %d sessions, want 3", len(catalog.Sessions))
	}

	byID := make(map[string]Session)
	for _, session := range catalog.Sessions {
		byID[session.ID] = session
	}

	indexed := byID[indexedID]
	if !indexed.Indexed || !indexed.Pinned || !indexed.Archived || !indexed.Active {
		t.Fatalf("indexed flags not merged: %+v", indexed)
	}
	if indexed.CWD != "/work/indexed" || indexed.Name != "State indexed name" {
		t.Fatalf("unexpected indexed metadata: %+v", indexed)
	}
	if indexed.Title != "Indexed prompt" {
		t.Fatalf("indexed title = %q", indexed.Title)
	}

	orphan := byID[orphanID]
	if orphan.Indexed || orphan.Title != "Orphan user prompt" || orphan.CWD != "/work/orphan" {
		t.Fatalf("unexpected orphan metadata: %+v", orphan)
	}

	missing := byID[missingID]
	if !missing.Indexed || !missing.MissingFile || missing.Name != "Missing name" {
		t.Fatalf("unexpected missing metadata: %+v", missing)
	}
}

func writeRolloutFixture(t *testing.T, path, id, cwd, prompt, timestamp string) {
	t.Helper()
	metaPayload, err := json.Marshal(map[string]any{
		"id":        id,
		"cwd":       cwd,
		"timestamp": timestamp,
	})
	if err != nil {
		t.Fatal(err)
	}
	userPayload, err := json.Marshal(map[string]any{
		"type": "message",
		"role": "user",
		"content": []map[string]any{
			{"type": "input_text", "text": prompt},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"timestamp":"` + timestamp + `","type":"session_meta","payload":` + string(metaPayload) + `}`,
		`{"timestamp":"` + timestamp + `","type":"response_item","payload":` + string(userPayload) + `}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func createStateFixture(t *testing.T, path, rolloutPath string, updated time.Time, missingID string) {
	t.Helper()
	db, err := sqlitex.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE threads (
			id TEXT PRIMARY KEY,
			rollout_path TEXT NOT NULL,
			title TEXT NOT NULL,
			name TEXT,
			cwd TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			created_at_ms INTEGER,
			updated_at_ms INTEGER,
			archived INTEGER NOT NULL DEFAULT 0,
			is_pinned INTEGER NOT NULL DEFAULT 0
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	unix := updated.Unix()
	_, err = db.Exec(
		`INSERT INTO threads
		 (id, rollout_path, title, name, cwd, created_at, updated_at, created_at_ms, updated_at_ms, archived, is_pinned)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		indexedID,
		rolloutPath,
		"Indexed prompt",
		"",
		"/work/indexed",
		unix,
		unix,
		updated.UnixMilli(),
		updated.UnixMilli(),
		1,
		1,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(
		`INSERT INTO threads
		 (id, rollout_path, title, name, cwd, created_at, updated_at, created_at_ms, updated_at_ms, archived, is_pinned)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		missingID,
		filepath.Join(filepath.Dir(rolloutPath), "missing-"+missingID+".jsonl"),
		"Missing prompt",
		"",
		"/work/missing",
		unix-86400,
		unix-86400,
		updated.Add(-24*time.Hour).UnixMilli(),
		updated.Add(-24*time.Hour).UnixMilli(),
		0,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
}
