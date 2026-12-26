package cleaner

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
	"agent-session-clean/internal/sqlitex"
)

const (
	targetID = "019a0000-0000-7000-8000-000000000010"
	keepID   = "019a0000-0000-7000-8000-000000000011"
)

func TestCleanRemovesFilesIndexesAndDatabaseRows(t *testing.T) {
	home := t.TempDir()
	targetPath := filepath.Join(home, "sessions", "2026", "01", "01", "rollout-target-"+targetID+".jsonl")
	keepPath := filepath.Join(home, "sessions", "2026", "01", "02", "rollout-keep-"+keepID+".jsonl")
	writeFile(t, targetPath, strings.Repeat("target", 128))
	writeFile(t, keepPath, "keep")

	writeFile(t, filepath.Join(home, "session_index.jsonl"), strings.Join([]string{
		`{"id":"` + targetID + `","thread_name":"target"}`,
		`{"id":"` + keepID + `","thread_name":"keep"}`,
	}, "\n")+"\n")
	writeFile(t, filepath.Join(home, "history.jsonl"), strings.Join([]string{
		`{"session_id":"` + targetID + `","text":"remove one"}`,
		"not-json-must-survive",
		`{"session_id":"` + keepID + `","text":"keep"}`,
		`{"session_id":"` + targetID + `","text":"remove two"}`,
	}, "\n")+"\n")
	writeFile(t, filepath.Join(home, "tui-thread-reference-capabilities", targetID), "target")
	writeFile(t, filepath.Join(home, "tui-thread-reference-capabilities", keepID), "keep")
	writeFile(t, filepath.Join(home, "thread-writer-locks", targetID+".lock"), "")

	createCleanupDatabases(t, home, targetPath, keepPath)

	var progress bytes.Buffer
	result, err := Clean(catalog.Locations{
		CodexHome: home,
		AgyHome:   filepath.Join(home, "missing-agy"),
	}, []catalog.Session{{
		Provider: catalog.ProviderCodex,
		ID:       targetID,
		DataPath: targetPath,
	}}, Options{Vacuum: true}, &progress)
	if err != nil {
		t.Fatalf("Clean returned error: %v\nprogress:\n%s", err, progress.String())
	}

	if result.Sessions != 1 || result.SessionFiles != 1 || result.SessionBytes == 0 {
		t.Fatalf("unexpected file result: %+v", result)
	}
	if result.IndexEntries != 3 {
		t.Fatalf("IndexEntries = %d, want 3", result.IndexEntries)
	}
	if result.DatabaseRows == 0 || result.DatabasesChanged < 6 {
		t.Fatalf("unexpected database result: %+v", result)
	}
	assertNotExists(t, targetPath)
	assertExists(t, keepPath)
	assertNotExists(t, filepath.Join(home, "tui-thread-reference-capabilities", targetID))
	assertExists(t, filepath.Join(home, "tui-thread-reference-capabilities", keepID))
	assertNotExists(t, filepath.Join(home, "thread-writer-locks", targetID+".lock"))
	assertNotExists(t, filepath.Join(home, "sessions", "2026", "01", "01"))

	sessionIndex := readFile(t, filepath.Join(home, "session_index.jsonl"))
	if strings.Contains(sessionIndex, targetID) || !strings.Contains(sessionIndex, keepID) {
		t.Fatalf("unexpected session_index.jsonl:\n%s", sessionIndex)
	}
	history := readFile(t, filepath.Join(home, "history.jsonl"))
	if strings.Contains(history, targetID) || !strings.Contains(history, keepID) || !strings.Contains(history, "not-json-must-survive") {
		t.Fatalf("unexpected history.jsonl:\n%s", history)
	}

	assertDatabaseRows(t, home)
}

func TestCleanRefusesActiveSession(t *testing.T) {
	home := t.TempDir()
	sessionPath := filepath.Join(home, "sessions", "target-"+targetID+".jsonl")
	writeFile(t, sessionPath, "target")

	createMinimalState(t, filepath.Join(home, "state_9.sqlite"), targetID, sessionPath)
	lockPath := filepath.Join(home, "thread-writer-locks", targetID+".lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	activeLock, err := filelock.Acquire(lockPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer activeLock.Release()

	_, err = Clean(catalog.Locations{
		CodexHome: home,
		AgyHome:   filepath.Join(home, "missing-agy"),
	}, []catalog.Session{{
		Provider: catalog.ProviderCodex,
		ID:       targetID,
		DataPath: sessionPath,
	}}, Options{}, nil)
	if err == nil || !strings.Contains(err.Error(), "正在被 Codex 使用") {
		t.Fatalf("Clean error = %v, want active-session error", err)
	}
	assertExists(t, sessionPath)

	db, err := sqlitex.Open(filepath.Join(home, "state_9.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM threads WHERE id = ?", targetID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("active session metadata was removed, count = %d", count)
	}
}

func createCleanupDatabases(t *testing.T, home, targetPath, keepPath string) {
	t.Helper()

	stateDB := openTestDB(t, filepath.Join(home, "state_9.sqlite"))
	defer stateDB.Close()
	execAll(t, stateDB, `
		CREATE TABLE threads (
			id TEXT PRIMARY KEY,
			rollout_path TEXT NOT NULL
		);
		CREATE TABLE guardian_review_feedback (
			id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE
		);
		CREATE TABLE thread_attachments (
			id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE
		);
		CREATE TABLE thread_dynamic_tools (
			thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
			position INTEGER NOT NULL
		);
		CREATE TABLE thread_read_receipts (thread_id TEXT PRIMARY KEY);
		CREATE TABLE session_model_ids (session_id TEXT, kind TEXT, external_key TEXT);
		CREATE TABLE thread_spawn_edges (
			parent_thread_id TEXT NOT NULL,
			child_thread_id TEXT NOT NULL PRIMARY KEY
		);
		CREATE TABLE rollout_migration_skipped_rollouts (
			migration_id TEXT NOT NULL,
			rollout_path TEXT NOT NULL,
			PRIMARY KEY (migration_id, rollout_path)
		);
	`)
	for _, item := range []struct {
		id   string
		path string
	}{
		{targetID, targetPath},
		{keepID, keepPath},
	} {
		mustExec(t, stateDB, "INSERT INTO threads VALUES (?, ?)", item.id, item.path)
		mustExec(t, stateDB, "INSERT INTO guardian_review_feedback VALUES (?, ?)", "g-"+item.id, item.id)
		mustExec(t, stateDB, "INSERT INTO thread_attachments VALUES (?, ?)", "a-"+item.id, item.id)
		mustExec(t, stateDB, "INSERT INTO thread_dynamic_tools VALUES (?, 0)", item.id)
		mustExec(t, stateDB, "INSERT INTO thread_read_receipts VALUES (?)", item.id)
		mustExec(t, stateDB, "INSERT INTO session_model_ids VALUES (?, 'model', 'x')", item.id)
	}
	mustExec(t, stateDB, "INSERT INTO thread_spawn_edges VALUES (?, ?)", targetID, keepID)
	mustExec(t, stateDB, "INSERT INTO thread_spawn_edges VALUES (?, ?)", keepID, "child-keep")
	mustExec(t, stateDB, "INSERT INTO rollout_migration_skipped_rollouts VALUES ('m', ?)", targetPath)
	mustExec(t, stateDB, "INSERT INTO rollout_migration_skipped_rollouts VALUES ('m', ?)", keepPath)

	historyDB := openTestDB(t, filepath.Join(home, "thread_history_9.sqlite"))
	defer historyDB.Close()
	execAll(t, historyDB, `
		CREATE TABLE thread_history_projection_state (thread_id TEXT PRIMARY KEY);
		CREATE TABLE thread_realtime_items (thread_id TEXT, item_id TEXT);
		CREATE TABLE thread_items (thread_id TEXT, turn_id TEXT, item_id TEXT);
		CREATE TABLE thread_turns (thread_id TEXT, turn_id TEXT);
	`)
	for _, id := range []string{targetID, keepID} {
		mustExec(t, historyDB, "INSERT INTO thread_history_projection_state VALUES (?)", id)
		mustExec(t, historyDB, "INSERT INTO thread_realtime_items VALUES (?, 'realtime')", id)
		mustExec(t, historyDB, "INSERT INTO thread_items VALUES (?, 'turn', 'item')", id)
		mustExec(t, historyDB, "INSERT INTO thread_turns VALUES (?, 'turn')", id)
	}

	turnDB := openTestDB(t, filepath.Join(home, "turn_metadata_9.sqlite"))
	defer turnDB.Close()
	execAll(t, turnDB, `
		CREATE TABLE turns (
			id INTEGER PRIMARY KEY,
			rollout TEXT NOT NULL,
			turn_id TEXT NOT NULL
		);
		CREATE TABLE facts (
			turn INTEGER NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
			ordinal INTEGER NOT NULL,
			fact_index INTEGER NOT NULL,
			PRIMARY KEY (turn, ordinal, fact_index)
		);
	`)
	mustExec(t, turnDB, "INSERT INTO turns VALUES (1, ?, 'turn-target')", targetID)
	mustExec(t, turnDB, "INSERT INTO facts VALUES (1, 0, 0)")
	mustExec(t, turnDB, "INSERT INTO turns VALUES (2, ?, 'turn-keep')", keepID)
	mustExec(t, turnDB, "INSERT INTO facts VALUES (2, 0, 0)")

	logsDB := openTestDB(t, filepath.Join(home, "logs_9.sqlite"))
	defer logsDB.Close()
	execAll(t, logsDB, `CREATE TABLE logs (id INTEGER PRIMARY KEY, thread_id TEXT);`)
	mustExec(t, logsDB, "INSERT INTO logs VALUES (1, ?)", targetID)
	mustExec(t, logsDB, "INSERT INTO logs VALUES (2, ?)", keepID)

	goalsDB := openTestDB(t, filepath.Join(home, "goals_9.sqlite"))
	defer goalsDB.Close()
	execAll(t, goalsDB, `
		CREATE TABLE thread_goals (thread_id TEXT PRIMARY KEY);
		CREATE TABLE thread_goal_continuation_deferrals (
			thread_id TEXT PRIMARY KEY REFERENCES thread_goals(thread_id) ON DELETE CASCADE
		);
	`)
	mustExec(t, goalsDB, "INSERT INTO thread_goals VALUES (?)", targetID)
	mustExec(t, goalsDB, "INSERT INTO thread_goal_continuation_deferrals VALUES (?)", targetID)
	mustExec(t, goalsDB, "INSERT INTO thread_goals VALUES (?)", keepID)
	mustExec(t, goalsDB, "INSERT INTO thread_goal_continuation_deferrals VALUES (?)", keepID)

	memoryDB := openTestDB(t, filepath.Join(home, "memories_9.sqlite"))
	defer memoryDB.Close()
	execAll(t, memoryDB, `
		CREATE TABLE stage1_outputs (thread_id TEXT PRIMARY KEY);
		CREATE TABLE jobs (kind TEXT, job_key TEXT, PRIMARY KEY (kind, job_key));
	`)
	mustExec(t, memoryDB, "INSERT INTO stage1_outputs VALUES (?)", targetID)
	mustExec(t, memoryDB, "INSERT INTO jobs VALUES ('stage1', ?)", targetID)
	mustExec(t, memoryDB, "INSERT INTO stage1_outputs VALUES (?)", keepID)
	mustExec(t, memoryDB, "INSERT INTO jobs VALUES ('stage1', ?)", keepID)

	queueDB := openTestDB(t, filepath.Join(home, "queue_9.sqlite"))
	defer queueDB.Close()
	execAll(t, queueDB, `
		CREATE TABLE queued_items (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL);
		CREATE TABLE queued_thread_revisions (revision INTEGER PRIMARY KEY AUTOINCREMENT, thread_id TEXT);
	`)
	mustExec(t, queueDB, "INSERT INTO queued_items VALUES ('q1', ?)", targetID)
	mustExec(t, queueDB, "INSERT INTO queued_items VALUES ('q2', ?)", keepID)
	mustExec(t, queueDB, "INSERT INTO queued_thread_revisions(thread_id) VALUES (?)", targetID)
	mustExec(t, queueDB, "INSERT INTO queued_thread_revisions(thread_id) VALUES (?)", keepID)
}

func assertDatabaseRows(t *testing.T, home string) {
	t.Helper()
	checks := []struct {
		database string
		table    string
		column   string
	}{
		{"state_9.sqlite", "threads", "id"},
		{"state_9.sqlite", "guardian_review_feedback", "thread_id"},
		{"state_9.sqlite", "thread_attachments", "thread_id"},
		{"state_9.sqlite", "thread_dynamic_tools", "thread_id"},
		{"state_9.sqlite", "thread_read_receipts", "thread_id"},
		{"state_9.sqlite", "session_model_ids", "session_id"},
		{"thread_history_9.sqlite", "thread_history_projection_state", "thread_id"},
		{"thread_history_9.sqlite", "thread_realtime_items", "thread_id"},
		{"thread_history_9.sqlite", "thread_items", "thread_id"},
		{"thread_history_9.sqlite", "thread_turns", "thread_id"},
		{"turn_metadata_9.sqlite", "turns", "rollout"},
		{"logs_9.sqlite", "logs", "thread_id"},
		{"goals_9.sqlite", "thread_goals", "thread_id"},
		{"goals_9.sqlite", "thread_goal_continuation_deferrals", "thread_id"},
		{"memories_9.sqlite", "stage1_outputs", "thread_id"},
		{"memories_9.sqlite", "jobs", "job_key"},
		{"queue_9.sqlite", "queued_items", "thread_id"},
		{"queue_9.sqlite", "queued_thread_revisions", "thread_id"},
	}
	for _, check := range checks {
		db, err := sqlitex.Open(filepath.Join(home, check.database), true)
		if err != nil {
			t.Fatal(err)
		}
		targetCount := queryCount(t, db, check.table, check.column, targetID)
		keepCount := queryCount(t, db, check.table, check.column, keepID)
		db.Close()
		if targetCount != 0 {
			t.Errorf("%s.%s still has %d target rows", check.database, check.table, targetCount)
		}
		if keepCount != 1 {
			t.Errorf("%s.%s has %d keep rows, want 1", check.database, check.table, keepCount)
		}
	}

	stateDB, err := sqlitex.Open(filepath.Join(home, "state_9.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer stateDB.Close()
	if got := queryRawCount(t, stateDB, "thread_spawn_edges", "parent_thread_id", targetID); got != 0 {
		t.Errorf("target spawn edge still exists")
	}
	if got := queryRawCount(t, stateDB, "thread_spawn_edges", "parent_thread_id", keepID); got != 1 {
		t.Errorf("keep spawn edge count = %d, want 1", got)
	}
	if got := queryRawCount(t, stateDB, "rollout_migration_skipped_rollouts", "rollout_path", filepath.Join(home, "sessions", "2026", "01", "01", "rollout-target-"+targetID+".jsonl")); got != 0 {
		t.Errorf("target skipped rollout row still exists")
	}
}

func createMinimalState(t *testing.T, path, id, rolloutPath string) {
	t.Helper()
	db := openTestDB(t, path)
	defer db.Close()
	execAll(t, db, `CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT NOT NULL);`)
	mustExec(t, db, "INSERT INTO threads VALUES (?, ?)", id, rolloutPath)
}

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlitex.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func execAll(t *testing.T, db *sql.DB, statements string) {
	t.Helper()
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func queryCount(t *testing.T, db *sql.DB, table, column, value string) int {
	t.Helper()
	if !isTestIdentifier(table) || !isTestIdentifier(column) {
		t.Fatal("unsafe test identifier")
	}
	var count int
	query := "SELECT COUNT(*) FROM " + sqlitex.QuoteIdent(table) + " WHERE " + sqlitex.QuoteIdent(column) + " = ?"
	if err := db.QueryRow(query, value).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func queryRawCount(t *testing.T, db *sql.DB, table, column, value string) int {
	t.Helper()
	return queryCount(t, db, table, column, value)
}

func isTestIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s not to exist, stat error: %v", path, err)
	}
}
