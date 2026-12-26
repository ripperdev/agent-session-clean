package cleaner

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
	"agent-session-clean/internal/sqlitex"
)

type tempFile interface {
	Name() string
	Chmod(mode fs.FileMode) error
	Write(data []byte) (int, error)
	Sync() error
	Close() error
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

var (
	lstatPath = os.Lstat
	statPath  = os.Stat
	readData  = os.ReadFile
	readDir   = os.ReadDir
	remove    = os.Remove
	removeAll = os.RemoveAll
	rename    = os.Rename
	pathAbs   = filepath.Abs
	pathRel   = filepath.Rel

	walkDir   = filepath.WalkDir
	entryInfo = func(entry fs.DirEntry) (fs.FileInfo, error) {
		return entry.Info()
	}

	createTemp = func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	}
	chmodTemp = func(file tempFile, mode fs.FileMode) error {
		return file.Chmod(mode)
	}
	writeTemp = func(file tempFile, data []byte) (int, error) {
		return file.Write(data)
	}
	syncTemp = func(file tempFile) error {
		return file.Sync()
	}
	closeTemp = func(file tempFile) error {
		return file.Close()
	}

	lockAcquire           = filelock.Acquire
	sqliteOpen            = sqlitex.Open
	tableColumns          = sqlitex.TableColumns
	beginTx               = func(db *sql.DB) (*sql.Tx, error) { return db.Begin() }
	commitTx              = func(tx *sql.Tx) error { return tx.Commit() }
	deleteWhereFn         = deleteWhere
	deleteTurnMetadataFn  = deleteTurnMetadata
	vacuumSQLiteFn        = vacuumSQLite
	discoverDatabasesFn   = discoverDatabases
	cleanDatabaseFn       = cleanDatabase
	cleanAgyDatabaseFn    = cleanAgyDatabase
	agyActiveSessionIDsFn = catalog.AgyActiveSessionIDs
	rewriteAgyIndexesFn   = rewriteAgyIndexes
	removeAgyDataFn       = removeAgyData
	removeSessionFilesFn  = removeSessionFiles
	rewriteJSONLIndexFn   = rewriteJSONLIndex
	vacuumDatabaseFn      = vacuumDatabase
	marshalJSON           = json.Marshal
	marshalJSONIndent     = json.MarshalIndent
)
