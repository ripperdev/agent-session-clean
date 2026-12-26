package catalog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	agyIndexedID = "7f8e0d80-1111-4222-8333-444444444441"
	agyOrphanID  = "7f8e0d80-1111-4222-8333-444444444442"
	agyMissingID = "7f8e0d80-1111-4222-8333-444444444443"
)

func TestScanAgyMergesMetadataBrainAndActivity(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", agyIndexedID)
	t.Setenv("AGY_CONVERSATION_ID", "")

	home := t.TempDir()
	indexedPath := filepath.Join(home, "brain", agyIndexedID)
	orphanPath := filepath.Join(home, "brain", agyOrphanID)
	writeAgyTestFile(t, filepath.Join(indexedPath, "scratch", "large.bin"), make([]byte, 2048))
	writeAgyTestFile(t, filepath.Join(indexedPath, ".system_generated", "logs", "transcript.jsonl"),
		[]byte(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-20T08:00:00Z","content":"<USER_REQUEST>\nIndexed prompt\n</USER_REQUEST>"}`+"\n"))
	writeAgyTestFile(t, filepath.Join(orphanPath, ".system_generated", "logs", "transcript.jsonl"),
		[]byte(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-21T08:00:00Z","content":"<USER_REQUEST>\nOrphan prompt\n</USER_REQUEST>\n<ADDITIONAL_METADATA>ignored"}`+"\n"))

	metadata := `{
  "conversations": {
    "` + agyIndexedID + `": {
      "summary": {
        "ID": "` + agyIndexedID + `",
        "Title": "Custom Agy title",
        "Preview": "preview",
        "UpdatedAt": "2026-12-20T08:30:00Z",
        "WorkspaceURIs": ["file:///work/demo"],
        "Pinned": true,
        "Archived": true
      },
      "is_internal": false,
      "last_modified_time": "2026-12-20T16:40:00+08:00"
    },
    "` + agyMissingID + `": {
      "summary": {
        "ID": "` + agyMissingID + `",
        "Title": "",
        "Preview": "Metadata only",
        "UpdatedAt": "0001-01-01T00:00:00Z",
        "WorkspaceURIs": ["file:///work/missing"],
        "Pinned": false,
        "Archived": false
      },
      "is_internal": false,
      "last_modified_time": "2026-12-18T08:00:00Z"
    }
  }
}`
	writeAgyTestFile(t, filepath.Join(home, "cache", "conversation_metadata.json"), []byte(metadata))

	catalog, err := Scan(Locations{
		CodexHome: filepath.Join(home, "missing-codex"),
		AgyHome:   home,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Sessions) != 3 {
		t.Fatalf("got %d sessions, want 3", len(catalog.Sessions))
	}
	byID := make(map[string]Session)
	for _, session := range catalog.Sessions {
		if session.Provider != ProviderAgy {
			t.Fatalf("provider = %q", session.Provider)
		}
		byID[session.ID] = session
	}

	indexed := byID[agyIndexedID]
	if !indexed.Indexed || !indexed.Pinned || !indexed.Archived || !indexed.Active {
		t.Fatalf("unexpected indexed flags: %+v", indexed)
	}
	if indexed.Title != "Custom Agy title" || indexed.CWD != "/work/demo" || indexed.Size < 2048 {
		t.Fatalf("unexpected indexed metadata: %+v", indexed)
	}
	metadataUpdated := time.Date(2026, 12, 20, 8, 40, 0, 0, time.UTC)
	if indexed.UpdatedAt.Before(metadataUpdated) {
		t.Fatalf("updated_at = %s, want at least %s", indexed.UpdatedAt, metadataUpdated)
	}

	orphan := byID[agyOrphanID]
	if orphan.Indexed || orphan.Title != "Orphan prompt" || orphan.Active {
		t.Fatalf("unexpected orphan metadata: %+v", orphan)
	}

	missing := byID[agyMissingID]
	if !missing.Indexed || !missing.MissingFile || missing.Title != "Metadata only" {
		t.Fatalf("unexpected missing metadata: %+v", missing)
	}
}

func writeAgyTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
