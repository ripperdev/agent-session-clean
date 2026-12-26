package cleaner

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"agent-session-clean/internal/sqlitex"
)

func cleanDatabase(path string, ids map[string]struct{}, rolloutPaths []string) (int64, bool, error) {
	db, err := sqlitex.Open(path, false)
	if err != nil {
		return 0, false, err
	}
	defer db.Close()

	tables := make(map[string]map[string]bool)
	tableNames := []string{
		"facts",
		"guardian_review_feedback",
		"jobs",
		"logs",
		"queued_items",
		"queued_thread_revisions",
		"rollout_migration_skipped_rollouts",
		"session_model_ids",
		"stage1_outputs",
		"thread_attachments",
		"thread_dynamic_tools",
		"thread_goal_continuation_deferrals",
		"thread_goals",
		"thread_history_projection_state",
		"thread_items",
		"thread_read_receipts",
		"thread_realtime_items",
		"thread_spawn_edges",
		"thread_turns",
		"threads",
		"turns",
	}
	for _, table := range tableNames {
		columns, err := sqlitex.TableColumns(db, table)
		if err != nil {
			return 0, false, err
		}
		if len(columns) > 0 {
			tables[table] = columns
		}
	}
	if len(tables) == 0 {
		return 0, false, nil
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	idValues := sortedKeys(ids)
	var removed int64

	deleteIDs := func(table, column string) error {
		count, err := deleteWhere(tx, tables, table, column, idValues)
		removed += count
		return err
	}
	deletePaths := func(table, column string) error {
		count, err := deleteWhere(tx, tables, table, column, rolloutPaths)
		removed += count
		return err
	}

	// State database references. Explicit child deletes also cover old schemas
	// where foreign-key cascades may not have been enabled.
	for _, statement := range []struct {
		table  string
		column string
	}{
		{"guardian_review_feedback", "thread_id"},
		{"thread_attachments", "thread_id"},
		{"thread_dynamic_tools", "thread_id"},
		{"thread_read_receipts", "thread_id"},
		{"session_model_ids", "session_id"},
		{"thread_spawn_edges", "parent_thread_id"},
		{"thread_spawn_edges", "child_thread_id"},
		{"threads", "id"},
	} {
		if err := deleteIDs(statement.table, statement.column); err != nil {
			return 0, false, err
		}
	}
	if err := deletePaths("rollout_migration_skipped_rollouts", "rollout_path"); err != nil {
		return 0, false, err
	}

	// Paginated thread history.
	for _, table := range []string{
		"thread_history_projection_state",
		"thread_realtime_items",
		"thread_items",
		"thread_turns",
	} {
		if err := deleteIDs(table, "thread_id"); err != nil {
			return 0, false, err
		}
	}

	// Turn metadata stores the session ID in turns.rollout.
	turnRows, err := deleteTurnMetadata(tx, tables, idValues)
	if err != nil {
		return 0, false, err
	}
	removed += turnRows

	for _, statement := range []struct {
		table  string
		column string
	}{
		{"logs", "thread_id"},
		{"thread_goal_continuation_deferrals", "thread_id"},
		{"thread_goals", "thread_id"},
		{"stage1_outputs", "thread_id"},
		{"jobs", "job_key"},
		{"queued_items", "thread_id"},
		{"queued_thread_revisions", "thread_id"},
	} {
		if err := deleteIDs(statement.table, statement.column); err != nil {
			return 0, false, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return removed, removed > 0, nil
}

func deleteWhere(
	tx *sql.Tx,
	tables map[string]map[string]bool,
	table string,
	column string,
	values []string,
) (int64, error) {
	columns, ok := tables[table]
	if !ok || !columns[column] || len(values) == 0 {
		return 0, nil
	}

	const batchSize = 350
	var total int64
	for start := 0; start < len(values); start += batchSize {
		end := min(start+batchSize, len(values))
		batch := values[start:end]
		args := make([]any, len(batch))
		placeholders := make([]string, len(batch))
		for i, value := range batch {
			args[i] = value
			placeholders[i] = "?"
		}
		query := fmt.Sprintf(
			"DELETE FROM %s WHERE %s IN (%s)",
			sqlitex.QuoteIdent(table),
			sqlitex.QuoteIdent(column),
			strings.Join(placeholders, ","),
		)
		res, err := tx.Exec(query, args...)
		if err != nil {
			return total, err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += count
	}
	return total, nil
}

func deleteTurnMetadata(
	tx *sql.Tx,
	tables map[string]map[string]bool,
	ids []string,
) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	turnColumns, turnsExist := tables["turns"]
	factColumns, factsExist := tables["facts"]
	if !turnsExist || !turnColumns["rollout"] {
		return 0, nil
	}

	const batchSize = 350
	var removed int64
	for start := 0; start < len(ids); start += batchSize {
		end := min(start+batchSize, len(ids))
		batch := ids[start:end]
		args := make([]any, len(batch))
		placeholders := make([]string, len(batch))
		for i, id := range batch {
			args[i] = id
			placeholders[i] = "?"
		}
		if factsExist && factColumns["turn"] {
			query := fmt.Sprintf(
				"DELETE FROM facts WHERE turn IN (SELECT id FROM turns WHERE rollout IN (%s))",
				strings.Join(placeholders, ","),
			)
			res, err := tx.Exec(query, args...)
			if err != nil {
				return removed, err
			}
			count, err := res.RowsAffected()
			if err != nil {
				return removed, err
			}
			removed += count
		}
		query := fmt.Sprintf(
			"DELETE FROM turns WHERE rollout IN (%s)",
			strings.Join(placeholders, ","),
		)
		res, err := tx.Exec(query, args...)
		if err != nil {
			return removed, err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return removed, err
		}
		removed += count
	}
	return removed, nil
}

func vacuumSQLite(path string) error {
	return sqlitex.Vacuum(path)
}

func sortedKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
