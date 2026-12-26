package sqlitex

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type columnRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close() error
}

var (
	openSQL   = sql.Open
	execSQL   = func(db *sql.DB, query string) (sql.Result, error) { return db.Exec(query) }
	queryRows = func(db *sql.DB, table string) (columnRows, error) {
		return db.Query("PRAGMA table_info(" + QuoteIdent(table) + ")")
	}
)

// Open opens a Codex SQLite database with conservative concurrency settings.
func Open(path string, readOnly bool) (*sql.DB, error) {
	db, err := openSQL("sqlite", dsn(path, readOnly))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func dsn(path string, readOnly bool) string {
	u := &url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(path),
	}
	q := u.Query()
	if readOnly {
		q.Set("mode", "ro")
	}
	q.Add("_pragma", "busy_timeout(5000)")
	if !readOnly {
		q.Add("_pragma", "foreign_keys(1)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// TableColumns returns column names for a table. A missing table returns an
// empty map and no error.
func TableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := queryRows(db, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			columnTyp string
			notNull   int
			defaultV  any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &columnTyp, &notNull, &defaultV, &pk); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return columns, nil
}

// QuoteIdent safely quotes a SQLite identifier.
func QuoteIdent(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// Checkpoint asks SQLite to fold the WAL back into the main database.
func Checkpoint(db *sql.DB) error {
	_, err := execSQL(db, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// Vacuum rebuilds a database after rows have been deleted.
func Vacuum(path string) error {
	db, err := Open(path, false)
	if err != nil {
		return err
	}
	defer db.Close()

	if _, err := execSQL(db, "VACUUM"); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	if _, err := execSQL(db, "PRAGMA optimize"); err != nil {
		return fmt.Errorf("optimize: %w", err)
	}
	if err := Checkpoint(db); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	return nil
}
