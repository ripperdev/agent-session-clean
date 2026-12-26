package catalog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgyCacheLoaders(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")
	root := t.TempDir()

	missing := filepath.Join(root, "missing.json")
	if got := loadAgyLastWorkspaces(missing); len(got) != 0 {
		t.Fatalf("missing last workspaces = %v", got)
	}
	if got, warnings := loadAgyMetadata(missing); len(got) != 0 || len(warnings) != 0 {
		t.Fatalf("missing metadata = %v, %v", got, warnings)
	}

	replaceDependency(t, &readFile, func(string) ([]byte, error) {
		return nil, errors.New("read failed")
	})
	if got := loadAgyLastWorkspaces(missing); len(got) != 0 {
		t.Fatalf("read error last workspaces = %v", got)
	}
	if _, warnings := loadAgyMetadata(missing); len(warnings) != 1 ||
		!strings.Contains(warnings[0], "读取 Agy 会话缓存失败") {
		t.Fatalf("read error metadata warnings = %v", warnings)
	}
	readFile = os.ReadFile

	lastPath := filepath.Join(root, "last.json")
	writeScanFile(t, lastPath, `{"file:///work/a":" ID ","/work/raw":" ","/work/b":"ID2"}`)
	last := loadAgyLastWorkspaces(lastPath)
	if last["id"] != "/work/a" || last["id2"] != "/work/b" || len(last) != 2 {
		t.Fatalf("last workspaces = %v", last)
	}
	writeScanFile(t, lastPath, "not-json")
	if got := loadAgyLastWorkspaces(lastPath); len(got) != 0 {
		t.Fatalf("invalid last workspaces = %v", got)
	}

	metadataPath := filepath.Join(root, "metadata.json")
	writeScanFile(t, metadataPath,
		`{ "conversations": { " ID ": {}, " ": { "summary": { "Title": "ignored" } } } }`)
	metadata, warnings := loadAgyMetadata(metadataPath)
	if len(warnings) != 0 || len(metadata) != 1 {
		t.Fatalf("metadata = %v, warnings = %v", metadata, warnings)
	}
	if _, ok := metadata["id"]; !ok {
		t.Fatalf("normalized metadata = %v", metadata)
	}
	writeScanFile(t, metadataPath, "not-json")
	if _, warnings := loadAgyMetadata(metadataPath); len(warnings) != 1 ||
		!strings.Contains(warnings[0], "解析 Agy 会话缓存失败") {
		t.Fatalf("invalid metadata warnings = %v", warnings)
	}
}

func TestScanAgyZeroFallbacks(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")
	home := t.TempDir()
	const (
		brainID    = "019a0000-0000-7000-8000-000000000411"
		metadataID = "019a0000-0000-7000-8000-000000000412"
	)
	writeScanFile(t, filepath.Join(home, "cache", "conversation_metadata.json"),
		`{"conversations":{"`+metadataID+`":{"summary":{"ID":"`+metadataID+`"}}}}`)
	replaceDependency(t, &discoverAgyBrainEntriesFn, func(string) (map[string]agyBrainEntry, []string) {
		return map[string]agyBrainEntry{
			brainID: {id: brainID, path: filepath.Join(home, "brain", brainID)},
		}, nil
	})
	replaceDependency(t, &lockHeld, func(string) (bool, error) {
		return false, nil
	})

	sessions, _ := scanAgy(home)
	if len(sessions) != 2 {
		t.Fatalf("scanAgy sessions = %+v", sessions)
	}
	for _, session := range sessions {
		if !session.UpdatedAt.Equal(time.Unix(0, 0)) {
			t.Fatalf("session %s updated time = %s, want Unix zero", session.ID, session.UpdatedAt)
		}
	}
}

func TestDiscoverAgyBrainEntries(t *testing.T) {
	t.Run("missing root", func(t *testing.T) {
		result, warnings := discoverAgyBrainEntries(filepath.Join(t.TempDir(), "missing"))
		if len(result) != 0 || len(warnings) != 0 {
			t.Fatalf("missing result = %v, warnings = %v", result, warnings)
		}
	})

	t.Run("selects larger duplicate", func(t *testing.T) {
		root := t.TempDir()
		const id = "019a0000-0000-7000-8000-000000000421"
		direct := filepath.Join(root, id)
		medium := filepath.Join(root, "v1", "a", "b", id)
		small := filepath.Join(root, "v1", "a", "c", id)
		writeScanFile(t, filepath.Join(direct, "file"), "x")
		writeScanFile(t, filepath.Join(medium, "file"), strings.Repeat("m", 100))
		writeScanFile(t, filepath.Join(small, "file"), strings.Repeat("s", 10))
		writeScanFile(t, filepath.Join(root, "ignored", "file"), "ignored")

		result, warnings := discoverAgyBrainEntries(root)
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if result[id].size != 100 || result[id].path != medium {
			t.Fatalf("brain result = %+v, want path %s", result[id], medium)
		}
	})

	t.Run("walk callback errors", func(t *testing.T) {
		root := t.TempDir()
		replaceDependency(t, &walkDir, func(root string, fn fs.WalkDirFunc) error {
			if err := fn(root, nil, errors.New("root walk")); err != nil {
				return err
			}
			dir := fakeDirEntry{name: "dir", dir: true}
			_ = fn(filepath.Join(root, "dir"), dir, errors.New("dir walk"))
			_ = fn(filepath.Join(root, "file"), fakeDirEntry{name: "file"}, nil)
			return nil
		})
		result, warnings := discoverAgyBrainEntries(root)
		if len(result) != 0 || len(warnings) != 2 {
			t.Fatalf("callback result = %v, warnings = %v", result, warnings)
		}
	})

	t.Run("relative path error", func(t *testing.T) {
		root := t.TempDir()
		replaceDependency(t, &pathRel, func(string, string) (string, error) {
			return "", errors.New("rel failed")
		})
		result, warnings := discoverAgyBrainEntries(root)
		if len(result) != 0 || len(warnings) != 0 {
			t.Fatalf("relative error result = %v, warnings = %v", result, warnings)
		}
	})

	t.Run("footprint error", func(t *testing.T) {
		root := t.TempDir()
		const id = "019a0000-0000-7000-8000-000000000422"
		replaceDependency(t, &walkDir, func(path string, fn fs.WalkDirFunc) error {
			if path == root {
				err := fn(filepath.Join(root, id), fakeDirEntry{name: id, dir: true}, nil)
				if errors.Is(err, fs.SkipDir) {
					return nil
				}
				return err
			}
			return errors.New("footprint failed")
		})
		result, warnings := discoverAgyBrainEntries(root)
		if len(result) != 1 || len(warnings) != 1 ||
			!strings.Contains(warnings[0], "统计 Agy 会话") {
			t.Fatalf("footprint result = %v, warnings = %v", result, warnings)
		}
	})

	t.Run("top-level walk error", func(t *testing.T) {
		root := t.TempDir()
		replaceDependency(t, &walkDir, func(string, fs.WalkDirFunc) error {
			return errors.New("walk failed")
		})
		_, warnings := discoverAgyBrainEntries(root)
		if len(warnings) != 1 || !strings.Contains(warnings[0], "扫描 Agy brain 目录失败") {
			t.Fatalf("warnings = %v", warnings)
		}
	})
}

func TestDirectoryFootprintErrorsAndPathRules(t *testing.T) {
	if !isAgyBrainConversationPath([]string{"id"}) {
		t.Fatal("single-segment brain path rejected")
	}
	if !isAgyBrainConversationPath([]string{"v1", "a", "b", "id"}) {
		t.Fatal("v1 brain path rejected")
	}
	if isAgyBrainConversationPath([]string{"v1", "a", "id"}) {
		t.Fatal("short v1 brain path accepted")
	}
	if isAgyBrainConversationPath([]string{"x", "a", "b", "id"}) {
		t.Fatal("non-v1 nested path accepted")
	}

	replaceDependency(t, &walkDir, func(string, fs.WalkDirFunc) error {
		return errors.New("walk failed internally")
	})
	if _, _, err := directoryFootprint("root"); err == nil {
		t.Fatal("directoryFootprint walk error was ignored")
	}
	walkDir = func(_ string, fn fs.WalkDirFunc) error {
		return fn("file", fakeDirEntry{name: "file"}, nil)
	}
	replaceDependency(t, &entryInfo, func(fs.DirEntry) (fs.FileInfo, error) {
		return nil, errors.New("info failed internally")
	})
	if _, _, err := directoryFootprint("root"); err == nil {
		t.Fatal("directoryFootprint info error was ignored")
	}
	walkDir = func(_ string, fn fs.WalkDirFunc) error {
		return fn("root", nil, errors.New("callback walk failed"))
	}
	if _, _, err := directoryFootprint("root"); err == nil {
		t.Fatal("directoryFootprint callback error was ignored")
	}
}

func TestWorkspacePathAndTimeHelpers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"/tmp/plain", "/tmp/plain"},
		{"file:///work/demo%20space", "/work/demo space"},
		{"file://", ""},
		{"%", "%"},
		{"file:///%zz", "file:/%zz"},
	}
	for _, test := range tests {
		if got := workspacePath(test.raw); got != test.want {
			t.Errorf("workspacePath(%q) = %q, want %q", test.raw, got, test.want)
		}
	}
	if !parseFlexibleTime("").IsZero() || !parseFlexibleTime("invalid").IsZero() {
		t.Fatal("invalid flexible time was non-zero")
	}
}

func TestParseAgyTranscriptAndExtract(t *testing.T) {
	root := t.TempDir()
	brain := filepath.Join(root, "brain")

	replaceDependency(t, &openFile, func(string) (*os.File, error) {
		return nil, errors.New("open failed")
	})
	if title, updated := parseAgyTranscript(brain); title != "" || !updated.IsZero() {
		t.Fatalf("open error transcript = %q, %s", title, updated)
	}
	openFile = os.Open

	writeScanFile(t, filepath.Join(brain, ".system_generated", "logs", "transcript.jsonl"),
		"not-json\n"+`{"type":"OTHER","content":"ignored"}`+"\n"+
			`{"type":"USER_INPUT","content":"plain prompt","created_at":"2026-12-20T10:00:00Z"}`+"\n")
	title, updated := parseAgyTranscript(brain)
	if title != "plain prompt" || !updated.Equal(time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("transcript = %q, %s", title, updated)
	}

	emptyBrain := filepath.Join(root, "empty")
	writeScanFile(t, filepath.Join(emptyBrain, ".system_generated", "logs", "transcript.jsonl"),
		`{"type":"OTHER","content":"ignored"}`+"\n")
	if title, updated := parseAgyTranscript(emptyBrain); title != "" || !updated.IsZero() {
		t.Fatalf("empty transcript = %q, %s", title, updated)
	}

	extractTests := []struct {
		raw  string
		want string
	}{
		{"<USER_REQUEST> hello  world </USER_REQUEST>", "hello world"},
		{"<USER_REQUEST> no closing", "<USER_REQUEST> no closing"},
		{"before<ADDITIONAL_METADATA>after", "before"},
		{"plain prompt", "plain prompt"},
		{"", ""},
	}
	for _, test := range extractTests {
		if got := extractAgyUserText(test.raw); got != test.want {
			t.Errorf("extractAgyUserText(%q) = %q, want %q", test.raw, got, test.want)
		}
	}
}

func TestAgyActiveSessionIDs(t *testing.T) {
	const (
		envID      = "019a0000-0000-7000-8000-000000000431"
		heldID     = "019a0000-0000-7000-8000-000000000432"
		errorID    = "019a0000-0000-7000-8000-000000000433"
		fallbackID = "019a0000-0000-7000-8000-000000000434"
	)
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", envID)
	t.Setenv("AGY_CONVERSATION_ID", "not-a-uuid")

	home := t.TempDir()
	writeScanFile(t, filepath.Join(home, "presence", heldID+".lock"), "")
	writeScanFile(t, filepath.Join(home, "presence", errorID+".lock"), "")
	writeScanFile(t, filepath.Join(home, "presence", "no-uuid.lock"), "")
	writeScanFile(t, filepath.Join(home, "conversation_lease", fallbackID, "child.lock"), "")

	replaceDependency(t, &lockHeld, func(path string) (bool, error) {
		switch {
		case strings.Contains(path, heldID), strings.Contains(path, fallbackID):
			return true, nil
		case strings.Contains(path, errorID):
			return false, errors.New("lock failed")
		default:
			return false, nil
		}
	})
	active, warnings := AgyActiveSessionIDs(home)
	for _, id := range []string{envID, heldID, errorID, fallbackID} {
		if _, ok := active[id]; !ok {
			t.Errorf("active session %s missing: %v", id, active)
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], errorID) {
		t.Fatalf("warnings = %v", warnings)
	}

	replaceDependency(t, &walkDir, func(directory string, fn fs.WalkDirFunc) error {
		_ = fn(directory, nil, errors.New("callback walk failed"))
		return errors.New("top-level walk failed")
	})
	_, warnings = AgyActiveSessionIDs(home)
	if len(warnings) < 4 {
		t.Fatalf("walk error warnings = %v", warnings)
	}
}

func TestSetAgyActiveState(t *testing.T) {
	const id = "019a0000-0000-7000-8000-000000000441"

	t.Run("inherited active", func(t *testing.T) {
		session := Session{ID: id}
		var warnings []string
		setAgyActiveState(t.TempDir(), &session, map[string]struct{}{id: {}}, &warnings)
		if !session.Active || len(warnings) != 0 {
			t.Fatalf("inherited state = %+v warnings %v", session, warnings)
		}
	})

	t.Run("lock error", func(t *testing.T) {
		replaceDependency(t, &lockHeld, func(string) (bool, error) {
			return false, errors.New("lock failed")
		})
		session := Session{ID: id}
		var warnings []string
		setAgyActiveState(t.TempDir(), &session, nil, &warnings)
		if !session.Active || len(warnings) != 1 {
			t.Fatalf("error state = %+v warnings %v", session, warnings)
		}
	})

	t.Run("held lock", func(t *testing.T) {
		replaceDependency(t, &lockHeld, func(string) (bool, error) {
			return true, nil
		})
		session := Session{ID: id}
		var warnings []string
		setAgyActiveState(t.TempDir(), &session, nil, &warnings)
		if !session.Active || len(warnings) != 0 {
			t.Fatalf("held state = %+v warnings %v", session, warnings)
		}
	})

	t.Run("inactive", func(t *testing.T) {
		replaceDependency(t, &lockHeld, func(string) (bool, error) {
			return false, nil
		})
		session := Session{ID: id}
		var warnings []string
		setAgyActiveState(t.TempDir(), &session, nil, &warnings)
		if session.Active || len(warnings) != 0 {
			t.Fatalf("inactive state = %+v warnings %v", session, warnings)
		}
	})
}

func TestFakeDirEntryType(t *testing.T) {
	entry := fakeDirEntry{name: "sample"}
	if entry.Type() != 0 || fmt.Sprint(entry.Name()) != "sample" {
		t.Fatalf("fake dir entry = %v %s", entry.Type(), entry.Name())
	}
}
