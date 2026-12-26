package cleaner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/filelock"
	"agent-session-clean/internal/sqlitex"
)

func cleanAgy(
	home string,
	sessions []catalog.Session,
	options Options,
	progress io.Writer,
) (Result, error) {
	result := Result{Sessions: len(sessions)}
	ids := make(map[string]struct{}, len(sessions))
	for _, session := range sessions {
		if session.Active {
			return result, fmt.Errorf("Agy 会话 %s 正在使用中，已停止清理", session.ID)
		}
		ids[session.ID] = struct{}{}
	}

	globalLock, err := filelock.Acquire(filepath.Join(home, ".agent-session-clean.lock"), 0)
	if err != nil {
		if errors.Is(err, filelock.ErrBusy) {
			return result, errors.New("已有另一个 agent-session-clean 实例正在运行")
		}
		return result, fmt.Errorf("获取 Agy 清理锁失败: %w", err)
	}
	defer globalLock.Release()

	active, activeWarnings := catalog.AgyActiveSessionIDs(home)
	result.Warnings = append(result.Warnings, activeWarnings...)
	for id := range ids {
		if _, isActive := active[id]; isActive {
			return result, fmt.Errorf("Agy 会话 %s 正在使用中，已停止清理", id)
		}
	}

	idValues := sortedStringSet(ids)

	databasePath := filepath.Join(home, "conversation_summaries.db")
	databaseBefore := databaseDiskSize(databasePath)
	printProgress(progress, "正在清理 Agy SQLite 会话索引...")
	databaseRows, databaseChanged, err := cleanAgyDatabase(databasePath, idValues)
	if err != nil {
		return result, fmt.Errorf("清理 Agy 会话数据库失败: %w", err)
	}
	if databaseChanged {
		result.DatabaseRows += databaseRows
		result.DatabasesChanged++
	}

	printProgress(progress, "正在更新 Agy 会话缓存与历史索引...")
	indexEntries, indexWarnings, indexErr := rewriteAgyIndexes(home, ids)
	result.IndexEntries += indexEntries
	result.Warnings = append(result.Warnings, indexWarnings...)
	if indexErr != nil {
		return result, indexErr
	}

	printProgress(progress, "正在删除 Agy 会话目录...")
	removed, removedBytes, removeWarnings, removeErr := removeAgyData(home, sessions, ids)
	result.SessionFiles += removed
	result.SessionBytes += removedBytes
	result.Warnings = append(result.Warnings, removeWarnings...)

	if options.Vacuum && databaseChanged {
		printProgress(progress, "正在压缩 Agy SQLite 数据库...")
		if err := vacuumDatabase(databasePath); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("压缩 %s 失败: %v", filepath.Base(databasePath), err))
		} else if after := databaseDiskSize(databasePath); databaseBefore > after {
			result.DatabaseBytesFreed += databaseBefore - after
		}
	}

	return result, removeErr
}

func cleanAgyDatabase(path string, ids []string) (int64, bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}

	db, err := sqlitex.Open(path, false)
	if err != nil {
		return 0, false, err
	}
	defer db.Close()

	tables := make(map[string]map[string]bool)
	for _, table := range []string{"conversation_parents", "conversation_summaries", "conversations_fts"} {
		columns, err := sqlitex.TableColumns(db, table)
		if err != nil {
			return 0, false, err
		}
		if len(columns) > 0 {
			tables[table] = columns
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	var removed int64
	for _, statement := range []struct {
		table  string
		column string
	}{
		{"conversations_fts", "conversation_id"},
		{"conversation_parents", "conversation_id"},
		{"conversation_parents", "parent_id"},
		{"conversation_summaries", "conversation_id"},
	} {
		count, err := deleteWhere(tx, tables, statement.table, statement.column, ids)
		if err != nil {
			return 0, false, err
		}
		removed += count
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return removed, removed > 0, nil
}

func rewriteAgyIndexes(
	home string,
	ids map[string]struct{},
) (int, []string, error) {
	var removed int
	var warnings []string

	count, err := rewriteAgyMetadataCache(
		filepath.Join(home, "cache", "conversation_metadata.json"),
		ids,
	)
	if err != nil {
		return removed, warnings, fmt.Errorf("更新 Agy 会话元数据缓存失败: %w", err)
	}
	removed += count

	count, err = rewriteAgyLastConversations(
		filepath.Join(home, "cache", "last_conversations.json"),
		ids,
	)
	if err != nil {
		return removed, warnings, fmt.Errorf("更新 Agy 最近会话缓存失败: %w", err)
	}
	removed += count

	count, err = rewriteAgyWorkingSet(
		filepath.Join(home, "cache", "agent_view_working_set.json"),
		ids,
	)
	if err != nil {
		return removed, warnings, fmt.Errorf("更新 Agy 工作集缓存失败: %w", err)
	}
	removed += count

	count, err = rewriteJSONLIndex(filepath.Join(home, "history.jsonl"), "conversationId", ids)
	if err != nil {
		return removed, warnings, fmt.Errorf("更新 Agy history.jsonl 失败: %w", err)
	}
	removed += count

	protoPath := filepath.Join(home, "jetbox_summaries_proto.pb")
	if removedProto, err := removeAgySummaryProto(protoPath, ids); err != nil {
		warnings = append(warnings, fmt.Sprintf("清理 Agy 会话摘要缓存失败: %v", err))
	} else if removedProto {
		removed++
	}

	return removed, warnings, nil
}

func rewriteAgyMetadataCache(path string, ids map[string]struct{}) (int, error) {
	return rewriteJSONFile(path, func(data []byte) ([]byte, int, error) {
		var root map[string]json.RawMessage
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, 0, err
		}
		var conversations map[string]json.RawMessage
		if err := json.Unmarshal(root["conversations"], &conversations); err != nil {
			return nil, 0, err
		}
		removed := 0
		for id := range conversations {
			if _, exists := ids[strings.ToLower(id)]; exists {
				delete(conversations, id)
				removed++
			}
		}
		if removed == 0 {
			return nil, 0, nil
		}
		encoded, err := json.Marshal(conversations)
		if err != nil {
			return nil, 0, err
		}
		root["conversations"] = encoded
		result, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return nil, 0, err
		}
		return append(result, '\n'), removed, nil
	})
}

func rewriteAgyLastConversations(path string, ids map[string]struct{}) (int, error) {
	return rewriteJSONFile(path, func(data []byte) ([]byte, int, error) {
		var conversations map[string]string
		if err := json.Unmarshal(data, &conversations); err != nil {
			return nil, 0, err
		}
		removed := 0
		for workspace, id := range conversations {
			if _, exists := ids[strings.ToLower(id)]; exists {
				delete(conversations, workspace)
				removed++
			}
		}
		if removed == 0 {
			return nil, 0, nil
		}
		result, err := json.MarshalIndent(conversations, "", "  ")
		if err != nil {
			return nil, 0, err
		}
		return append(result, '\n'), removed, nil
	})
}

func rewriteAgyWorkingSet(path string, ids map[string]struct{}) (int, error) {
	return rewriteJSONFile(path, func(data []byte) ([]byte, int, error) {
		var working []string
		if err := json.Unmarshal(data, &working); err != nil {
			return nil, 0, err
		}
		kept := make([]string, 0, len(working))
		removed := 0
		for _, id := range working {
			if _, exists := ids[strings.ToLower(id)]; exists {
				removed++
				continue
			}
			kept = append(kept, id)
		}
		if removed == 0 {
			return nil, 0, nil
		}
		result, err := json.MarshalIndent(kept, "", "  ")
		if err != nil {
			return nil, 0, err
		}
		return append(result, '\n'), removed, nil
	})
}

func rewriteJSONFile(
	path string,
	transform func([]byte) ([]byte, int, error),
) (int, error) {
	for attempt := 0; attempt < 3; attempt++ {
		before, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
			return 0, fmt.Errorf("%s 不是普通文件", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		updated, removed, err := transform(data)
		if err != nil || removed == 0 {
			return removed, err
		}
		tempPath, err := writeTempFile(path, updated, before.Mode().Perm())
		if err != nil {
			return 0, err
		}
		after, err := os.Stat(path)
		if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			_ = os.Remove(tempPath)
			continue
		}
		if err := os.Rename(tempPath, path); err != nil {
			_ = os.Remove(tempPath)
			return 0, err
		}
		return removed, nil
	}
	return 0, errors.New("文件在改写期间持续变化，请稍后重试")
}

func removeAgySummaryProto(path string, ids map[string]struct{}) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for id := range ids {
		if bytes.Contains(data, []byte(id)) {
			if err := os.Remove(path); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

func removeAgyData(
	home string,
	sessions []catalog.Session,
	ids map[string]struct{},
) (int, int64, []string, error) {
	brainRoot := filepath.Join(home, "brain")
	paths := make(map[string]struct{})
	var warnings []string
	var errs []error

	for _, session := range sessions {
		candidate := ""
		if session.DataPath != "" {
			candidate = cleanAbsolute(session.DataPath)
		}
		if candidate == "" || !within(brainRoot, candidate) || strings.ToLower(filepath.Base(candidate)) != session.ID {
			candidate = filepath.Join(brainRoot, session.ID)
		}
		if within(brainRoot, candidate) && strings.ToLower(filepath.Base(candidate)) == session.ID {
			paths[candidate] = struct{}{}
		}
	}

	sortedPaths := make([]string, 0, len(paths))
	for path := range paths {
		sortedPaths = append(sortedPaths, path)
	}
	sort.Strings(sortedPaths)

	var removed int
	var removedBytes int64
	for _, path := range sortedPaths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("读取 Agy 会话目录 %s 失败: %w", path, err))
			continue
		}
		size := info.Size()
		if info.IsDir() {
			size = agyPathBytes(path)
		}
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("删除 Agy 会话目录 %s 失败: %w", path, err))
			continue
		}
		removed++
		removedBytes += size
	}

	savedRemoved, savedBytes, savedWarnings := removeAgySavedEntries(home, ids)
	removed += savedRemoved
	removedBytes += savedBytes
	warnings = append(warnings, savedWarnings...)

	if len(errs) > 0 {
		return removed, removedBytes, warnings, errors.Join(errs...)
	}
	return removed, removedBytes, warnings, nil
}

func removeAgySavedEntries(home string, ids map[string]struct{}) (int, int64, []string) {
	root := filepath.Join(home, "conversations")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, []string{fmt.Sprintf("读取 Agy 已保存会话目录失败: %v", err)}
	}

	var removed int
	var removedBytes int64
	var warnings []string
	for _, entry := range entries {
		name := entry.Name()
		matched := false
		for id := range ids {
			if name == id ||
				strings.HasPrefix(name, id+".") ||
				strings.HasPrefix(name, id+"-") ||
				strings.HasPrefix(name, id+"_") {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		path := filepath.Join(root, name)
		size := int64(0)
		if info, err := os.Lstat(path); err == nil {
			if info.IsDir() {
				size = agyPathBytes(path)
			} else {
				size = info.Size()
			}
		}
		if err := os.RemoveAll(path); err != nil {
			warnings = append(warnings, fmt.Sprintf("删除 Agy 已保存会话 %s 失败: %v", name, err))
			continue
		}
		removed++
		removedBytes += size
	}
	return removed, removedBytes, warnings
}

func agyPathBytes(root string) int64 {
	var size int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !entry.IsDir() {
			if info, infoErr := entry.Info(); infoErr == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

func sortedStringSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
