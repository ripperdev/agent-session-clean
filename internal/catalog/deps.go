package catalog

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"

	"agent-session-clean/internal/filelock"
	"agent-session-clean/internal/sqlitex"
)

type threadRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close() error
}

var (
	userHomeDir = os.UserHomeDir
	pathAbs     = filepath.Abs
	pathRel     = filepath.Rel
	statPath    = os.Stat
	readDir     = os.ReadDir
	readFile    = os.ReadFile
	openFile    = os.Open
	walkDir     = filepath.WalkDir
	entryInfo   = func(entry fs.DirEntry) (fs.FileInfo, error) {
		return entry.Info()
	}
	lockHeld                  = filelock.IsHeld
	discoverRolloutFilesFn    = discoverRolloutFiles
	discoverAgyBrainEntriesFn = discoverAgyBrainEntries

	sqliteOpen         = sqlitex.Open
	sqliteTableColumns = sqlitex.TableColumns
	queryThreadRows    = func(db *sql.DB, query string) (threadRows, error) {
		return db.Query(query)
	}
)
