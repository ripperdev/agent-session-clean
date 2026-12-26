package cleaner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
)

// cleanCodex permanently removes selected Codex sessions and their references.
func cleanCodex(
	home string,
	sessions []catalog.Session,
	options Options,
	progress io.Writer,
) (Result, error) {
	result := Result{Sessions: len(sessions)}
	if len(sessions) == 0 {
		return result, nil
	}
	for _, session := range sessions {
		if !safeIDPattern.MatchString(session.ID) || session.ID == "." || session.ID == ".." {
			return result, fmt.Errorf("无效的会话 ID %q", session.ID)
		}
	}

	ids, allPaths, trustedPaths := collectTargets(home, sessions)
	if len(ids) == 0 {
		return result, errors.New("没有可清理的会话 ID")
	}

	globalLock, err := filelock.Acquire(filepath.Join(home, ".agent-session-clean.lock"), 0)
	if err != nil {
		if errors.Is(err, filelock.ErrBusy) {
			return result, errors.New("已有另一个 agent-session-clean 实例正在运行")
		}
		return result, fmt.Errorf("获取清理锁失败: %w", err)
	}
	defer globalLock.Release()

	sessionLocks, err := lockSessions(home, ids)
	if err != nil {
		return result, err
	}
	defer releaseSessionLocks(sessionLocks)

	databasePaths, err := discoverDatabases(home)
	if err != nil {
		return result, err
	}

	beforeSizes := make(map[string]int64, len(databasePaths))
	for _, path := range databasePaths {
		beforeSizes[path] = databaseDiskSize(path)
	}

	printProgress(progress, "正在清理 SQLite 索引与历史记录...")
	changedDatabases := make([]string, 0)
	for _, path := range databasePaths {
		rows, changed, err := cleanDatabase(path, ids, allPaths)
		if err != nil {
			return result, fmt.Errorf("清理数据库 %s 失败: %w", filepath.Base(path), err)
		}
		if changed {
			result.DatabaseRows += rows
			result.DatabasesChanged++
			changedDatabases = append(changedDatabases, path)
		}
	}

	printProgress(progress, "正在更新 JSONL 索引...")
	indexLock, err := filelock.Acquire(filepath.Join(home, "session_index.jsonl.lock"), 5*time.Second)
	if err != nil {
		if errors.Is(err, filelock.ErrBusy) {
			return result, errors.New("Codex 正在写入会话索引，请稍后重试")
		}
		return result, fmt.Errorf("获取会话索引锁失败: %w", err)
	}
	indexEntries, indexErr := rewriteJSONLIndex(filepath.Join(home, "session_index.jsonl"), "id", ids)
	historyEntries, historyErr := rewriteJSONLIndex(filepath.Join(home, "history.jsonl"), "session_id", ids)
	_ = indexLock.Release()
	if indexErr != nil {
		return result, fmt.Errorf("更新 session_index.jsonl 失败: %w", indexErr)
	}
	if historyErr != nil {
		return result, fmt.Errorf("更新 history.jsonl 失败: %w", historyErr)
	}
	result.IndexEntries = indexEntries + historyEntries

	printProgress(progress, "正在删除会话文件及附属文件...")
	fileResult, fileErr := removeSessionFiles(home, ids, trustedPaths)
	result.SessionFiles += fileResult.files
	result.SessionBytes += fileResult.bytes
	result.Warnings = append(result.Warnings, fileResult.warnings...)

	if options.Vacuum {
		printProgress(progress, "正在压缩 SQLite 数据库...")
		for _, path := range changedDatabases {
			if err := vacuumDatabase(path); err != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("压缩 %s 失败: %v", filepath.Base(path), err))
				continue
			}
			after := databaseDiskSize(path)
			if beforeSizes[path] > after {
				result.DatabaseBytesFreed += beforeSizes[path] - after
			}
		}
	}

	if fileErr != nil {
		return result, fileErr
	}
	return result, nil
}

func collectTargets(home string, sessions []catalog.Session) (map[string]struct{}, []string, map[string]struct{}) {
	ids := make(map[string]struct{}, len(sessions))
	allPaths := make(map[string]struct{}, len(sessions))
	trustedPaths := make(map[string]struct{}, len(sessions))
	sessionsRoot := filepath.Join(home, "sessions")

	for _, session := range sessions {
		if !safeIDPattern.MatchString(session.ID) || session.ID == "." || session.ID == ".." {
			continue
		}
		ids[session.ID] = struct{}{}
		if session.DataPath == "" {
			continue
		}
		absolute := cleanAbsolute(session.DataPath)
		allPaths[absolute] = struct{}{}
		if within(sessionsRoot, absolute) {
			trustedPaths[absolute] = struct{}{}
		}
	}

	allPathList := make([]string, 0, len(allPaths))
	for path := range allPaths {
		allPathList = append(allPathList, path)
	}
	sort.Strings(allPathList)
	return ids, allPathList, trustedPaths
}

type heldSessionLock struct {
	id   string
	path string
	lock *filelock.Lock
}

func lockSessions(home string, ids map[string]struct{}) ([]heldSessionLock, error) {
	lockDir := filepath.Join(home, "thread-writer-locks")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建会话锁目录失败: %w", err)
	}

	sortedIDs := make([]string, 0, len(ids))
	for id := range ids {
		sortedIDs = append(sortedIDs, id)
	}
	sort.Strings(sortedIDs)

	held := make([]heldSessionLock, 0, len(sortedIDs))
	for _, id := range sortedIDs {
		path := filepath.Join(lockDir, id+".lock")
		lock, err := filelock.Acquire(path, 0)
		if err != nil {
			releaseSessionLocks(held)
			if errors.Is(err, filelock.ErrBusy) {
				return nil, fmt.Errorf("会话 %s 正在被 Codex 使用，已停止清理", id)
			}
			return nil, fmt.Errorf("锁定会话 %s 失败: %w", id, err)
		}
		held = append(held, heldSessionLock{id: id, path: path, lock: lock})
	}
	return held, nil
}

func releaseSessionLocks(held []heldSessionLock) {
	for i := len(held) - 1; i >= 0; i-- {
		_ = held[i].lock.Release()
		_ = os.Remove(held[i].path)
	}
}

func discoverDatabases(home string) ([]string, error) {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, fmt.Errorf("读取 Codex 数据目录失败: %w", err)
	}
	var paths []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".sqlite") {
			continue
		}
		paths = append(paths, filepath.Join(home, entry.Name()))
	}
	sort.Strings(paths)
	return paths, nil
}

func vacuumDatabase(path string) error {
	return vacuumSQLite(path)
}

func printProgress(w io.Writer, message string) {
	if w != nil {
		fmt.Fprintln(w, message)
	}
}

func databaseDiskSize(path string) int64 {
	var size int64
	for _, candidate := range []string{path, path + "-wal"} {
		if info, err := os.Stat(candidate); err == nil {
			size += info.Size()
		}
	}
	return size
}

func cleanAbsolute(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(absolute)
}

func within(root, target string) bool {
	root = cleanAbsolute(root)
	target = cleanAbsolute(target)
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
