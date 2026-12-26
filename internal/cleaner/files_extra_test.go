package cleaner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteTempFileErrors(t *testing.T) {
	t.Run("create error", func(t *testing.T) {
		replaceCleanerDependency(t, &createTemp, func(string, string) (tempFile, error) {
			return nil, errors.New("create failed")
		})
		target := filepath.Join(t.TempDir(), "target")
		if _, err := writeTempFile(target, []byte("data"), 0o600); err == nil {
			t.Fatal("create error was ignored")
		}
	})

	tests := []struct {
		name   string
		inject func(t *testing.T)
	}{
		{
			name: "chmod error",
			inject: func(t *testing.T) {
				original := chmodTemp
				replaceCleanerDependency(t, &chmodTemp, func(file tempFile, mode os.FileMode) error {
					_ = original(file, mode)
					return errors.New("chmod failed")
				})
			},
		},
		{
			name: "write error",
			inject: func(t *testing.T) {
				original := writeTemp
				replaceCleanerDependency(t, &writeTemp, func(file tempFile, data []byte) (int, error) {
					_, _ = original(file, data)
					return 0, errors.New("write failed")
				})
			},
		},
		{
			name: "sync error",
			inject: func(t *testing.T) {
				original := syncTemp
				replaceCleanerDependency(t, &syncTemp, func(file tempFile) error {
					_ = original(file)
					return errors.New("sync failed")
				})
			},
		},
		{
			name: "close error",
			inject: func(t *testing.T) {
				original := closeTemp
				replaceCleanerDependency(t, &closeTemp, func(file tempFile) error {
					_ = original(file)
					return errors.New("close failed")
				})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.inject(t)
			target := filepath.Join(t.TempDir(), "target")
			if _, err := writeTempFile(target, []byte("data"), 0o600); err == nil {
				t.Fatal("writeTempFile error was ignored")
			}
		})
	}
}

func TestRewriteJSONLIndexErrors(t *testing.T) {
	if got, err := rewriteJSONLIndex("unused", "id", nil); err != nil || got != 0 {
		t.Fatalf("empty ids = %d, %v", got, err)
	}
	if got, err := rewriteJSONLIndex(filepath.Join(t.TempDir(), "missing"), "id", map[string]struct{}{"id": {}}); err != nil || got != 0 {
		t.Fatalf("missing index = %d, %v", got, err)
	}

	t.Run("lstat error", func(t *testing.T) {
		replaceCleanerDependency(t, &lstatPath, func(string) (os.FileInfo, error) {
			return nil, errors.New("lstat failed")
		})
		if _, err := rewriteJSONLIndex("index", "id", map[string]struct{}{"id": {}}); err == nil {
			t.Fatal("lstat error was ignored")
		}
	})

	t.Run("symlink", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		writeFile(t, target, `{"id":"value"}`+"\n")
		link := filepath.Join(root, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := rewriteJSONLIndex(link, "id", map[string]struct{}{"value": {}}); err == nil {
			t.Fatal("symlink was accepted")
		}
	})

	t.Run("non-regular", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := rewriteJSONLIndex(dir, "id", map[string]struct{}{"value": {}}); err == nil {
			t.Fatal("directory was accepted")
		}
	})

	t.Run("read error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index")
		writeFile(t, path, `{"id":"value"}`+"\n")
		replaceCleanerDependency(t, &readData, func(string) ([]byte, error) {
			return nil, errors.New("read failed")
		})
		if _, err := rewriteJSONLIndex(path, "id", map[string]struct{}{"value": {}}); err == nil {
			t.Fatal("read error was ignored")
		}
	})

	t.Run("no matching rows", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index")
		writeFile(t, path, `{"id":"keep"}`+"\n")
		if removed, err := rewriteJSONLIndex(path, "id", map[string]struct{}{"other": {}}); err != nil || removed != 0 {
			t.Fatalf("no match = %d, %v", removed, err)
		}
	})

	t.Run("temporary file error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index")
		writeFile(t, path, `{"id":"remove"}`+"\n")
		replaceCleanerDependency(t, &createTemp, func(string, string) (tempFile, error) {
			return nil, errors.New("temp failed")
		})
		if _, err := rewriteJSONLIndex(path, "id", map[string]struct{}{"remove": {}}); err == nil {
			t.Fatal("temporary file error was ignored")
		}
	})

	t.Run("retries exhausted", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index")
		writeFile(t, path, `{"id":"remove"}`+"\n")
		originalCreate := createTemp
		replaceCleanerDependency(t, &createTemp, func(dir, pattern string) (tempFile, error) {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = file.WriteString("\n")
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			return originalCreate(dir, pattern)
		})
		if _, err := rewriteJSONLIndex(path, "id", map[string]struct{}{"remove": {}}); err == nil {
			t.Fatal("changing file did not exhaust retries")
		}
	})

	t.Run("rename error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index")
		writeFile(t, path, `{"id":"remove"}`+"\n")
		replaceCleanerDependency(t, &rename, func(string, string) error {
			return errors.New("rename failed")
		})
		if _, err := rewriteJSONLIndex(path, "id", map[string]struct{}{"remove": {}}); err == nil {
			t.Fatal("rename error was ignored")
		}
	})
}

func TestRemoveSessionFilesErrorBranches(t *testing.T) {
	t.Run("missing and lstat error", func(t *testing.T) {
		root := t.TempDir()
		missing := filepath.Join(root, "missing")
		bad := filepath.Join(root, "bad")
		writeFile(t, bad, "x")
		replaceCleanerDependency(t, &lstatPath, func(path string) (os.FileInfo, error) {
			if path == bad {
				return nil, errors.New("lstat failed")
			}
			return os.Lstat(path)
		})
		result, err := removeSessionFiles(root, nil, map[string]struct{}{
			missing: {},
			bad:     {},
		})
		if err == nil || result.files != 0 {
			t.Fatalf("lstat result = %+v, %v", result, err)
		}
	})

	t.Run("remove file error", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "sessions", "file.jsonl")
		writeFile(t, path, "content")
		replaceCleanerDependency(t, &remove, func(string) error {
			return errors.New("remove failed")
		})
		if _, err := removeSessionFiles(root, nil, map[string]struct{}{path: {}}); err == nil {
			t.Fatal("remove file error was ignored")
		}
	})

	t.Run("capability remove error", func(t *testing.T) {
		root := t.TempDir()
		capability := filepath.Join(root, "tui-thread-reference-capabilities", "id")
		writeFile(t, capability, "content")
		replaceCleanerDependency(t, &remove, func(string) error {
			return errors.New("capability remove failed")
		})
		if _, err := removeSessionFiles(root, map[string]struct{}{"id": {}}, nil); err == nil {
			t.Fatal("capability remove error was ignored")
		}
	})

	t.Run("capability missing ignored", func(t *testing.T) {
		if _, err := removeSessionFiles(t.TempDir(), map[string]struct{}{"missing": {}}, nil); err != nil {
			t.Fatalf("missing capability error = %v", err)
		}
	})
}
