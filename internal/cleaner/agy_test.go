package cleaner

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/sqlitex"
)

const (
	agyTargetID = "8f8e0d80-1111-4222-8333-444444444451"
	agyKeepID   = "8f8e0d80-1111-4222-8333-444444444452"
)

func TestCleanAgyRemovesSessionAndLocalIndexes(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")

	home := t.TempDir()
	targetBrain := filepath.Join(home, "brain", agyTargetID)
	keepBrain := filepath.Join(home, "brain", agyKeepID)
	writeFile(t, filepath.Join(targetBrain, "scratch", "target.bin"), strings.Repeat("target", 200))
	writeFile(t, filepath.Join(keepBrain, "scratch", "keep.bin"), "keep")

	metadata, err := json.MarshalIndent(map[string]any{
		"conversations": map[string]any{
			agyTargetID: map[string]any{"summary": map[string]any{"ID": agyTargetID, "Title": "target"}},
			agyKeepID:   map[string]any{"summary": map[string]any{"ID": agyKeepID, "Title": "keep"}},
		},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "cache", "conversation_metadata.json"), string(metadata)+"\n")
	writeFile(t, filepath.Join(home, "cache", "last_conversations.json"),
		`{"`+agyTargetID+`":"`+agyTargetID+`","/keep":"`+agyKeepID+`"}`+"\n")
	writeFile(t, filepath.Join(home, "cache", "agent_view_working_set.json"),
		`["`+agyTargetID+`","`+agyKeepID+`"]`+"\n")
	writeFile(t, filepath.Join(home, "history.jsonl"), strings.Join([]string{
		`{"display":"remove","conversationId":"` + agyTargetID + `"}`,
		`{"display":"keep","conversationId":"` + agyKeepID + `"}`,
		`{"display":"remove again","conversationId":"` + agyTargetID + `"}`,
	}, "\n")+"\n")
	writeFile(t, filepath.Join(home, "jetbox_summaries_proto.pb"), "cache:"+agyTargetID+":"+agyKeepID)
	writeFile(t, filepath.Join(home, "conversations", agyTargetID+".sqlite"), strings.Repeat("saved", 100))
	writeFile(t, filepath.Join(home, "conversations", agyKeepID+".sqlite"), "keep")

	createAgyCleanupDatabase(t, filepath.Join(home, "conversation_summaries.db"))

	result, err := Clean(catalog.Locations{
		CodexHome: filepath.Join(home, "missing-codex"),
		AgyHome:   home,
	}, []catalog.Session{{
		Provider: catalog.ProviderAgy,
		ID:       agyTargetID,
		DataPath: targetBrain,
	}}, Options{Vacuum: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionFiles != 2 || result.SessionBytes == 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.IndexEntries < 5 || result.DatabaseRows == 0 {
		t.Fatalf("unexpected index/database result: %+v", result)
	}

	assertNotExists(t, targetBrain)
	assertExists(t, keepBrain)
	assertNotExists(t, filepath.Join(home, "conversations", agyTargetID+".sqlite"))
	assertExists(t, filepath.Join(home, "conversations", agyKeepID+".sqlite"))
	assertNotExists(t, filepath.Join(home, "jetbox_summaries_proto.pb"))

	metadataData := readFile(t, filepath.Join(home, "cache", "conversation_metadata.json"))
	if strings.Contains(metadataData, agyTargetID) || !strings.Contains(metadataData, agyKeepID) {
		t.Fatalf("unexpected metadata cache:\n%s", metadataData)
	}
	lastData := readFile(t, filepath.Join(home, "cache", "last_conversations.json"))
	if strings.Contains(lastData, agyTargetID) || !strings.Contains(lastData, agyKeepID) {
		t.Fatalf("unexpected last_conversations:\n%s", lastData)
	}
	workingData := readFile(t, filepath.Join(home, "cache", "agent_view_working_set.json"))
	if strings.Contains(workingData, agyTargetID) || !strings.Contains(workingData, agyKeepID) {
		t.Fatalf("unexpected working set:\n%s", workingData)
	}
	history := readFile(t, filepath.Join(home, "history.jsonl"))
	if strings.Contains(history, agyTargetID) || !strings.Contains(history, agyKeepID) {
		t.Fatalf("unexpected history:\n%s", history)
	}

	db, err := sqlitex.Open(filepath.Join(home, "conversation_summaries.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"conversation_summaries", "conversations_fts"} {
		if count := queryCount(t, db, table, "conversation_id", agyTargetID); count != 0 {
			t.Errorf("%s still has %d target rows", table, count)
		}
		if count := queryCount(t, db, table, "conversation_id", agyKeepID); count != 1 {
			t.Errorf("%s keep rows = %d, want 1", table, count)
		}
	}
}

func TestCleanAgyRefusesInheritedActiveSession(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", agyTargetID)
	t.Setenv("AGY_CONVERSATION_ID", "")

	home := t.TempDir()
	targetBrain := filepath.Join(home, "brain", agyTargetID)
	writeFile(t, filepath.Join(targetBrain, "transcript.jsonl"), "target")
	writeFile(t, filepath.Join(home, "cache", "conversation_metadata.json"),
		`{"conversations":{"`+agyTargetID+`":{"summary":{"ID":"`+agyTargetID+`"}}}}`+"\n")

	_, err := Clean(catalog.Locations{
		CodexHome: filepath.Join(home, "missing-codex"),
		AgyHome:   home,
	}, []catalog.Session{{
		Provider: catalog.ProviderAgy,
		ID:       agyTargetID,
		DataPath: targetBrain,
	}}, Options{}, nil)
	if err == nil || !strings.Contains(err.Error(), "正在使用中") {
		t.Fatalf("Clean error = %v, want active-session error", err)
	}
	assertExists(t, targetBrain)
	if !strings.Contains(readFile(t, filepath.Join(home, "cache", "conversation_metadata.json")), agyTargetID) {
		t.Fatal("active session metadata was removed")
	}
}

func createAgyCleanupDatabase(t *testing.T, path string) {
	t.Helper()
	db := openTestDB(t, path)
	defer db.Close()
	execAll(t, db, `
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT NOT NULL
		);
		CREATE TABLE conversation_parents (
			conversation_id TEXT PRIMARY KEY,
			parent_id TEXT NOT NULL
		);
		CREATE VIRTUAL TABLE conversations_fts USING fts5(
			conversation_id UNINDEXED,
			title
		);
	`)
	for _, item := range []struct {
		id    string
		title string
	}{
		{agyTargetID, "target"},
		{agyKeepID, "keep"},
	} {
		mustExec(t, db, "INSERT INTO conversation_summaries VALUES (?, ?)", item.id, item.title)
		mustExec(t, db, "INSERT INTO conversations_fts VALUES (?, ?)", item.id, item.title)
	}
	mustExec(t, db, "INSERT INTO conversation_parents VALUES (?, ?)", agyTargetID, agyKeepID)
	mustExec(t, db, "INSERT INTO conversation_parents VALUES (?, ?)", agyKeepID, "root")
}
