package catalog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"agent-session-clean/internal/filelock"
)

var rolloutIDPattern = regexp.MustCompile(`(?i)([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl$`)

// ResolveLocations applies explicit overrides, provider environment variables,
// and the standard Codex and Antigravity data locations.
func ResolveLocations(codexOverride, agyOverride string) (Locations, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return Locations{}, fmt.Errorf("无法确定用户目录: %w", err)
	}

	codexHome := codexOverride
	if codexHome == "" {
		codexHome = os.Getenv("CODEX_HOME")
	}
	if codexHome == "" {
		codexHome = filepath.Join(userHome, ".codex")
	}

	agyHome := agyOverride
	if agyHome == "" {
		agyHome = firstNonEmpty(
			os.Getenv("AGY_HOME"),
			os.Getenv("ANTIGRAVITY_APP_DATA_DIR"),
			os.Getenv("JETSKI_APP_DATA_DIR"),
		)
	}
	if agyHome == "" {
		agyHome = filepath.Join(userHome, ".gemini", "antigravity-cli")
	}

	codexAbsolute, err := filepath.Abs(codexHome)
	if err != nil {
		return Locations{}, err
	}
	agyAbsolute, err := filepath.Abs(agyHome)
	if err != nil {
		return Locations{}, err
	}
	return Locations{
		CodexHome: filepath.Clean(codexAbsolute),
		AgyHome:   filepath.Clean(agyAbsolute),
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Scan discovers sessions from Codex and Antigravity. A missing default root
// for one provider is skipped so either integration can be used independently.
func Scan(locations Locations) (Catalog, error) {
	result := Catalog{Locations: locations}
	foundRoot := false

	codexExists, err := directoryExists(locations.CodexHome)
	if err != nil {
		return result, fmt.Errorf("检查 Codex 数据目录失败: %w", err)
	}
	if codexExists {
		foundRoot = true
		sessions, warnings, scanErr := scanCodex(locations.CodexHome)
		result.Sessions = append(result.Sessions, sessions...)
		result.Warnings = append(result.Warnings, warnings...)
		if scanErr != nil {
			return result, scanErr
		}
	}

	agyExists, err := directoryExists(locations.AgyHome)
	if err != nil {
		return result, fmt.Errorf("检查 Agy 数据目录失败: %w", err)
	}
	if agyExists {
		foundRoot = true
		sessions, warnings, scanErr := scanAgy(locations.AgyHome)
		result.Sessions = append(result.Sessions, sessions...)
		result.Warnings = append(result.Warnings, warnings...)
		if scanErr != nil {
			return result, scanErr
		}
	}

	if !foundRoot {
		return result, fmt.Errorf(
			"未找到 Codex 或 Agy 数据目录（Codex: %s，Agy: %s）",
			locations.CodexHome,
			locations.AgyHome,
		)
	}

	sort.Slice(result.Sessions, func(i, j int) bool {
		if result.Sessions[i].UpdatedAt.Equal(result.Sessions[j].UpdatedAt) {
			if result.Sessions[i].Provider == result.Sessions[j].Provider {
				return result.Sessions[i].ID < result.Sessions[j].ID
			}
			return result.Sessions[i].Provider < result.Sessions[j].Provider
		}
		return result.Sessions[i].UpdatedAt.After(result.Sessions[j].UpdatedAt)
	})
	return result, nil
}

func directoryExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s 不是目录", path)
	}
	return true, nil
}

// scanCodex discovers sessions from rollout files and the current state DBs.
func scanCodex(home string) ([]Session, []string, error) {
	info, err := os.Stat(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("Codex 数据目录不存在: %s", home)
		}
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("Codex 数据目录不是目录: %s", home)
	}

	var warnings []string
	metadata, metadataWarnings := loadThreadMetadata(home)
	warnings = append(warnings, metadataWarnings...)

	indexNames, indexWarnings := loadSessionIndexNames(filepath.Join(home, "session_index.jsonl"))
	warnings = append(warnings, indexWarnings...)

	rolloutFiles, fileWarnings := discoverRolloutFiles(filepath.Join(home, "sessions"))
	warnings = append(warnings, fileWarnings...)

	metadataByPath := make(map[string]threadMeta, len(metadata))
	for _, meta := range metadata {
		if meta.rolloutPath != "" {
			metadataByPath[cleanPath(meta.rolloutPath)] = meta
		}
	}

	byID := make(map[string]Session, len(rolloutFiles)+len(metadata))
	for _, file := range rolloutFiles {
		cleanRollout := cleanPath(file.path)
		id := sessionIDFromFilename(file.path)
		meta, indexed := metadata[id]
		if !indexed {
			if byPath, ok := metadataByPath[cleanRollout]; ok {
				meta = byPath
				indexed = true
				if id == "" {
					id = meta.id
				}
			}
		}

		var parsed rolloutMeta
		needsParsedMetadata := !indexed ||
			id == "" ||
			meta.cwd == "" ||
			(meta.title == "" && meta.name == "" && indexNames[id] == "")
		if needsParsedMetadata {
			parsed = parseRollout(file.path)
			if id == "" {
				id = parsed.id
			}
		}
		if id == "" {
			id = strings.TrimSuffix(filepath.Base(file.path), filepath.Ext(file.path))
		}

		session := Session{
			Provider:  ProviderCodex,
			ID:        id,
			DataPath:  file.path,
			UpdatedAt: file.modTime,
			Size:      file.size,
		}
		if indexed {
			applyThreadMetadata(&session, meta, indexNames[id])
		} else {
			session.Title = parsed.title
			session.CWD = parsed.cwd
			session.CreatedAt = parsed.timestamp
		}
		if parsed.id != "" || parsed.cwd != "" || parsed.title != "" || !parsed.timestamp.IsZero() {
			if session.Title == "" {
				session.Title = parsed.title
			}
			if session.CWD == "" {
				session.CWD = parsed.cwd
			}
			if session.CreatedAt.IsZero() {
				session.CreatedAt = parsed.timestamp
			}
		}
		if file.modTime.After(session.UpdatedAt) {
			session.UpdatedAt = file.modTime
		}
		if session.UpdatedAt.IsZero() {
			session.UpdatedAt = file.modTime
		}
		if session.CreatedAt.IsZero() {
			session.CreatedAt = session.UpdatedAt
		}
		markSessionState(home, &session, &warnings)

		existing, duplicate := byID[id]
		if duplicate && existing.Size >= session.Size {
			continue
		}
		byID[id] = session
	}

	for id, meta := range metadata {
		if _, exists := byID[id]; exists {
			continue
		}
		session := Session{
			Provider:    ProviderCodex,
			ID:          id,
			DataPath:    meta.rolloutPath,
			MissingFile: true,
		}
		applyThreadMetadata(&session, meta, indexNames[id])
		if session.UpdatedAt.IsZero() {
			session.UpdatedAt = session.CreatedAt
		}
		if session.CreatedAt.IsZero() {
			session.CreatedAt = session.UpdatedAt
		}
		markSessionState(home, &session, &warnings)
		byID[id] = session
	}

	sessions := make([]Session, 0, len(byID))
	for _, session := range byID {
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt.Equal(sessions[j].UpdatedAt) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, warnings, nil
}

func applyThreadMetadata(session *Session, meta threadMeta, indexName string) {
	session.Indexed = true
	session.Title = meta.title
	session.Name = meta.name
	if session.Name == "" {
		session.Name = indexName
	}
	session.CWD = meta.cwd
	session.CreatedAt = meta.createdAt
	session.UpdatedAt = meta.updatedAt
	session.Pinned = meta.pinned
	session.Archived = meta.archived
	if session.DataPath == "" {
		session.DataPath = meta.rolloutPath
	}
}

func markSessionState(home string, session *Session, warnings *[]string) {
	lockPath := filepath.Join(home, "thread-writer-locks", session.ID+".lock")
	held, err := filelock.IsHeld(lockPath)
	if err != nil {
		session.Active = true
		*warnings = append(*warnings, fmt.Sprintf("无法检查会话 %s 的写入锁，已按活动会话处理: %v", session.ID, err))
		return
	}
	session.Active = held
}

type rolloutFile struct {
	path    string
	size    int64
	modTime time.Time
}

func discoverRolloutFiles(root string) ([]rolloutFile, []string) {
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	var files []rolloutFile
	var warnings []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			warnings = append(warnings, fmt.Sprintf("扫描 %s 失败: %v", path, walkErr))
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("读取 %s 信息失败: %v", path, err))
			return nil
		}
		files = append(files, rolloutFile{path: path, size: info.Size(), modTime: info.ModTime()})
		return nil
	})
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("扫描会话目录失败: %v", err))
	}
	return files, warnings
}

func sessionIDFromFilename(path string) string {
	match := rolloutIDPattern.FindStringSubmatch(filepath.Base(path))
	if len(match) == 2 {
		return strings.ToLower(match[1])
	}
	return ""
}

func loadSessionIndexNames(path string) (map[string]string, []string) {
	names := make(map[string]string)
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return names, []string{fmt.Sprintf("读取会话索引失败: %v", err)}
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		var entry struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil || entry.ID == "" {
			continue
		}
		if entry.ThreadName != "" {
			names[entry.ID] = entry.ThreadName
		}
	}
	if err := scanner.Err(); err != nil {
		return names, []string{fmt.Sprintf("读取会话索引失败: %v", err)}
	}
	return names, nil
}

type rolloutMeta struct {
	id        string
	cwd       string
	title     string
	timestamp time.Time
}

func parseRollout(path string) rolloutMeta {
	file, err := os.Open(path)
	if err != nil {
		return rolloutMeta{}
	}
	defer file.Close()

	var result rolloutMeta
	var fallbackTimestamp time.Time
	reader := bufio.NewReaderSize(file, 256*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			var envelope struct {
				Type      string          `json:"type"`
				Timestamp string          `json:"timestamp"`
				Payload   json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(line, &envelope) == nil {
				if enumerated := parseTime(envelope.Timestamp); !enumerated.IsZero() {
					fallbackTimestamp = enumerated
				}
				switch envelope.Type {
				case "session_meta":
					var payload struct {
						ID         string `json:"id"`
						SessionID  string `json:"session_id"`
						CWD        string `json:"cwd"`
						Timestamp  string `json:"timestamp"`
						OriginHost string `json:"originator"`
					}
					if json.Unmarshal(envelope.Payload, &payload) == nil {
						result.id = payload.ID
						if result.id == "" {
							result.id = payload.SessionID
						}
						result.cwd = payload.CWD
						if parsed := parseTime(payload.Timestamp); !parsed.IsZero() {
							result.timestamp = parsed
						}
					}
				case "response_item":
					if result.title != "" {
						break
					}
					var payload struct {
						Type    string `json:"type"`
						Role    string `json:"role"`
						Content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					}
					if json.Unmarshal(envelope.Payload, &payload) == nil &&
						payload.Type == "message" && payload.Role == "user" {
						for _, content := range payload.Content {
							if title := userMessageTitle(content.Text); title != "" {
								result.title = title
								break
							}
						}
					}
				case "event_msg":
					if result.title != "" {
						break
					}
					var payload struct {
						Type    string `json:"type"`
						Message string `json:"message"`
						Text    string `json:"text"`
					}
					if json.Unmarshal(envelope.Payload, &payload) == nil && payload.Type == "user_message" {
						if title := userMessageTitle(payload.Message); title != "" {
							result.title = title
						} else {
							result.title = userMessageTitle(payload.Text)
						}
					}
				}
			}
		}

		if result.id != "" && result.cwd != "" && result.title != "" {
			break
		}
		if readErr != nil {
			break
		}
	}

	if result.timestamp.IsZero() {
		result.timestamp = fallbackTimestamp
	}
	if result.id != "" {
		result.id = strings.ToLower(result.id)
	}
	return result
}

func userMessageTitle(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	for _, prefix := range []string{
		"<environment_context>",
		"<permissions instructions>",
		"<user_instructions>",
		"<turn_aborted>",
	} {
		if strings.HasPrefix(text, prefix) {
			return ""
		}
	}
	return strings.Join(strings.Fields(text), " ")
}

func parseTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func cleanPath(path string) string {
	if path == "" {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(absolute)
}
