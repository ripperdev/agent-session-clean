package sqlitex

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRows struct {
	next    []bool
	scanErr error
	rowErr  error
	closed  bool
}

func (r *fakeRows) Next() bool {
	if len(r.next) == 0 {
		return false
	}
	value := r.next[0]
	r.next = r.next[1:]
	return value
}

func (r *fakeRows) Scan(...any) error {
	return r.scanErr
}

func (r *fakeRows) Err() error {
	return r.rowErr
}

func (r *fakeRows) Close() error {
	r.closed = true
	return nil
}

func TestOpenAndDSN(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE sample (id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	readOnly, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := readOnly.Close(); err != nil {
		t.Fatal(err)
	}

	readDSN := dsn(path, true)
	if !strings.Contains(readDSN, "mode=ro") || strings.Contains(readDSN, "foreign_keys") {
		t.Fatalf("read-only DSN = %q", readDSN)
	}
	writeDSN := dsn(path, false)
	if strings.Contains(writeDSN, "mode=ro") || !strings.Contains(writeDSN, "foreign_keys") {
		t.Fatalf("write DSN = %q", writeDSN)
	}
}

func TestOpenErrors(t *testing.T) {
	originalOpen := openSQL
	t.Cleanup(func() { openSQL = originalOpen })

	openSQL = func(string, string) (*sql.DB, error) {
		return nil, errors.New("open failed")
	}
	if _, err := Open("state.sqlite", false); err == nil || !strings.Contains(err.Error(), "open failed") {
		t.Fatalf("Open error = %v", err)
	}

	openSQL = originalOpen
	missing := filepath.Join(t.TempDir(), "missing", "state.sqlite")
	if _, err := Open(missing, true); err == nil {
		t.Fatal("Open unexpectedly succeeded for missing database")
	}
}

func TestTableColumns(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE sample (
		id TEXT,
		count INTEGER,
		note TEXT DEFAULT ""
	)`); err != nil {
		t.Fatal(err)
	}

	columns, err := TableColumns(db, "sample")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"id", "count", "note"} {
		if !columns[name] {
			t.Errorf("TableColumns missing %q: %v", name, columns)
		}
	}
	missing, err := TableColumns(db, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("missing table columns = %v", missing)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := TableColumns(db, "sample"); err == nil {
		t.Fatal("TableColumns on closed DB unexpectedly succeeded")
	}
}

func TestTableColumnsRowErrors(t *testing.T) {
	originalQuery := queryRows
	t.Cleanup(func() { queryRows = originalQuery })

	t.Run("query error", func(t *testing.T) {
		queryRows = func(*sql.DB, string) (columnRows, error) {
			return nil, errors.New("query failed")
		}
		if _, err := TableColumns(nil, "table"); err == nil || err.Error() != "query failed" {
			t.Fatalf("TableColumns error = %v", err)
		}
	})

	t.Run("scan error", func(t *testing.T) {
		rows := &fakeRows{next: []bool{true}, scanErr: errors.New("scan failed")}
		queryRows = func(*sql.DB, string) (columnRows, error) {
			return rows, nil
		}
		if _, err := TableColumns(nil, "table"); err == nil || err.Error() != "scan failed" {
			t.Fatalf("TableColumns error = %v", err)
		}
		if !rows.closed {
			t.Fatal("rows were not closed")
		}
	})

	t.Run("rows error", func(t *testing.T) {
		rows := &fakeRows{rowErr: errors.New("rows failed")}
		queryRows = func(*sql.DB, string) (columnRows, error) {
			return rows, nil
		}
		if _, err := TableColumns(nil, "table"); err == nil || err.Error() != "rows failed" {
			t.Fatalf("TableColumns error = %v", err)
		}
	})
}

func TestQuoteCheckpointAndVacuum(t *testing.T) {
	if got := QuoteIdent(`a"b`); got != `"a""b"` {
		t.Fatalf("QuoteIdent = %q", got)
	}

	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE sample (id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := Checkpoint(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Checkpoint(db); err == nil {
		t.Fatal("Checkpoint on closed DB unexpectedly succeeded")
	}
	if err := Vacuum(path); err != nil {
		t.Fatal(err)
	}
}

func TestVacuumAndCheckpointErrors(t *testing.T) {
	originalOpen := openSQL
	originalExec := execSQL
	t.Cleanup(func() {
		openSQL = originalOpen
		execSQL = originalExec
	})

	openSQL = func(string, string) (*sql.DB, error) {
		return nil, errors.New("open failed")
	}
	if err := Vacuum("state.sqlite"); err == nil || !strings.Contains(err.Error(), "open failed") {
		t.Fatalf("Vacuum open error = %v", err)
	}

	openSQL = originalOpen
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		query string
		want  string
	}{
		{"VACUUM", "vacuum:"},
		{"PRAGMA optimize", "optimize:"},
		{"PRAGMA wal_checkpoint(TRUNCATE)", "checkpoint:"},
	} {
		execSQL = func(_ *sql.DB, actual string) (sql.Result, error) {
			if actual == test.query {
				return nil, errors.New("exec failed")
			}
			return fakeResult(0), nil
		}
		err := Vacuum(path)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("Vacuum %s error = %v", test.query, err)
		}
	}

	execSQL = func(*sql.DB, string) (sql.Result, error) {
		return nil, errors.New("checkpoint failed")
	}
	if err := Checkpoint(nil); err == nil || err.Error() != "checkpoint failed" {
		t.Fatalf("Checkpoint error = %v", err)
	}
}

type fakeResult int64

func (r fakeResult) LastInsertId() (int64, error) {
	return int64(r), nil
}

func (r fakeResult) RowsAffected() (int64, error) {
	return int64(r), nil
}
