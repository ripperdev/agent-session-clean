package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

func TestListCommandCoverageBranches(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	locations := catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}

	t.Run("filter build error", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"list", "--agent", "invalid"}, strings.NewReader(""), &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "无效来源") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("resolve error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return catalog.Locations{}, errors.New("resolve failed")
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"list"}, strings.NewReader(""), &stdout, &stderr); code != 1 ||
			!strings.Contains(stderr.String(), "resolve failed") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("scan error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{}, errors.New("scan failed")
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"list"}, strings.NewReader(""), &stdout, &stderr); code != 1 ||
			!strings.Contains(stderr.String(), "scan failed") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("limit warning and text output", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{
				Sessions: []catalog.Session{
					{Provider: catalog.ProviderCodex, ID: "one", Title: "First", UpdatedAt: now, Size: 10},
					{Provider: catalog.ProviderAgy, ID: "two", Title: "Second", UpdatedAt: now, Size: 20},
				},
				Warnings: []string{"catalog warning"},
			}, nil
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"list", "--limit", "1"}, strings.NewReader(""), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
		output := stdout.String()
		if !strings.Contains(output, "显示 1 个") || !strings.Contains(output, "First") ||
			strings.Contains(output, "Second") {
			t.Fatalf("limited output:\n%s", output)
		}
		if !strings.Contains(stderr.String(), "catalog warning") {
			t.Fatalf("stderr = %s", stderr.String())
		}
	})

	t.Run("empty text output", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{}, nil
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"list", "--match", "none"}, strings.NewReader(""), &stdout, &stderr); code != 0 ||
			!strings.Contains(stdout.String(), "没有符合条件的会话") {
			t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
		}
	})

	t.Run("json output", func(t *testing.T) {
		const jsonID = "019a0004-0000-7000-8000-000000000461"
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{Sessions: []catalog.Session{{
				Provider: catalog.ProviderCodex,
				ID:       jsonID,
				Title:    "JSON",
				Size:     12,
			}}}, nil
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"list", "--json"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
		var output struct {
			Shown    int               `json:"shown"`
			Sessions []catalog.Session `json:"sessions"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
		}
		if output.Shown != 1 || len(output.Sessions) != 1 || output.Sessions[0].ID != jsonID {
			t.Fatalf("JSON output = %+v", output)
		}
	})

	t.Run("json encoder error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{}, nil
		})
		var stderr bytes.Buffer
		code := run([]string{"list", "--json"}, strings.NewReader(""), errorWriter{}, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "输出 JSON 失败") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})
}

func TestCleanCommandCoverageBranches(t *testing.T) {
	normal := catalog.Session{Provider: catalog.ProviderCodex, ID: "normal", Title: "Normal"}
	normal2 := catalog.Session{Provider: catalog.ProviderCodex, ID: "normal2", Title: "Normal 2"}
	active := catalog.Session{Provider: catalog.ProviderCodex, ID: "active", Title: "Active", Active: true}
	pinned := catalog.Session{Provider: catalog.ProviderCodex, ID: "pinned", Title: "Pinned", Pinned: true}
	locations := catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}

	runCleanWithCatalog := func(
		t *testing.T,
		sessions []catalog.Session,
		input string,
		args ...string,
	) (int, string, string) {
		t.Helper()
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{Sessions: sessions, Warnings: []string{"clean warning"}}, nil
		})
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"clean"}, args...), strings.NewReader(input), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	t.Run("filter build error", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"clean", "--agent", "invalid"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("resolve error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return catalog.Locations{}, errors.New("resolve failed")
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"clean"}, strings.NewReader(""), &stdout, &stderr); code != 1 ||
			!strings.Contains(stderr.String(), "resolve failed") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("scan error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return locations, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{}, errors.New("scan failed")
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"clean"}, strings.NewReader(""), &stdout, &stderr); code != 1 ||
			!strings.Contains(stderr.String(), "scan failed") {
			t.Fatalf("code = %d, stderr = %s", code, stderr.String())
		}
	})

	t.Run("missing requested ID", func(t *testing.T) {
		code, _, stderr := runCleanWithCatalog(t, []catalog.Session{normal}, "", "--id", "missing", "--dry-run")
		if code != 1 || !strings.Contains(stderr, "未找到会话 ID") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("explicit active ID", func(t *testing.T) {
		code, _, stderr := runCleanWithCatalog(t, []catalog.Session{active}, "", "--id", active.ID, "--dry-run")
		if code != 1 || !strings.Contains(stderr, "正在使用中") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("explicit pinned ID", func(t *testing.T) {
		code, _, stderr := runCleanWithCatalog(t, []catalog.Session{pinned}, "", "--id", pinned.ID, "--dry-run")
		if code != 1 || !strings.Contains(stderr, "--include-pinned") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("include pinned", func(t *testing.T) {
		code, stdout, stderr := runCleanWithCatalog(
			t,
			[]catalog.Session{pinned},
			"",
			"--id", pinned.ID,
			"--include-pinned",
			"--dry-run",
		)
		if code != 0 || !strings.Contains(stdout, "[DRY-RUN]") || !strings.Contains(stderr, "clean warning") {
			t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
		}
	})

	t.Run("no selector non-terminal", func(t *testing.T) {
		code, _, stderr := runCleanWithCatalog(t, []catalog.Session{normal}, "")
		if code != 2 || !strings.Contains(stderr, "标准输入不是终端") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("no selector no candidates", func(t *testing.T) {
		code, stdout, _ := runCleanWithCatalog(t, []catalog.Session{active, pinned}, "", "--dry-run")
		if code != 0 || !strings.Contains(stdout, "没有可清理的会话") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("no selector dry run", func(t *testing.T) {
		code, stdout, stderr := runCleanWithCatalog(t, []catalog.Session{normal}, "", "--dry-run")
		if code != 0 || !strings.Contains(stdout, "[DRY-RUN]") || !strings.Contains(stderr, "clean warning") {
			t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
		}
	})

	t.Run("no selector selection error", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		code, _, stderr := runCleanWithCatalog(
			t,
			[]catalog.Session{normal},
			"bad\nbad\nbad\n",
		)
		if code != 2 || !strings.Contains(stderr, "选择无效次数过多") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("no selector cancel selection", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		code, stdout, _ := runCleanWithCatalog(t, []catalog.Session{normal}, "\n")
		if code != 0 || !strings.Contains(stdout, "已取消") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("no selector confirmation cancelled", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		code, stdout, _ := runCleanWithCatalog(t, []catalog.Session{normal}, "1\nno\n")
		if code != 0 || !strings.Contains(stdout, "已取消") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("no selector confirmed success", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		replaceCLIDependency(t, &cleanSessions, func(
			catalog.Locations,
			[]catalog.Session,
			cleaner.Options,
			io.Writer,
		) (cleaner.Result, error) {
			return cleaner.Result{Sessions: 1}, nil
		})
		code, stdout, _ := runCleanWithCatalog(t, []catalog.Session{normal}, "1\nyes\n")
		if code != 0 || !strings.Contains(stdout, "清理结果") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("selector no candidates", func(t *testing.T) {
		code, stdout, _ := runCleanWithCatalog(
			t,
			[]catalog.Session{normal},
			"",
			"--match", "absent",
			"--dry-run",
		)
		if code != 0 || !strings.Contains(stdout, "没有符合条件的会话") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("selector requires terminal", func(t *testing.T) {
		code, _, stderr := runCleanWithCatalog(t, []catalog.Session{normal}, "", "--agent", "codex")
		if code != 2 || !strings.Contains(stderr, "需要添加 --yes") {
			t.Fatalf("code = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("selector confirmation cancelled", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		code, stdout, _ := runCleanWithCatalog(
			t,
			[]catalog.Session{normal},
			"no\n",
			"--agent", "codex",
		)
		if code != 0 || !strings.Contains(stdout, "已取消") {
			t.Fatalf("code = %d, stdout = %s", code, stdout)
		}
	})

	t.Run("cleaner error", func(t *testing.T) {
		replaceCLIDependency(t, &cleanSessions, func(
			catalog.Locations,
			[]catalog.Session,
			cleaner.Options,
			io.Writer,
		) (cleaner.Result, error) {
			return cleaner.Result{Sessions: 1}, errors.New("cleaner failed")
		})
		code, stdout, stderr := runCleanWithCatalog(
			t,
			[]catalog.Session{normal},
			"",
			"--agent", "codex",
			"--yes",
		)
		if code != 1 || !strings.Contains(stdout, "清理结果") || !strings.Contains(stderr, "cleaner failed") {
			t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
		}
	})

	t.Run("keep newest", func(t *testing.T) {
		code, stdout, stderr := runCleanWithCatalog(
			t,
			[]catalog.Session{normal, normal2, active, pinned},
			"",
			"--agent", "codex",
			"--keep", "1",
			"--dry-run",
		)
		if code != 0 || !strings.Contains(stdout, "待处理 1 个会话") ||
			!strings.Contains(stderr, "已自动跳过 1 个活动会话、1 个置顶会话") {
			t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
		}
	})
}

func TestCleanHelperFunctions(t *testing.T) {
	t.Parallel()

	if err := validateRequestedIDs(nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := validateRequestedIDs([]catalog.Session{{ID: "id"}}, map[string]struct{}{"id": {}}); err != nil {
		t.Fatal(err)
	}
	if err := validateRequestedIDs(nil, map[string]struct{}{"missing": {}}); err == nil {
		t.Fatal("missing ID was accepted")
	}

	sessions := []catalog.Session{
		{ID: "active", Active: true},
		{ID: "pinned", Pinned: true},
		{ID: "safe"},
	}
	candidates, activeCount, pinnedCount := protectSessions(sessions, false)
	if len(candidates) != 1 || activeCount != 1 || pinnedCount != 1 {
		t.Fatalf("protectSessions = %v, %d, %d", candidates, activeCount, pinnedCount)
	}
	candidates, _, _ = protectSessions(sessions, true)
	if len(candidates) != 2 {
		t.Fatalf("protectSessions include pinned = %v", candidates)
	}

	if err := validateExplicitIDProtection(nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := validateExplicitIDProtection(sessions, map[string]struct{}{"safe": {}, "missing": {}}, false); err != nil {
		t.Fatal(err)
	}
	if err := validateExplicitIDProtection(sessions, map[string]struct{}{"active": {}}, false); err == nil {
		t.Fatal("active explicit ID was accepted")
	}
	if err := validateExplicitIDProtection(sessions, map[string]struct{}{"pinned": {}}, false); err == nil {
		t.Fatal("pinned explicit ID was accepted")
	}
	if err := validateExplicitIDProtection(sessions, map[string]struct{}{"pinned": {}}, true); err != nil {
		t.Fatal(err)
	}
}
