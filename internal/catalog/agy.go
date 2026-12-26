package catalog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agent-session-clean/internal/filelock"
)

var uuidPattern = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

type agyMetadataCache struct {
	Conversations map[string]agyConversationMetadata `json:"conversations"`
}

type agyConversationMetadata struct {
	Summary          agyConversationSummary `json:"summary"`
	IsInternal       bool                   `json:"is_internal"`
	LastModifiedTime string                 `json:"last_modified_time"`
}

type agyConversationSummary struct {
	ID            string   `json:"ID"`
	Title         string   `json:"Title"`
	Preview       string   `json:"Preview"`
	UpdatedAt     string   `json:"UpdatedAt"`
	WorkspaceURIs []string `json:"WorkspaceURIs"`
	Pinned        bool     `json:"Pinned"`
	Archived      bool     `json:"Archived"`
}

type agyBrainEntry struct {
	id      string
	path    string
	size    int64
	updated time.Time
}

func scanAgy(home string) ([]Session, []string, error) {
	var warnings []string

	active, activeWarnings := AgyActiveSessionIDs(home)
	warnings = append(warnings, activeWarnings...)

	metadata, metadataWarnings := loadAgyMetadata(filepath.Join(home, "cache", "conversation_metadata.json"))
	warnings = append(warnings, metadataWarnings...)
	lastWorkspaces := loadAgyLastWorkspaces(filepath.Join(home, "cache", "last_conversations.json"))

	brains, brainWarnings := discoverAgyBrainEntries(filepath.Join(home, "brain"))
	warnings = append(warnings, brainWarnings...)

	byID := make(map[string]Session, len(brains)+len(metadata))
	for id, brain := range brains {
		session := Session{
			Provider:  ProviderAgy,
			ID:        id,
			DataPath:  brain.path,
			Size:      brain.size,
			UpdatedAt: brain.updated,
		}
		if meta, ok := metadata[id]; ok {
			applyAgyMetadata(&session, meta)
			session.Indexed = true
		} else {
			session.Title, _ = parseAgyTranscript(brain.path)
		}
		if session.CWD == "" {
			session.CWD = lastWorkspaces[id]
		}
		if session.UpdatedAt.IsZero() {
			session.UpdatedAt = time.Unix(0, 0)
		}
		if session.CreatedAt.IsZero() {
			session.CreatedAt = session.UpdatedAt
		}
		setAgyActiveState(home, &session, active, &warnings)
		byID[id] = session
	}

	for id, meta := range metadata {
		if _, exists := byID[id]; exists {
			continue
		}
		session := Session{
			Provider:    ProviderAgy,
			ID:          id,
			DataPath:    filepath.Join(home, "brain", id),
			MissingFile: true,
		}
		applyAgyMetadata(&session, meta)
		session.Indexed = true
		if session.CWD == "" {
			session.CWD = lastWorkspaces[id]
		}
		if session.UpdatedAt.IsZero() {
			session.UpdatedAt = time.Unix(0, 0)
		}
		if session.CreatedAt.IsZero() {
			session.CreatedAt = session.UpdatedAt
		}
		setAgyActiveState(home, &session, active, &warnings)
		byID[id] = session
	}

	sessions := make([]Session, 0, len(byID))
	for _, session := range byID {
		sessions = append(sessions, session)
	}
	return sessions, warnings, nil
}

func loadAgyLastWorkspaces(path string) map[string]string {
	result := make(map[string]string)
	data, err := os.ReadFile(path)
	if err != nil {
		return result
	}
	var conversations map[string]string
	if json.Unmarshal(data, &conversations) != nil {
		return result
	}
	for workspace, id := range conversations {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != "" {
			result[id] = workspacePath(workspace)
		}
	}
	return result
}

func loadAgyMetadata(path string) (map[string]agyConversationMetadata, []string) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{fmt.Sprintf("读取 Agy 会话缓存失败: %v", err)}
	}

	var cache agyMetadataCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, []string{fmt.Sprintf("解析 Agy 会话缓存失败: %v", err)}
	}
	result := make(map[string]agyConversationMetadata, len(cache.Conversations))
	for id, meta := range cache.Conversations {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		result[id] = meta
	}
	return result, nil
}

func discoverAgyBrainEntries(root string) (map[string]agyBrainEntry, []string) {
	result := make(map[string]agyBrainEntry)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return result, nil
	}

	var warnings []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			warnings = append(warnings, fmt.Sprintf("扫描 Agy 会话目录 %s 失败: %v", path, walkErr))
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}

		relative, err := filepath.Rel(root, path)
		if err != nil || relative == "." {
			return nil
		}
		segments := strings.Split(filepath.ToSlash(relative), "/")
		matchedID := uuidPattern.FindString(entry.Name())
		if !isAgyBrainConversationPath(segments) || !strings.EqualFold(matchedID, entry.Name()) {
			return nil
		}

		id := strings.ToLower(matchedID)
		size, updated, statsErr := directoryFootprint(path)
		if statsErr != nil {
			warnings = append(warnings, fmt.Sprintf("统计 Agy 会话 %s 失败: %v", id, statsErr))
		}
		if existing, exists := result[id]; !exists || size > existing.size {
			result[id] = agyBrainEntry{id: id, path: path, size: size, updated: updated}
		}
		return filepath.SkipDir
	})
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("扫描 Agy brain 目录失败: %v", err))
	}
	return result, warnings
}

func isAgyBrainConversationPath(segments []string) bool {
	if len(segments) == 1 {
		return true
	}
	return len(segments) >= 4 && strings.EqualFold(segments[0], "v1")
}

func directoryFootprint(root string) (int64, time.Time, error) {
	var size int64
	var latest time.Time
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		if !entry.IsDir() && info.Mode().IsRegular() {
			size += info.Size()
		}
		return nil
	})
	return size, latest, err
}

func applyAgyMetadata(session *Session, meta agyConversationMetadata) {
	title := strings.TrimSpace(meta.Summary.Title)
	if title == "" {
		title = strings.TrimSpace(meta.Summary.Preview)
	}
	session.Title = title
	session.Pinned = meta.Summary.Pinned
	session.Archived = meta.Summary.Archived
	if session.CWD == "" && len(meta.Summary.WorkspaceURIs) > 0 {
		session.CWD = workspacePath(meta.Summary.WorkspaceURIs[0])
	}

	updated := latestTime(
		parseFlexibleTime(meta.LastModifiedTime),
		parseFlexibleTime(meta.Summary.UpdatedAt),
	)
	if updated.After(session.UpdatedAt) {
		session.UpdatedAt = updated
	}
	if session.CreatedAt.IsZero() {
		session.CreatedAt = session.UpdatedAt
	}
}

func workspacePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "file" {
		return filepath.Clean(raw)
	}
	path := parsed.Path
	if unescaped, err := url.PathUnescape(path); err == nil {
		path = unescaped
	}
	if path == "" {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(path))
}

func parseFlexibleTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func latestTime(values ...time.Time) time.Time {
	var latest time.Time
	for _, value := range values {
		if value.After(latest) {
			latest = value
		}
	}
	return latest
}

func parseAgyTranscript(brainPath string) (string, time.Time) {
	path := filepath.Join(brainPath, ".system_generated", "logs", "transcript.jsonl")
	file, err := os.Open(path)
	if err != nil {
		return "", time.Time{}
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		var record struct {
			Type      string `json:"type"`
			Content   string `json:"content"`
			CreatedAt string `json:"created_at"`
		}
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.Type != "USER_INPUT" {
			continue
		}
		return extractAgyUserText(record.Content), parseFlexibleTime(record.CreatedAt)
	}
	return "", time.Time{}
}

func extractAgyUserText(content string) string {
	startTag := "<USER_REQUEST>"
	endTag := "</USER_REQUEST>"
	if start := strings.Index(content, startTag); start >= 0 {
		start += len(startTag)
		if end := strings.Index(content[start:], endTag); end >= 0 {
			content = content[start : start+end]
		}
	} else if marker := strings.Index(content, "<ADDITIONAL_METADATA>"); marker >= 0 {
		content = content[:marker]
	}
	return strings.Join(strings.Fields(content), " ")
}

// AgyActiveSessionIDs detects the conversation inherited by child shells and
// any active file-locked lease/presence records.
func AgyActiveSessionIDs(home string) (map[string]struct{}, []string) {
	active := make(map[string]struct{})
	for _, envName := range []string{"ANTIGRAVITY_CONVERSATION_ID", "AGY_CONVERSATION_ID"} {
		if id := strings.ToLower(strings.TrimSpace(os.Getenv(envName))); uuidPattern.MatchString(id) {
			active[id] = struct{}{}
		}
	}

	var warnings []string
	for _, directory := range []string{
		filepath.Join(home, "presence"),
		filepath.Join(home, "conversation_lease"),
		filepath.Join(home, "conversation_leases"),
		filepath.Join(home, "leases"),
	} {
		err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			if walkErr != nil || entry.IsDir() {
				return nil
			}
			id := strings.ToLower(uuidPattern.FindString(filepath.Base(path)))
			if id == "" {
				id = strings.ToLower(uuidPattern.FindString(path))
			}
			if id == "" {
				return nil
			}
			held, err := filelock.IsHeld(path)
			if err != nil {
				active[id] = struct{}{}
				warnings = append(warnings, fmt.Sprintf("无法检查 Agy 会话 %s 的活动锁: %v", id, err))
				return nil
			}
			if held {
				active[id] = struct{}{}
			}
			return nil
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			warnings = append(warnings, fmt.Sprintf("扫描 Agy 活动锁目录 %s 失败: %v", directory, err))
		}
	}
	return active, warnings
}

func setAgyActiveState(
	home string,
	session *Session,
	active map[string]struct{},
	warnings *[]string,
) {
	_, session.Active = active[session.ID]
	if session.Active {
		return
	}

	candidates := []string{
		filepath.Join(home, "presence", session.ID+".lock"),
		filepath.Join(home, "conversation_lease", session.ID+".lock"),
		filepath.Join(home, "conversation_leases", session.ID+".lock"),
	}
	for _, candidate := range candidates {
		held, err := filelock.IsHeld(candidate)
		if err != nil {
			session.Active = true
			*warnings = append(*warnings, fmt.Sprintf("无法检查 Agy 会话 %s 的活动锁: %v", session.ID, err))
			return
		}
		if held {
			session.Active = true
			return
		}
	}
}
