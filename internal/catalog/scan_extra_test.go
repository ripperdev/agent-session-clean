package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/sqlitex"
)

func TestResolveLocationsBranches(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	replaceDependency(t, &userHomeDir, func() (string, error) {
		return home, nil
	})

	t.Run("explicit overrides", func(t *testing.T) {
		t.Setenv("CODEX_HOME", "/env/codex")
		t.Setenv("AGY_HOME", "/env/agy")
		got, err := ResolveLocations("/custom/codex", "/custom/agy")
		if err != nil {
			t.Fatal(err)
		}
		want := Locations{CodexHome: "/custom/codex", AgyHome: "/custom/agy"}
		if got != want {
			t.Fatalf("ResolveLocations = %+v, want %+v", got, want)
		}
	})

	t.Run("environment and defaults", func(t *testing.T) {
		tests := []struct {
			name      string
			codexHome string
			agyHome   string
			antigrav  string
			jetski    string
			wantCodex string
			wantAgy   string
		}{
			{
				name:      "provider environment",
				codexHome: "/env/codex",
				agyHome:   "/env/agy",
				wantCodex: "/env/codex",
				wantAgy:   "/env/agy",
			},
			{
				name:      "antigravity environment",
				antigrav:  "/env/antigravity",
				jetski:    "/env/jetski",
				wantCodex: filepath.Join(home, ".codex"),
				wantAgy:   "/env/antigravity",
			},
			{
				name:      "jetski environment",
				jetski:    "/env/jetski",
				wantCodex: filepath.Join(home, ".codex"),
				wantAgy:   "/env/jetski",
			},
			{
				name:      "standard defaults",
				wantCodex: filepath.Join(home, ".codex"),
				wantAgy:   filepath.Join(home, ".gemini", "antigravity-cli"),
			},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				t.Setenv("CODEX_HOME", test.codexHome)
				t.Setenv("AGY_HOME", test.agyHome)
				t.Setenv("ANTIGRAVITY_APP_DATA_DIR", test.antigrav)
				t.Setenv("JETSKI_APP_DATA_DIR", test.jetski)
				got, err := ResolveLocations("", "")
				if err != nil {
					t.Fatal(err)
				}
				if got.CodexHome != test.wantCodex || got.AgyHome != test.wantAgy {
					t.Fatalf("ResolveLocations = %+v, want Codex %q Agy %q", got, test.wantCodex, test.wantAgy)
				}
			})
		}
	})

	t.Run("home error", func(t *testing.T) {
		userHomeDir = func() (string, error) {
			return "", errors.New("home failed")
		}
		if _, err := ResolveLocations("", ""); err == nil || !strings.Contains(err.Error(), "home failed") {
			t.Fatalf("ResolveLocations error = %v", err)
		}
		userHomeDir = func() (string, error) {
			return home, nil
		}
	})

	t.Run("absolute path errors", func(t *testing.T) {
		replaceDependency(t, &pathAbs, func(path string) (string, error) {
			if strings.Contains(path, "bad") {
				return "", fmt.Errorf("abs %s failed", path)
			}
			return filepath.Abs(path)
		})
		if _, err := ResolveLocations("/bad/codex", ""); err == nil {
			t.Fatal("codex abs error was ignored")
		}
		if _, err := ResolveLocations("", "/bad/agy"); err == nil {
			t.Fatal("agy abs error was ignored")
		}
	})
}

func TestDirectoryAndScanErrorBranches(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if exists, err := directoryExists(filepath.Join(root, "missing")); err != nil || exists {
		t.Fatalf("missing directory = %v, %v", exists, err)
	}
	if _, err := directoryExists(file); err == nil || !strings.Contains(err.Error(), "不是目录") {
		t.Fatalf("file directoryExists error = %v", err)
	}

	replaceDependency(t, &statPath, func(string) (os.FileInfo, error) {
		return nil, os.ErrPermission
	})
	if _, err := directoryExists("denied"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("directoryExists error = %v", err)
	}
	statPath = os.Stat

	if _, _, err := scanCodex(filepath.Join(root, "missing")); err == nil ||
		!strings.Contains(err.Error(), "不存在") {
		t.Fatalf("scanCodex missing error = %v", err)
	}
	if _, _, err := scanCodex(file); err == nil || !strings.Contains(err.Error(), "不是目录") {
		t.Fatalf("scanCodex file error = %v", err)
	}
	replaceDependency(t, &statPath, func(path string) (os.FileInfo, error) {
		if path == file {
			return nil, errors.New("stat failed")
		}
		return os.Stat(path)
	})
	if _, _, err := scanCodex(file); err == nil || !strings.Contains(err.Error(), "stat failed") {
		t.Fatalf("scanCodex stat error = %v", err)
	}
	statPath = os.Stat

	if _, err := Scan(Locations{
		CodexHome: filepath.Join(root, "missing-codex"),
		AgyHome:   filepath.Join(root, "missing-agy"),
	}); err == nil || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("Scan missing roots error = %v", err)
	}

	codexHome := filepath.Join(root, "codex")
	agyHome := filepath.Join(root, "agy")
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	replaceDependency(t, &statPath, func(path string) (os.FileInfo, error) {
		if path == codexHome {
			return nil, errors.New("codex stat failed")
		}
		return os.Stat(path)
	})
	if _, err := Scan(Locations{CodexHome: codexHome, AgyHome: agyHome}); err == nil ||
		!strings.Contains(err.Error(), "检查 Codex") {
		t.Fatalf("Scan Codex stat error = %v", err)
	}
	statPath = os.Stat

	replaceDependency(t, &statPath, func(path string) (os.FileInfo, error) {
		if path == agyHome {
			return nil, errors.New("agy stat failed")
		}
		return os.Stat(path)
	})
	if _, err := Scan(Locations{CodexHome: codexHome, AgyHome: agyHome}); err == nil ||
		!strings.Contains(err.Error(), "检查 Agy") {
		t.Fatalf("Scan Agy stat error = %v", err)
	}
	statPath = os.Stat

	calls := 0
	replaceDependency(t, &statPath, func(path string) (os.FileInfo, error) {
		if path == codexHome {
			calls++
			if calls == 2 {
				return nil, os.ErrNotExist
			}
		}
		return os.Stat(path)
	})
	if _, err := Scan(Locations{CodexHome: codexHome, AgyHome: agyHome}); err == nil ||
		!strings.Contains(err.Error(), "Codex 数据目录不存在") {
		t.Fatalf("Scan after discover error = %v", err)
	}
}

func TestScanSortsTiedSessions(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")

	root := t.TempDir()
	codexHome := filepath.Join(root, "codex")
	agyHome := filepath.Join(root, "agy")
	tied := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	codexAgain := "019a0000-0000-7000-8000-000000000102"
	codexFirst := "019a0000-0000-7000-8000-000000000101"
	for _, id := range []string{codexAgain, codexFirst} {
		path := filepath.Join(codexHome, "sessions", "rollout-"+id+".jsonl")
		writeScanFile(t, path, strings.Join([]string{
			fmt.Sprintf(`{"timestamp":"2026-12-20T10:00:00Z","type":"session_meta","payload":{"id":%q,"cwd":"/work","timestamp":"2026-12-20T10:00:00Z"}}`, id),
			`{"timestamp":"2026-12-20T10:00:01Z","type":"event_msg","payload":{"type":"user_message","message":"tied"}}`,
		}, "\n")+"\n")
		if err := os.Chtimes(path, tied, tied); err != nil {
			t.Fatal(err)
		}
	}

	agyAgain := "019a0000-0000-7000-8000-000000000202"
	agyFirst := "019a0000-0000-7000-8000-000000000201"
	writeScanFile(t, filepath.Join(agyHome, "cache", "conversation_metadata.json"), fmt.Sprintf(
		`{"conversations":{"%s":{"summary":{"Title":"one","UpdatedAt":"2026-12-20T10:00:00Z"}},"%s":{"summary":{"Title":"two","UpdatedAt":"2026-12-20T10:00:00Z"}}}}`,
		agyAgain,
		agyFirst,
	))

	cat, err := Scan(Locations{CodexHome: codexHome, AgyHome: agyHome})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Sessions) != 4 {
		t.Fatalf("session count = %d, want 4", len(cat.Sessions))
	}
	for i := 1; i < len(cat.Sessions); i++ {
		prev, current := cat.Sessions[i-1], cat.Sessions[i]
		if prev.Provider == current.Provider && prev.ID > current.ID {
			t.Fatalf("sessions not sorted within provider: %s before %s", prev.ID, current.ID)
		}
		if prev.Provider > current.Provider && prev.UpdatedAt.Equal(current.UpdatedAt) &&
			prev.Provider != current.Provider {
			t.Fatalf("providers not sorted for tied timestamps: %s before %s", prev.Provider, current.Provider)
		}
	}
}

func TestScanCodexMetadataAndDuplicateBranches(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}

	const duplicateID = "019a0000-0000-7000-8000-000000000301"
	small := filepath.Join(home, "sessions", "small-"+duplicateID+".jsonl")
	large := filepath.Join(home, "sessions", "large-"+duplicateID+".jsonl")
	writeScanFile(t, small, "small")
	writeScanFile(t, large, strings.Repeat("large", 20))
	writeScanFile(t, filepath.Join(home, "sessions", "parsed-id.jsonl"), strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"019a0000-0000-7000-8000-000000000303","cwd":"/parsed"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"parsed id"}}`,
	}, "\n")+"\n")
	writeScanFile(t, filepath.Join(home, "sessions", "fallback-id.jsonl"), "not-json\n")

	pathMapped := filepath.Join(home, "sessions", "custom.jsonl")
	writeScanFile(t, pathMapped, `{"type":"event_msg","payload":{"type":"user_message","text":"path mapped"}}`+"\n")

	statePath := filepath.Join(home, "state_9.sqlite")
	db := openScanDB(t, statePath)
	_, err := db.Exec(`
		CREATE TABLE threads (
			id TEXT,
			rollout_path TEXT,
			title TEXT,
			name TEXT,
			cwd TEXT,
			created_at INTEGER,
			updated_at INTEGER,
			created_at_ms INTEGER,
			updated_at_ms INTEGER,
			archived INTEGER,
			is_pinned INTEGER
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO threads VALUES (?, ?, '', '', '', 0, 0, 0, 0, 0, 0)`,
		"path-id",
		pathMapped,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO threads VALUES (?, ?, '', '', '', 0, 0, 0, 0, 0, 0)`,
		"missing-empty-time",
		filepath.Join(home, "sessions", "missing.jsonl"),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO threads (id, rollout_path, title, created_at, updated_at) VALUES (?, ?, '', ?, ?)`,
		duplicateID,
		large,
		tiedUnix(),
		tiedUnix(),
	); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, filepath.Join(home, "session_index.jsonl"), strings.Join([]string{
		`{"id":"` + duplicateID + `","thread_name":"indexed name"}`,
		`{"id":"","thread_name":"ignored"}`,
		`{"id":"nameless","thread_name":""}`,
		`not-json`,
	}, "\n")+"\n")

	sessions, warnings, err := scanCodex(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	byID := make(map[string]Session, len(sessions))
	for _, session := range sessions {
		byID[session.ID] = session
	}
	if byID["path-id"].DataPath != pathMapped || byID["path-id"].CreatedAt.IsZero() {
		t.Fatalf("path-mapped session = %+v", byID["path-id"])
	}
	if byID[duplicateID].Size <= int64(len("small")) {
		t.Fatalf("duplicate did not keep larger file: %+v", byID[duplicateID])
	}
	if !byID["missing-empty-time"].CreatedAt.IsZero() || !byID["missing-empty-time"].UpdatedAt.IsZero() {
		t.Fatalf("missing session unexpectedly has times: %+v", byID["missing-empty-time"])
	}
	if byID["019a0000-0000-7000-8000-000000000303"].CWD != "/parsed" {
		t.Fatalf("parsed ID session = %+v", byID["019a0000-0000-7000-8000-000000000303"])
	}
	if _, ok := byID["fallback-id"]; !ok {
		t.Fatalf("fallback ID session missing: %+v", byID)
	}
}

func TestScanCodexFileWithZeroModTime(t *testing.T) {
	home := t.TempDir()
	replaceDependency(t, &discoverRolloutFilesFn, func(string) ([]rolloutFile, []string) {
		return []rolloutFile{{path: filepath.Join(home, "sessions", "zero.jsonl")}}, nil
	})
	sessions, _, err := scanCodex(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "zero" {
		t.Fatalf("sessions = %+v", sessions)
	}
}

type fakeDirEntry struct {
	name string
	dir  bool
	info fs.FileInfo
	err  error
}

func (e fakeDirEntry) Name() string               { return e.name }
func (e fakeDirEntry) IsDir() bool                { return e.dir }
func (e fakeDirEntry) Type() fs.FileMode          { return 0 }
func (e fakeDirEntry) Info() (fs.FileInfo, error) { return e.info, e.err }

func TestDiscoverRolloutFilesBranches(t *testing.T) {
	root := t.TempDir()

	replaceDependency(t, &statPath, func(string) (os.FileInfo, error) {
		return nil, errors.New("stat failed")
	})
	replaceDependency(t, &walkDir, func(root string, fn fs.WalkDirFunc) error {
		if err := fn(root, nil, errors.New("root walk")); err != nil {
			return err
		}
		dirEntry := fakeDirEntry{name: "directory", dir: true}
		if err := fn(filepath.Join(root, "directory"), dirEntry, errors.New("dir walk")); err != nil &&
			!errors.Is(err, filepath.SkipDir) {
			return err
		}
		fileEntry := fakeDirEntry{name: "session.jsonl"}
		if err := fn(filepath.Join(root, "session.jsonl"), fileEntry, nil); err != nil {
			return err
		}
		return nil
	})
	replaceDependency(t, &entryInfo, func(entry fs.DirEntry) (fs.FileInfo, error) {
		if entry.Name() == "session.jsonl" {
			return nil, errors.New("info failed")
		}
		return entry.Info()
	})
	files, warnings := discoverRolloutFiles(root)
	if len(files) != 0 || len(warnings) < 3 {
		t.Fatalf("discover failures = %d files, %v warnings", len(files), warnings)
	}

	walkDir = func(string, fs.WalkDirFunc) error {
		return errors.New("walk failed")
	}
	entryInfo = func(entry fs.DirEntry) (fs.FileInfo, error) {
		return entry.Info()
	}
	_, warnings = discoverRolloutFiles(root)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "walk failed") {
		t.Fatalf("walk error warnings = %v", warnings)
	}
}

func TestSessionIDAndIndexErrors(t *testing.T) {
	if got := sessionIDFromFilename("session.jsonl"); got != "" {
		t.Fatalf("sessionIDFromFilename = %q", got)
	}
	if got := sessionIDFromFilename("prefix-019A0000-0000-7000-8000-000000000001.JSONL"); got !=
		"019a0000-0000-7000-8000-000000000001" {
		t.Fatalf("sessionIDFromFilename = %q", got)
	}

	root := t.TempDir()
	replaceDependency(t, &openFile, func(string) (*os.File, error) {
		return nil, errors.New("open failed")
	})
	if _, warnings := loadSessionIndexNames(filepath.Join(root, "missing")); len(warnings) != 1 ||
		!strings.Contains(warnings[0], "open failed") {
		t.Fatalf("index open warnings = %v", warnings)
	}
	openFile = os.Open

	longPath := filepath.Join(root, "long.jsonl")
	writeScanFile(t, longPath, strings.Repeat("x", 8*1024*1024+1))
	if _, warnings := loadSessionIndexNames(longPath); len(warnings) != 1 ||
		!strings.Contains(warnings[0], "读取会话索引失败") {
		t.Fatalf("index scanner warnings = %v", warnings)
	}
}

func TestParseRolloutVariants(t *testing.T) {
	root := t.TempDir()
	replaceDependency(t, &openFile, func(string) (*os.File, error) {
		return nil, errors.New("open failed")
	})
	if got := parseRollout("missing"); got != (rolloutMeta{}) {
		t.Fatalf("parseRollout open error = %+v", got)
	}
	openFile = os.Open

	path := filepath.Join(root, "rollout.jsonl")
	content := strings.Join([]string{
		`not-json`,
		`{"type":"session_meta","payload":"wrong"}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<turn_aborted>ignored"},{"type":"input_text","text":"  first   title  "}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"later ignored"}]}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"later event ignored"}}`,
		`{"timestamp":"2026-12-20T10:00:00+08:00","type":"response_item","payload":{"type":"other"}}`,
		`{"type":"session_meta","payload":{"session_id":"ABCDEF","cwd":"/work","timestamp":"2026-12-20T02:00:00Z"}}`,
	}, "\n") + "\n"
	writeScanFile(t, path, content)

	meta := parseRollout(path)
	if meta.id != "abcdef" || meta.cwd != "/work" ||
		meta.title != "first title" || !meta.timestamp.Equal(time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("parseRollout = %+v", meta)
	}

	eventPath := filepath.Join(root, "event.jsonl")
	writeScanFile(t, eventPath, `{"type":"event_msg","payload":{"type":"user_message","message":"event title"}}`+"\n")
	if got := parseRollout(eventPath); got.title != "event title" {
		t.Fatalf("event message title = %q", got.title)
	}

	fallbackPath := filepath.Join(root, "fallback.jsonl")
	writeScanFile(t, fallbackPath,
		`{"timestamp":"2026-12-20T03:00:00Z","type":"other","payload":{}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"user_message","text":"text title"}}`+"\n")
	if got := parseRollout(fallbackPath); got.title != "text title" ||
		!got.timestamp.Equal(time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("fallback rollout = %+v", got)
	}
}

func TestRolloutHelpersAndCleanPath(t *testing.T) {
	t.Parallel()

	if got := userMessageTitle(""); got != "" {
		t.Fatalf("empty userMessageTitle = %q", got)
	}
	for _, prefix := range []string{
		"<environment_context>",
		"<permissions instructions>",
		"<user_instructions>",
		"<turn_aborted>",
	} {
		if got := userMessageTitle(prefix + "content"); got != "" {
			t.Fatalf("userMessageTitle(%q) = %q", prefix, got)
		}
	}
	if got := userMessageTitle("  a \n b  "); got != "a b" {
		t.Fatalf("userMessageTitle = %q", got)
	}
	if !parseTime("").IsZero() {
		t.Fatal("parseTime empty was non-zero")
	}
	if !parseTime("invalid").IsZero() {
		t.Fatal("parseTime invalid was non-zero")
	}
	if got := cleanPath(""); got != "" {
		t.Fatalf("cleanPath empty = %q", got)
	}
}

func TestCleanPathAbsoluteError(t *testing.T) {
	replaceDependency(t, &pathAbs, func(path string) (string, error) {
		return "", errors.New("abs failed")
	})
	if got := cleanPath("relative/../session.jsonl"); got != "session.jsonl" {
		t.Fatalf("cleanPath fallback = %q", got)
	}
}

func TestMarkSessionStateLockError(t *testing.T) {
	replaceDependency(t, &lockHeld, func(string) (bool, error) {
		return false, errors.New("lock failed")
	})
	session := Session{ID: "session"}
	var warnings []string
	markSessionState(t.TempDir(), &session, &warnings)
	if !session.Active || len(warnings) != 1 {
		t.Fatalf("markSessionState = active %v warnings %v", session.Active, warnings)
	}
}

func TestApplyThreadMetadataPreservesExistingPath(t *testing.T) {
	session := Session{DataPath: "/existing"}
	applyThreadMetadata(&session, threadMeta{rolloutPath: "/metadata"}, "")
	if session.DataPath != "/existing" || session.Name != "" {
		t.Fatalf("applyThreadMetadata = %+v", session)
	}
	session = Session{}
	applyThreadMetadata(&session, threadMeta{rolloutPath: "/metadata"}, "")
	if session.DataPath != "/metadata" {
		t.Fatalf("applyThreadMetadata fallback path = %+v", session)
	}
}

type fakeThreadRows struct {
	next    []bool
	values  [][]any
	scanErr error
	rowErr  error
}

func (r *fakeThreadRows) Next() bool {
	if len(r.next) == 0 {
		return false
	}
	value := r.next[0]
	r.next = r.next[1:]
	return value
}

func (r *fakeThreadRows) Scan(dest ...any) error {
	if r.scanErr != nil {
		return r.scanErr
	}
	if len(r.values) == 0 {
		return nil
	}
	values := r.values[0]
	r.values = r.values[1:]
	for i := range dest {
		switch target := dest[i].(type) {
		case *string:
			*target, _ = values[i].(string)
		case *int64:
			*target, _ = values[i].(int64)
		case *int:
			*target, _ = values[i].(int)
		}
	}
	return nil
}

func (r *fakeThreadRows) Err() error   { return r.rowErr }
func (r *fakeThreadRows) Close() error { return nil }

func TestLoadThreadMetadataErrorsAndOrdering(t *testing.T) {
	replaceDependency(t, &readDir, func(string) ([]os.DirEntry, error) {
		return nil, errors.New("read dir failed")
	})
	if _, warnings := loadThreadMetadata("missing"); len(warnings) != 1 ||
		!strings.Contains(warnings[0], "读取 Codex 数据目录失败") {
		t.Fatalf("read dir warnings = %v", warnings)
	}
	readDir = os.ReadDir

	home := t.TempDir()
	writeScanFile(t, filepath.Join(home, "state_999999999999999999999999999999.sqlite"), "ignored")
	if err := os.Mkdir(filepath.Join(home, "directory.sqlite"), 0o755); err != nil {
		t.Fatal(err)
	}
	createThreadRows(t, filepath.Join(home, "state_2.sqlite"), []threadMeta{
		{id: "", rolloutPath: "/empty"},
		{id: "same", title: "newer", updatedAt: tiedTime()},
	})
	createThreadRows(t, filepath.Join(home, "state_1.sqlite"), []threadMeta{
		{id: "same", title: "older", updatedAt: tiedTime().Add(-time.Hour)},
	})
	writeScanFile(t, filepath.Join(home, "state_3.sqlite"), "not sqlite")

	metadata, warnings := loadThreadMetadata(home)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "state_3.sqlite") {
		t.Fatalf("metadata warnings = %v", warnings)
	}
	if len(metadata) != 1 || metadata["same"].title != "newer" {
		t.Fatalf("metadata = %+v", metadata)
	}
}

func TestReadThreadRowsErrors(t *testing.T) {
	originalOpen := sqliteOpen
	originalColumns := sqliteTableColumns
	originalQuery := queryThreadRows
	t.Cleanup(func() {
		sqliteOpen = originalOpen
		sqliteTableColumns = originalColumns
		queryThreadRows = originalQuery
	})

	sqliteOpen = func(string, bool) (*sql.DB, error) {
		return nil, errors.New("open failed")
	}
	if _, err := readThreadRows("missing"); err == nil || err.Error() != "open failed" {
		t.Fatalf("open error = %v", err)
	}

	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "state.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sqliteOpen = func(string, bool) (*sql.DB, error) {
		return db, nil
	}
	sqliteTableColumns = func(*sql.DB, string) (map[string]bool, error) {
		return nil, errors.New("columns failed")
	}
	if _, err := readThreadRows("state"); err == nil || err.Error() != "columns failed" {
		t.Fatalf("columns error = %v", err)
	}

	sqliteTableColumns = func(*sql.DB, string) (map[string]bool, error) {
		return map[string]bool{}, nil
	}
	if rows, err := readThreadRows("state"); err != nil || rows != nil {
		t.Fatalf("missing table rows = %v, error = %v", rows, err)
	}

	sqliteTableColumns = func(*sql.DB, string) (map[string]bool, error) {
		return map[string]bool{"rollout_path": true}, nil
	}
	if _, err := readThreadRows("state"); err == nil || !strings.Contains(err.Error(), "缺少 id") {
		t.Fatalf("missing id error = %v", err)
	}

	sqliteTableColumns = func(*sql.DB, string) (map[string]bool, error) {
		return map[string]bool{"id": true}, nil
	}
	queryThreadRows = func(*sql.DB, string) (threadRows, error) {
		return nil, errors.New("query failed")
	}
	if _, err := readThreadRows("state"); err == nil || err.Error() != "query failed" {
		t.Fatalf("query error = %v", err)
	}

	queryThreadRows = func(*sql.DB, string) (threadRows, error) {
		return &fakeThreadRows{next: []bool{true}, scanErr: errors.New("scan failed")}, nil
	}
	if _, err := readThreadRows("state"); err == nil || err.Error() != "scan failed" {
		t.Fatalf("scan error = %v", err)
	}

	queryThreadRows = func(*sql.DB, string) (threadRows, error) {
		return &fakeThreadRows{rowErr: errors.New("rows failed")}, nil
	}
	if _, err := readThreadRows("state"); err == nil || err.Error() != "rows failed" {
		t.Fatalf("rows error = %v", err)
	}
}

func createThreadRows(t *testing.T, path string, rows []threadMeta) {
	t.Helper()
	db := openScanDB(t, path)
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE threads (
		id TEXT, rollout_path TEXT, title TEXT, name TEXT, cwd TEXT,
		created_at INTEGER, updated_at INTEGER, created_at_ms INTEGER,
		updated_at_ms INTEGER, archived INTEGER, is_pinned INTEGER
	)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if _, err := db.Exec(
			`INSERT INTO threads VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			row.id,
			row.rolloutPath,
			row.title,
			row.name,
			row.cwd,
			row.createdAt.Unix(),
			row.updatedAt.Unix(),
			row.createdAt.UnixMilli(),
			row.updatedAt.UnixMilli(),
			boolInt(row.archived),
			boolInt(row.pinned),
		); err != nil {
			t.Fatal(err)
		}
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func openScanDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlitex.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func writeScanFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tiedUnix() int64 {
	return tiedTime().Unix()
}

func tiedTime() time.Time {
	return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
}
