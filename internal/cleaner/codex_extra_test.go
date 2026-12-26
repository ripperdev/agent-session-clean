package cleaner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
)

func TestCleanCodexValidationAndLockErrors(t *testing.T) {
	if result, err := cleanCodex(t.TempDir(), nil, Options{}, nil); err != nil || result.Sessions != 0 {
		t.Fatalf("empty cleanCodex = %+v, %v", result, err)
	}
	if _, err := cleanCodex(t.TempDir(), []catalog.Session{{ID: "bad/id"}}, Options{}, nil); err == nil {
		t.Fatal("invalid ID was accepted")
	}

	base := catalog.Session{ID: "valid", DataPath: "/work/session.jsonl"}
	tests := []struct {
		name    string
		inject  func(*testing.T)
		wantErr string
	}{
		{
			name: "global busy",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &lockAcquire, func(string, time.Duration) (*filelock.Lock, error) {
					return nil, filelock.ErrBusy
				})
			},
			wantErr: "已有另一个",
		},
		{
			name: "global generic",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &lockAcquire, func(string, time.Duration) (*filelock.Lock, error) {
					return nil, errors.New("lock failed")
				})
			},
			wantErr: "获取清理锁失败",
		},
		{
			name: "session busy",
			inject: func(t *testing.T) {
				original := lockAcquire
				replaceCleanerDependency(t, &lockAcquire, func(path string, wait time.Duration) (*filelock.Lock, error) {
					if strings.Contains(path, "thread-writer-locks") {
						return nil, filelock.ErrBusy
					}
					return original(path, wait)
				})
			},
			wantErr: "正在被 Codex 使用",
		},
		{
			name: "session generic",
			inject: func(t *testing.T) {
				original := lockAcquire
				replaceCleanerDependency(t, &lockAcquire, func(path string, wait time.Duration) (*filelock.Lock, error) {
					if strings.Contains(path, "thread-writer-locks") {
						return nil, errors.New("session lock failed")
					}
					return original(path, wait)
				})
			},
			wantErr: "锁定会话",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.inject(t)
			if _, err := cleanCodex(t.TempDir(), []catalog.Session{base}, Options{}, nil); err == nil ||
				!strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("cleanCodex error = %v, want %q", err, test.wantErr)
			}
		})
	}
}

func TestCleanCodexStepErrors(t *testing.T) {
	tests := []struct {
		name    string
		inject  func(*testing.T)
		wantErr string
	}{
		{
			name: "database discovery",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &discoverDatabasesFn, func(string) ([]string, error) {
					return nil, errors.New("discover failed")
				})
			},
			wantErr: "discover failed",
		},
		{
			name: "database cleaning",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &discoverDatabasesFn, func(string) ([]string, error) {
					return []string{"state_9.sqlite"}, nil
				})
				replaceCleanerDependency(t, &cleanDatabaseFn, func(string, map[string]struct{}, []string) (int64, bool, error) {
					return 0, false, errors.New("database failed")
				})
			},
			wantErr: "清理数据库",
		},
		{
			name: "index lock busy",
			inject: func(t *testing.T) {
				original := lockAcquire
				replaceCleanerDependency(t, &lockAcquire, func(path string, wait time.Duration) (*filelock.Lock, error) {
					if path == filepath.Join("", "session_index.jsonl.lock") ||
						filepath.Base(path) == "session_index.jsonl.lock" {
						return nil, filelock.ErrBusy
					}
					return original(path, wait)
				})
			},
			wantErr: "正在写入会话索引",
		},
		{
			name: "index lock generic",
			inject: func(t *testing.T) {
				original := lockAcquire
				replaceCleanerDependency(t, &lockAcquire, func(path string, wait time.Duration) (*filelock.Lock, error) {
					if filepath.Base(path) == "session_index.jsonl.lock" {
						return nil, errors.New("index lock failed")
					}
					return original(path, wait)
				})
			},
			wantErr: "获取会话索引锁失败",
		},
		{
			name: "session index rewrite",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &rewriteJSONLIndexFn, func(path, _ string, _ map[string]struct{}) (int, error) {
					if filepath.Base(path) == "session_index.jsonl" {
						return 0, errors.New("index rewrite failed")
					}
					return 0, nil
				})
			},
			wantErr: "更新 session_index.jsonl 失败",
		},
		{
			name: "history rewrite",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &rewriteJSONLIndexFn, func(path, _ string, _ map[string]struct{}) (int, error) {
					if filepath.Base(path) == "history.jsonl" {
						return 0, errors.New("history rewrite failed")
					}
					return 0, nil
				})
			},
			wantErr: "更新 history.jsonl 失败",
		},
		{
			name: "remove files",
			inject: func(t *testing.T) {
				replaceCleanerDependency(t, &removeSessionFilesFn, func(string, map[string]struct{}, map[string]struct{}) (removedFileSummary, error) {
					return removedFileSummary{files: 2, bytes: 20}, errors.New("remove failed")
				})
			},
			wantErr: "remove failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.inject(t)
			home := t.TempDir()
			result, err := cleanCodex(home, []catalog.Session{{
				ID:       "valid",
				DataPath: filepath.Join(home, "sessions", "valid.jsonl"),
			}}, Options{}, nil)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("cleanCodex result = %+v, error = %v, want %q", result, err, test.wantErr)
			}
		})
	}
}

func TestCleanCodexVacuumBranches(t *testing.T) {
	t.Run("vacuum warning", func(t *testing.T) {
		home := t.TempDir()
		database := filepath.Join(home, "state_9.sqlite")
		writeFile(t, database, strings.Repeat("x", 1024))
		replaceCleanerDependency(t, &discoverDatabasesFn, func(string) ([]string, error) {
			return []string{database}, nil
		})
		replaceCleanerDependency(t, &cleanDatabaseFn, func(string, map[string]struct{}, []string) (int64, bool, error) {
			return 1, true, nil
		})
		replaceCleanerDependency(t, &vacuumDatabaseFn, func(string) error {
			return errors.New("vacuum failed")
		})

		result, err := cleanCodex(home, []catalog.Session{{ID: "id"}}, Options{Vacuum: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "vacuum failed") {
			t.Fatalf("warnings = %v", result.Warnings)
		}
	})

	t.Run("vacuum frees bytes", func(t *testing.T) {
		home := t.TempDir()
		database := filepath.Join(home, "state_9.sqlite")
		writeFile(t, database, strings.Repeat("x", 1024))
		replaceCleanerDependency(t, &discoverDatabasesFn, func(string) ([]string, error) {
			return []string{database}, nil
		})
		replaceCleanerDependency(t, &cleanDatabaseFn, func(string, map[string]struct{}, []string) (int64, bool, error) {
			return 1, true, nil
		})
		replaceCleanerDependency(t, &vacuumDatabaseFn, func(string) error {
			return os.WriteFile(database, []byte("x"), 0o600)
		})

		result, err := cleanCodex(home, []catalog.Session{{ID: "id"}}, Options{Vacuum: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result.DatabaseBytesFreed <= 0 {
			t.Fatalf("DatabaseBytesFreed = %d", result.DatabaseBytesFreed)
		}
	})
}

func TestCodexHelperBranches(t *testing.T) {
	t.Run("collectTargets", func(t *testing.T) {
		home := t.TempDir()
		inside := filepath.Join(home, "sessions", "inside.jsonl")
		outside := filepath.Join(t.TempDir(), "outside.jsonl")
		ids, paths, trusted := collectTargets(home, []catalog.Session{
			{ID: "bad/id", DataPath: inside},
			{ID: "empty"},
			{ID: "inside", DataPath: inside},
			{ID: "outside", DataPath: outside},
		})
		if len(ids) != 3 || len(paths) != 2 || len(trusted) != 1 {
			t.Fatalf("collectTargets = ids %v paths %v trusted %v", ids, paths, trusted)
		}
	})

	t.Run("lock directory error", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, "thread-writer-locks"), "file")
		if _, err := lockSessions(home, map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("lock directory error was ignored")
		}
	})

	t.Run("discover database error", func(t *testing.T) {
		replaceCleanerDependency(t, &readDir, func(string) ([]os.DirEntry, error) {
			return nil, errors.New("read dir failed")
		})
		if _, err := discoverDatabases("missing"); err == nil {
			t.Fatal("discover database error was ignored")
		}
	})

	t.Run("absolute path fallback", func(t *testing.T) {
		replaceCleanerDependency(t, &pathAbs, func(string) (string, error) {
			return "", errors.New("abs failed")
		})
		if got := cleanAbsolute("a/../b"); got != "b" {
			t.Fatalf("cleanAbsolute fallback = %q", got)
		}
	})

	t.Run("relative path error", func(t *testing.T) {
		replaceCleanerDependency(t, &pathRel, func(string, string) (string, error) {
			return "", errors.New("rel failed")
		})
		if within("/root", "/root/child") {
			t.Fatal("within returned true after relative path error")
		}
	})
}
