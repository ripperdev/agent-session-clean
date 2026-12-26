package cleaner

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeSQLResult struct {
	affected int64
	err      error
}

func (r fakeSQLResult) LastInsertId() (int64, error) {
	return 0, nil
}

func (r fakeSQLResult) RowsAffected() (int64, error) {
	return r.affected, r.err
}

type fakeSQLExecutor struct {
	exec func(query string, args []any) (sql.Result, error)
}

func (e fakeSQLExecutor) Exec(query string, args ...any) (sql.Result, error) {
	return e.exec(query, args)
}

func TestDeleteWhereBranches(t *testing.T) {
	values := make([]string, 351)
	for i := range values {
		values[i] = "id"
	}
	tables := map[string]map[string]bool{"items": {"id": true}}

	calls := 0
	executor := fakeSQLExecutor{exec: func(string, []any) (sql.Result, error) {
		calls++
		return fakeSQLResult{affected: 2}, nil
	}}
	removed, err := deleteWhere(executor, tables, "items", "id", values)
	if err != nil || removed != 4 || calls != 2 {
		t.Fatalf("deleteWhere = %d, %v, calls %d", removed, err, calls)
	}
	if got, err := deleteWhere(executor, tables, "missing", "id", values); err != nil || got != 0 {
		t.Fatalf("missing table = %d, %v", got, err)
	}
	if got, err := deleteWhere(executor, tables, "items", "missing", values); err != nil || got != 0 {
		t.Fatalf("missing column = %d, %v", got, err)
	}
	if got, err := deleteWhere(executor, tables, "items", "id", nil); err != nil || got != 0 {
		t.Fatalf("empty values = %d, %v", got, err)
	}

	executor.exec = func(string, []any) (sql.Result, error) {
		return nil, errors.New("exec failed")
	}
	if _, err := deleteWhere(executor, tables, "items", "id", []string{"id"}); err == nil {
		t.Fatal("deleteWhere exec error was ignored")
	}

	executor.exec = func(string, []any) (sql.Result, error) {
		return fakeSQLResult{err: errors.New("affected failed")}, nil
	}
	if _, err := deleteWhere(executor, tables, "items", "id", []string{"id"}); err == nil {
		t.Fatal("deleteWhere RowsAffected error was ignored")
	}
}

func TestDeleteTurnMetadataBranches(t *testing.T) {
	if got, err := deleteTurnMetadata(nil, nil, nil); err != nil || got != 0 {
		t.Fatalf("empty deleteTurnMetadata = %d, %v", got, err)
	}

	turnTables := map[string]map[string]bool{
		"turns": {"id": true, "rollout": true},
		"facts": {"turn": true},
	}
	var queries []string
	executor := fakeSQLExecutor{exec: func(query string, _ []any) (sql.Result, error) {
		queries = append(queries, query)
		return fakeSQLResult{affected: 1}, nil
	}}
	ids := make([]string, 351)
	for i := range ids {
		ids[i] = "id"
	}
	if got, err := deleteTurnMetadata(executor, turnTables, ids); err != nil || got != 4 || len(queries) != 4 {
		t.Fatalf("deleteTurnMetadata = %d, %v, queries %d", got, err, len(queries))
	}
	if got, err := deleteTurnMetadata(executor, map[string]map[string]bool{
		"turns": {"id": true},
	}, ids); err != nil || got != 0 {
		t.Fatalf("turns without rollout = %d, %v", got, err)
	}

	executor.exec = func(query string, _ []any) (sql.Result, error) {
		if strings.Contains(query, "facts") {
			return nil, errors.New("facts exec failed")
		}
		return fakeSQLResult{affected: 1}, nil
	}
	if _, err := deleteTurnMetadata(executor, turnTables, []string{"id"}); err == nil {
		t.Fatal("facts exec error was ignored")
	}

	executor.exec = func(query string, _ []any) (sql.Result, error) {
		if strings.Contains(query, "facts") {
			return fakeSQLResult{err: errors.New("facts affected failed")}, nil
		}
		return fakeSQLResult{affected: 1}, nil
	}
	if _, err := deleteTurnMetadata(executor, turnTables, []string{"id"}); err == nil {
		t.Fatal("facts RowsAffected error was ignored")
	}

	executor.exec = func(query string, _ []any) (sql.Result, error) {
		if strings.Contains(query, "DELETE FROM turns") {
			return nil, errors.New("turns exec failed")
		}
		return fakeSQLResult{affected: 1}, nil
	}
	if _, err := deleteTurnMetadata(executor, turnTables, []string{"id"}); err == nil {
		t.Fatal("turns exec error was ignored")
	}

	executor.exec = func(query string, _ []any) (sql.Result, error) {
		if strings.Contains(query, "DELETE FROM turns") {
			return fakeSQLResult{err: errors.New("turns affected failed")}, nil
		}
		return fakeSQLResult{affected: 1}, nil
	}
	if _, err := deleteTurnMetadata(executor, turnTables, []string{"id"}); err == nil {
		t.Fatal("turns RowsAffected error was ignored")
	}
}

func TestCleanDatabaseErrorBranches(t *testing.T) {
	t.Run("open error", func(t *testing.T) {
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return nil, errors.New("open failed")
		})
		if _, _, err := cleanDatabase("state.sqlite", nil, nil); err == nil {
			t.Fatal("open error was ignored")
		}
	})

	t.Run("column error", func(t *testing.T) {
		db := openTestDB(t, filepath.Join(t.TempDir(), "state.sqlite"))
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
			return nil, errors.New("columns failed")
		})
		if _, _, err := cleanDatabase("state.sqlite", nil, nil); err == nil {
			t.Fatal("column error was ignored")
		}
	})

	t.Run("no tables", func(t *testing.T) {
		db := openTestDB(t, filepath.Join(t.TempDir(), "state.sqlite"))
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		if _, changed, err := cleanDatabase("state.sqlite", nil, nil); err != nil || changed {
			t.Fatalf("empty database = changed %v, error %v", changed, err)
		}
	})

	t.Run("begin error", func(t *testing.T) {
		db := openTestDB(t, filepath.Join(t.TempDir(), "state.sqlite"))
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceTablesOnce(t)
		if _, _, err := cleanDatabase("state.sqlite", nil, nil); err == nil {
			t.Fatal("begin error was ignored")
		}
	})

	tests := []struct {
		name  string
		setup func(*testing.T)
	}{
		{
			name: "state delete error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteWhereFn, failingDelete(func(string) bool {
					return true
				}))
			},
		},
		{
			name: "rollout path delete error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteWhereFn, failingDelete(func(table string) bool {
					return table == "rollout_migration_skipped_rollouts"
				}))
			},
		},
		{
			name: "history delete error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteWhereFn, failingDelete(func(table string) bool {
					return table == "thread_history_projection_state"
				}))
			},
		},
		{
			name: "turn delete error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteTurnMetadataFn, func(sqlExecutor, map[string]map[string]bool, []string) (int64, error) {
					return 0, errors.New("turn delete failed")
				})
			},
		},
		{
			name: "history log delete error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteWhereFn, failingDelete(func(table string) bool {
					return table == "logs"
				}))
			},
		},
		{
			name: "commit error",
			setup: func(t *testing.T) {
				replaceCleanerDependency(t, &deleteWhereFn, func(sqlExecutor, map[string]map[string]bool, string, string, []string) (int64, error) {
					return 0, nil
				})
				replaceCleanerDependency(t, &deleteTurnMetadataFn, func(sqlExecutor, map[string]map[string]bool, []string) (int64, error) {
					return 0, nil
				})
				replaceCleanerDependency(t, &commitTx, func(*sql.Tx) error {
					return errors.New("commit failed")
				})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := openTestDB(t, filepath.Join(t.TempDir(), "state.sqlite"))
			replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
				return db, nil
			})
			replaceTablesOnce(t)
			test.setup(t)
			if _, _, err := cleanDatabase("state.sqlite", nil, nil); err == nil {
				t.Fatal("database error was ignored")
			}
		})
	}
}

func replaceTablesOnce(t *testing.T) {
	t.Helper()
	first := true
	replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
		if first {
			first = false
			return map[string]bool{"id": true}, nil
		}
		return map[string]bool{}, nil
	})
}

func failingDelete(match func(string) bool) func(sqlExecutor, map[string]map[string]bool, string, string, []string) (int64, error) {
	return func(_ sqlExecutor, _ map[string]map[string]bool, table, _ string, _ []string) (int64, error) {
		if match(table) {
			return 0, errors.New("delete failed for " + table)
		}
		return 0, nil
	}
}

func TestCleanAgyDatabaseErrorBranches(t *testing.T) {
	t.Run("stat error", func(t *testing.T) {
		replaceCleanerDependency(t, &statPath, func(string) (os.FileInfo, error) {
			return nil, errors.New("stat failed")
		})
		if _, _, err := cleanAgyDatabase("database.sqlite", nil); err == nil {
			t.Fatal("stat error was ignored")
		}
	})

	t.Run("open error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "database.sqlite")
		writeFile(t, path, "")
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return nil, errors.New("open failed")
		})
		if _, _, err := cleanAgyDatabase(path, nil); err == nil {
			t.Fatal("open error was ignored")
		}
	})

	t.Run("column error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "database.sqlite")
		db := openTestDB(t, path)
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
			return nil, errors.New("columns failed")
		})
		if _, _, err := cleanAgyDatabase(path, nil); err == nil {
			t.Fatal("column error was ignored")
		}
	})

	t.Run("begin error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "database.sqlite")
		db := openTestDB(t, path)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
			return map[string]bool{"conversation_id": true}, nil
		})
		if _, _, err := cleanAgyDatabase(path, []string{"id"}); err == nil {
			t.Fatal("begin error was ignored")
		}
	})

	t.Run("delete error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "database.sqlite")
		db := openTestDB(t, path)
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
			return map[string]bool{"conversation_id": true}, nil
		})
		replaceCleanerDependency(t, &deleteWhereFn, failingDelete(func(string) bool {
			return true
		}))
		if _, _, err := cleanAgyDatabase(path, []string{"id"}); err == nil {
			t.Fatal("delete error was ignored")
		}
	})

	t.Run("commit error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "database.sqlite")
		db := openTestDB(t, path)
		replaceCleanerDependency(t, &sqliteOpen, func(string, bool) (*sql.DB, error) {
			return db, nil
		})
		replaceCleanerDependency(t, &tableColumns, func(*sql.DB, string) (map[string]bool, error) {
			return map[string]bool{"conversation_id": true}, nil
		})
		replaceCleanerDependency(t, &deleteWhereFn, func(sqlExecutor, map[string]map[string]bool, string, string, []string) (int64, error) {
			return 0, nil
		})
		replaceCleanerDependency(t, &commitTx, func(*sql.Tx) error {
			return errors.New("commit failed")
		})
		if _, _, err := cleanAgyDatabase(path, []string{"id"}); err == nil {
			t.Fatal("commit error was ignored")
		}
	})
}
