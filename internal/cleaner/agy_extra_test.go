package cleaner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
)

func TestCleanAgyErrorBranches(t *testing.T) {
	t.Run("active session", func(t *testing.T) {
		if _, err := cleanAgy(t.TempDir(), []catalog.Session{{
			ID:     "id",
			Active: true,
		}}, Options{}, nil); err == nil || !strings.Contains(err.Error(), "正在使用中") {
			t.Fatalf("active error = %v", err)
		}
	})

	for _, test := range []struct {
		name    string
		err     error
		wantErr string
	}{
		{name: "global busy", err: filelock.ErrBusy, wantErr: "已有另一个"},
		{name: "global generic", err: errors.New("lock failed"), wantErr: "获取 Agy 清理锁失败"},
	} {
		t.Run(test.name, func(t *testing.T) {
			replaceCleanerDependency(t, &lockAcquire, func(string, time.Duration) (*filelock.Lock, error) {
				return nil, test.err
			})
			if _, err := cleanAgy(t.TempDir(), []catalog.Session{{ID: "id"}}, Options{}, nil); err == nil ||
				!strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("cleanAgy error = %v, want %q", err, test.wantErr)
			}
		})
	}

	t.Run("active id from detector", func(t *testing.T) {
		replaceCleanerDependency(t, &agyActiveSessionIDsFn, func(string) (map[string]struct{}, []string) {
			return map[string]struct{}{"id": {}}, []string{"warning"}
		})
		result, err := cleanAgy(t.TempDir(), []catalog.Session{{ID: "id"}}, Options{}, nil)
		if err == nil || !strings.Contains(err.Error(), "正在使用中") || len(result.Warnings) != 1 {
			t.Fatalf("cleanAgy result = %+v, error = %v", result, err)
		}
	})

	t.Run("database error", func(t *testing.T) {
		replaceCleanerDependency(t, &cleanAgyDatabaseFn, func(string, []string) (int64, bool, error) {
			return 0, false, errors.New("database failed")
		})
		if _, err := cleanAgy(t.TempDir(), []catalog.Session{{ID: "id"}}, Options{}, nil); err == nil ||
			!strings.Contains(err.Error(), "清理 Agy 会话数据库失败") {
			t.Fatalf("database error = %v", err)
		}
	})

	t.Run("index error", func(t *testing.T) {
		replaceCleanerDependency(t, &rewriteAgyIndexesFn, func(string, map[string]struct{}) (int, []string, error) {
			return 0, nil, errors.New("index failed")
		})
		if _, err := cleanAgy(t.TempDir(), []catalog.Session{{ID: "id"}}, Options{}, nil); err == nil ||
			!strings.Contains(err.Error(), "index failed") {
			t.Fatalf("index error = %v", err)
		}
	})

	t.Run("remove error returned", func(t *testing.T) {
		replaceCleanerDependency(t, &removeAgyDataFn, func(string, []catalog.Session, map[string]struct{}) (int, int64, []string, error) {
			return 2, 20, []string{"remove warning"}, errors.New("remove failed")
		})
		result, err := cleanAgy(t.TempDir(), []catalog.Session{{ID: "id"}}, Options{}, nil)
		if err == nil || err.Error() != "remove failed" || result.SessionFiles != 2 || len(result.Warnings) != 1 {
			t.Fatalf("remove result = %+v, error = %v", result, err)
		}
	})

	t.Run("vacuum warning", func(t *testing.T) {
		home := t.TempDir()
		replaceCleanerDependency(t, &cleanAgyDatabaseFn, func(string, []string) (int64, bool, error) {
			return 1, true, nil
		})
		replaceCleanerDependency(t, &vacuumDatabaseFn, func(string) error {
			return errors.New("vacuum failed")
		})
		result, err := cleanAgy(home, []catalog.Session{{ID: "id"}}, Options{Vacuum: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[len(result.Warnings)-1], "vacuum failed") {
			t.Fatalf("warnings = %v", result.Warnings)
		}
	})

	t.Run("vacuum frees bytes", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "conversation_summaries.db"), strings.Repeat("x", 1024))
		replaceCleanerDependency(t, &cleanAgyDatabaseFn, func(string, []string) (int64, bool, error) {
			return 1, true, nil
		})
		replaceCleanerDependency(t, &vacuumDatabaseFn, func(path string) error {
			return os.WriteFile(path, []byte("x"), 0o600)
		})
		result, err := cleanAgy(home, []catalog.Session{{ID: "id"}}, Options{Vacuum: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result.DatabaseBytesFreed <= 0 {
			t.Fatalf("DatabaseBytesFreed = %d", result.DatabaseBytesFreed)
		}
	})
}

func TestCleanAgyDatabaseMissing(t *testing.T) {
	if rows, changed, err := cleanAgyDatabase(filepath.Join(t.TempDir(), "missing.db"), []string{"id"}); err != nil ||
		rows != 0 || changed {
		t.Fatalf("missing cleanAgyDatabase = %d, %v, %v", rows, changed, err)
	}
}

func TestRewriteAgyIndexesErrorPaths(t *testing.T) {
	t.Run("metadata error", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "cache", "conversation_metadata.json"), "{")
		if _, _, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}}); err == nil ||
			!strings.Contains(err.Error(), "元数据缓存失败") {
			t.Fatalf("metadata error = %v", err)
		}
	})

	t.Run("last conversations error", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "cache", "conversation_metadata.json"),
			`{"conversations":{"id":{"summary":{"ID":"id"}}}}`)
		writeFile(t, filepath.Join(home, "cache", "last_conversations.json"), "{")
		if _, _, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}}); err == nil ||
			!strings.Contains(err.Error(), "最近会话缓存失败") {
			t.Fatalf("last conversations error = %v", err)
		}
	})

	t.Run("working set error", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "cache", "last_conversations.json"), `{}`)
		writeFile(t, filepath.Join(home, "cache", "agent_view_working_set.json"), "{")
		if _, _, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}}); err == nil ||
			!strings.Contains(err.Error(), "工作集缓存失败") {
			t.Fatalf("working set error = %v", err)
		}
	})

	t.Run("history error", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "cache", "agent_view_working_set.json"), `[]`)
		if err := os.Mkdir(filepath.Join(home, "history.jsonl"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, _, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}}); err == nil ||
			!strings.Contains(err.Error(), "history.jsonl 失败") {
			t.Fatalf("history error = %v", err)
		}
	})

	t.Run("proto warning", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, "jetbox_summaries_proto.pb"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, warnings, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}})
		if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "摘要缓存失败") {
			t.Fatalf("proto result warnings = %v, error = %v", warnings, err)
		}
	})

	t.Run("proto removed counted", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "jetbox_summaries_proto.pb"), "contains id")
		removed, warnings, err := rewriteAgyIndexes(home, map[string]struct{}{"id": {}})
		if err != nil || len(warnings) != 0 || removed != 1 {
			t.Fatalf("proto result = %d, warnings %v, error %v", removed, warnings, err)
		}
	})
}

func TestAgyJSONTransformsAndRewriteErrors(t *testing.T) {
	t.Run("metadata invalid root", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "metadata.json")
		writeFile(t, path, "{")
		if _, err := rewriteAgyMetadataCache(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("invalid metadata root was accepted")
		}
	})
	t.Run("metadata invalid conversations", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "metadata.json")
		writeFile(t, path, `{"conversations":"invalid"}`)
		if _, err := rewriteAgyMetadataCache(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("invalid conversations was accepted")
		}
	})
	t.Run("metadata no removals", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "metadata.json")
		writeFile(t, path, `{"conversations":{"keep":{"summary":{"ID":"keep"}}}}`)
		if removed, err := rewriteAgyMetadataCache(path, map[string]struct{}{"id": {}}); err != nil || removed != 0 {
			t.Fatalf("metadata no removals = %d, %v", removed, err)
		}
	})
	t.Run("metadata marshal error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "metadata.json")
		writeFile(t, path, `{"conversations":{"id":{"summary":{"ID":"id"}}}}`)
		replaceCleanerDependency(t, &marshalJSON, func(any) ([]byte, error) {
			return nil, errors.New("marshal failed")
		})
		if _, err := rewriteAgyMetadataCache(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("metadata marshal error was ignored")
		}
	})
	t.Run("metadata indent error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "metadata.json")
		writeFile(t, path, `{"conversations":{"id":{"summary":{"ID":"id"}}}}`)
		replaceCleanerDependency(t, &marshalJSONIndent, func(any, string, string) ([]byte, error) {
			return nil, errors.New("indent failed")
		})
		if _, err := rewriteAgyMetadataCache(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("metadata indent error was ignored")
		}
	})

	t.Run("last invalid", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "last.json")
		writeFile(t, path, "{")
		if _, err := rewriteAgyLastConversations(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("invalid last conversations were accepted")
		}
	})
	t.Run("last no removals", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "last.json")
		writeFile(t, path, `{"workspace":"keep"}`)
		if removed, err := rewriteAgyLastConversations(path, map[string]struct{}{"id": {}}); err != nil || removed != 0 {
			t.Fatalf("last no removals = %d, %v", removed, err)
		}
	})
	t.Run("last marshal error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "last.json")
		writeFile(t, path, `{"workspace":"id"}`)
		replaceCleanerDependency(t, &marshalJSONIndent, func(any, string, string) ([]byte, error) {
			return nil, errors.New("indent failed")
		})
		if _, err := rewriteAgyLastConversations(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("last marshal error was ignored")
		}
	})

	t.Run("working invalid", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "working.json")
		writeFile(t, path, "{")
		if _, err := rewriteAgyWorkingSet(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("invalid working set was accepted")
		}
	})
	t.Run("working no removals", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "working.json")
		writeFile(t, path, `["keep"]`)
		if removed, err := rewriteAgyWorkingSet(path, map[string]struct{}{"id": {}}); err != nil || removed != 0 {
			t.Fatalf("working no removals = %d, %v", removed, err)
		}
	})
	t.Run("working marshal error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "working.json")
		writeFile(t, path, `["id"]`)
		replaceCleanerDependency(t, &marshalJSONIndent, func(any, string, string) ([]byte, error) {
			return nil, errors.New("indent failed")
		})
		if _, err := rewriteAgyWorkingSet(path, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("working marshal error was ignored")
		}
	})
}

func TestRewriteJSONFileErrors(t *testing.T) {
	transform := func([]byte) ([]byte, int, error) {
		return []byte(`{}`), 1, nil
	}
	if removed, err := rewriteJSONFile(filepath.Join(t.TempDir(), "missing"), transform); err != nil || removed != 0 {
		t.Fatalf("missing rewrite = %d, %v", removed, err)
	}

	t.Run("lstat error", func(t *testing.T) {
		replaceCleanerDependency(t, &lstatPath, func(string) (os.FileInfo, error) {
			return nil, errors.New("lstat failed")
		})
		if _, err := rewriteJSONFile("file", transform); err == nil {
			t.Fatal("lstat error was ignored")
		}
	})

	t.Run("symlink error", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		writeFile(t, target, `{}`)
		link := filepath.Join(root, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := rewriteJSONFile(link, transform); err == nil {
			t.Fatal("symlink was accepted")
		}
	})

	t.Run("read error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		replaceCleanerDependency(t, &readData, func(string) ([]byte, error) {
			return nil, errors.New("read failed")
		})
		if _, err := rewriteJSONFile(path, transform); err == nil {
			t.Fatal("read error was ignored")
		}
	})

	t.Run("transform error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		if _, err := rewriteJSONFile(path, func([]byte) ([]byte, int, error) {
			return nil, 0, errors.New("transform failed")
		}); err == nil {
			t.Fatal("transform error was ignored")
		}
	})

	t.Run("no removals", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		if removed, err := rewriteJSONFile(path, func([]byte) ([]byte, int, error) {
			return nil, 0, nil
		}); err != nil || removed != 0 {
			t.Fatalf("no removals = %d, %v", removed, err)
		}
	})

	t.Run("write temp error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		replaceCleanerDependency(t, &createTemp, func(string, string) (tempFile, error) {
			return nil, errors.New("temp failed")
		})
		if _, err := rewriteJSONFile(path, transform); err == nil {
			t.Fatal("temporary file error was ignored")
		}
	})

	t.Run("retries exhausted", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		original := createTemp
		replaceCleanerDependency(t, &createTemp, func(dir, pattern string) (tempFile, error) {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = file.WriteString("\n")
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			return original(dir, pattern)
		})
		if _, err := rewriteJSONFile(path, transform); err == nil {
			t.Fatal("changing JSON file did not exhaust retries")
		}
	})

	t.Run("rename error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		writeFile(t, path, `{}`)
		replaceCleanerDependency(t, &rename, func(string, string) error {
			return errors.New("rename failed")
		})
		if _, err := rewriteJSONFile(path, transform); err == nil {
			t.Fatal("rename error was ignored")
		}
	})
}

func TestRemoveAgySummaryProtoBranches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proto")
	if removed, err := removeAgySummaryProto(path, map[string]struct{}{"id": {}}); err != nil || removed {
		t.Fatalf("missing proto = %v, %v", removed, err)
	}
	writeFile(t, path, "keep")
	if removed, err := removeAgySummaryProto(path, map[string]struct{}{"id": {}}); err != nil || removed {
		t.Fatalf("non-matching proto = %v, %v", removed, err)
	}
	if err := os.Mkdir(filepath.Join(t.TempDir(), "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := removeAgySummaryProto(filepath.Dir(path), map[string]struct{}{"id": {}}); err == nil {
		t.Fatal("directory proto read error was ignored")
	}

	writeFile(t, path, "contains id")
	replaceCleanerDependency(t, &remove, func(string) error {
		return errors.New("remove failed")
	})
	if _, err := removeAgySummaryProto(path, map[string]struct{}{"id": {}}); err == nil {
		t.Fatal("proto remove error was ignored")
	}
}

type fakeCleanerDirEntry struct {
	name string
	dir  bool
	err  error
}

func (e fakeCleanerDirEntry) Name() string               { return e.name }
func (e fakeCleanerDirEntry) IsDir() bool                { return e.dir }
func (e fakeCleanerDirEntry) Type() fs.FileMode          { return 0 }
func (e fakeCleanerDirEntry) Info() (fs.FileInfo, error) { return nil, e.err }

func TestRemoveAgyDataBranches(t *testing.T) {
	t.Run("missing and invalid candidates", func(t *testing.T) {
		home := t.TempDir()
		removed, size, warnings, err := removeAgyData(home, []catalog.Session{
			{ID: "missing"},
			{ID: "", DataPath: "outside"},
		}, map[string]struct{}{"missing": {}, "": {}})
		if err != nil || removed != 0 || size != 0 || len(warnings) != 0 {
			t.Fatalf("removeAgyData = %d, %d, %v, %v", removed, size, warnings, err)
		}
	})

	t.Run("lstat error", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, "brain", "target")
		writeFile(t, filepath.Join(path, "file"), "x")
		replaceCleanerDependency(t, &lstatPath, func(string) (os.FileInfo, error) {
			return nil, errors.New("lstat failed")
		})
		if _, _, _, err := removeAgyData(home, []catalog.Session{{ID: "target"}}, map[string]struct{}{"target": {}}); err == nil {
			t.Fatal("lstat error was ignored")
		}
	})

	t.Run("removeAll error", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, "brain", "target")
		writeFile(t, filepath.Join(path, "file"), "x")
		replaceCleanerDependency(t, &removeAll, func(string) error {
			return errors.New("remove all failed")
		})
		if _, _, _, err := removeAgyData(home, []catalog.Session{{ID: "target"}}, map[string]struct{}{"target": {}}); err == nil {
			t.Fatal("removeAll error was ignored")
		}
	})
}

func TestRemoveAgySavedEntriesBranches(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		removed, size, warnings := removeAgySavedEntries(t.TempDir(), map[string]struct{}{"id": {}})
		if removed != 0 || size != 0 || len(warnings) != 0 {
			t.Fatalf("missing saved = %d, %d, %v", removed, size, warnings)
		}
	})

	t.Run("read dir error", func(t *testing.T) {
		replaceCleanerDependency(t, &readDir, func(string) ([]os.DirEntry, error) {
			return nil, errors.New("read dir failed")
		})
		_, _, warnings := removeAgySavedEntries(t.TempDir(), map[string]struct{}{"id": {}})
		if len(warnings) != 1 {
			t.Fatalf("warnings = %v", warnings)
		}
	})

	t.Run("matching suffix variants", func(t *testing.T) {
		home := t.TempDir()
		root := filepath.Join(home, "conversations")
		for _, name := range []string{"id", "id.one", "id-two", "id_three", "keep"} {
			path := filepath.Join(root, name)
			if name == "id_three" {
				writeFile(t, filepath.Join(path, "file"), "x")
			} else {
				writeFile(t, path, "x")
			}
		}
		removed, size, warnings := removeAgySavedEntries(home, map[string]struct{}{"id": {}})
		if removed != 4 || size <= 0 || len(warnings) != 0 {
			t.Fatalf("saved result = %d, %d, %v", removed, size, warnings)
		}
	})

	t.Run("lstat ignored", func(t *testing.T) {
		home := t.TempDir()
		root := filepath.Join(home, "conversations")
		writeFile(t, filepath.Join(root, "id"), "x")
		replaceCleanerDependency(t, &lstatPath, func(string) (os.FileInfo, error) {
			return nil, errors.New("lstat failed")
		})
		removed, size, warnings := removeAgySavedEntries(home, map[string]struct{}{"id": {}})
		if removed != 1 || size != 0 || len(warnings) != 0 {
			t.Fatalf("lstat ignored = %d, %d, %v", removed, size, warnings)
		}
	})

	t.Run("remove all error", func(t *testing.T) {
		home := t.TempDir()
		root := filepath.Join(home, "conversations")
		writeFile(t, filepath.Join(root, "id"), "x")
		replaceCleanerDependency(t, &removeAll, func(string) error {
			return errors.New("remove all failed")
		})
		removed, _, warnings := removeAgySavedEntries(home, map[string]struct{}{"id": {}})
		if removed != 0 || len(warnings) != 1 {
			t.Fatalf("remove all result = %d, warnings %v", removed, warnings)
		}
	})
}

func TestAgyPathBytesErrors(t *testing.T) {
	t.Run("walk callback error", func(t *testing.T) {
		replaceCleanerDependency(t, &walkDir, func(root string, fn fs.WalkDirFunc) error {
			return fn(root, fakeCleanerDirEntry{name: "file"}, errors.New("walk failed"))
		})
		if got := agyPathBytes("root"); got != 0 {
			t.Fatalf("agyPathBytes walk error = %d", got)
		}
	})

	t.Run("info error", func(t *testing.T) {
		replaceCleanerDependency(t, &walkDir, func(root string, fn fs.WalkDirFunc) error {
			return fn(root, fakeCleanerDirEntry{name: "file", err: errors.New("info failed")}, nil)
		})
		if got := agyPathBytes("root"); got != 0 {
			t.Fatalf("agyPathBytes info error = %d", got)
		}
	})
}
