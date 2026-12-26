package catalog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"

	"agent-session-clean/internal/sqlitex"
)

type threadMeta struct {
	id          string
	rolloutPath string
	title       string
	name        string
	cwd         string
	createdAt   time.Time
	updatedAt   time.Time
	pinned      bool
	archived    bool
}

var stateDBPattern = regexp.MustCompile(`^state_(\d+)\.sqlite$`)

func loadThreadMetadata(home string) (map[string]threadMeta, []string) {
	result := make(map[string]threadMeta)
	entries, err := os.ReadDir(home)
	if err != nil {
		return result, []string{fmt.Sprintf("读取 Codex 数据目录失败: %v", err)}
	}

	type candidate struct {
		name    string
		version int
	}
	var databases []candidate
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := stateDBPattern.FindStringSubmatch(entry.Name())
		if len(match) != 2 {
			continue
		}
		version, err := strconv.Atoi(match[1])
		if err != nil {
			continue
		}
		databases = append(databases, candidate{name: entry.Name(), version: version})
	}
	sort.Slice(databases, func(i, j int) bool {
		return databases[i].version > databases[j].version
	})

	var warnings []string
	for _, candidate := range databases {
		path := filepath.Join(home, candidate.name)
		rows, err := readThreadRows(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("读取 %s 失败: %v", candidate.name, err))
			continue
		}
		for _, row := range rows {
			if row.id == "" {
				continue
			}
			if _, exists := result[row.id]; !exists {
				result[row.id] = row
			}
		}
	}
	return result, warnings
}

func readThreadRows(path string) ([]threadMeta, error) {
	db, err := sqlitex.Open(path, true)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	columns, err := sqlitex.TableColumns(db, "threads")
	if err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, nil
	}
	if !columns["id"] {
		return nil, errors.New("threads 表缺少 id 列")
	}

	textColumn := func(name string) string {
		if columns[name] {
			return "CAST(COALESCE(" + sqlitex.QuoteIdent(name) + ",'') AS TEXT)"
		}
		return "''"
	}
	intColumn := func(name string) string {
		if columns[name] {
			return "CAST(COALESCE(" + sqlitex.QuoteIdent(name) + ",0) AS INTEGER)"
		}
		return "0"
	}

	query := "SELECT " +
		textColumn("id") + ", " +
		textColumn("rollout_path") + ", " +
		textColumn("title") + ", " +
		textColumn("name") + ", " +
		textColumn("cwd") + ", " +
		intColumn("created_at") + ", " +
		intColumn("updated_at") + ", " +
		intColumn("created_at_ms") + ", " +
		intColumn("updated_at_ms") + ", " +
		intColumn("archived") + ", " +
		intColumn("is_pinned") +
		" FROM threads"

	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []threadMeta
	for rows.Next() {
		var (
			row                                      threadMeta
			createdSec, updatedSec                   int64
			createdMS, updatedMS, archived, isPinned int64
		)
		if err := rows.Scan(
			&row.id,
			&row.rolloutPath,
			&row.title,
			&row.name,
			&row.cwd,
			&createdSec,
			&updatedSec,
			&createdMS,
			&updatedMS,
			&archived,
			&isPinned,
		); err != nil {
			return nil, err
		}
		row.createdAt = unixMillis(createdMS, createdSec)
		row.updatedAt = unixMillis(updatedMS, updatedSec)
		row.archived = archived != 0
		row.pinned = isPinned != 0
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func unixMillis(millis, seconds int64) time.Time {
	if millis > 0 {
		return time.UnixMilli(millis)
	}
	if seconds > 0 {
		return time.Unix(seconds, 0)
	}
	return time.Time{}
}
