package catalog

import (
	"fmt"
	"strings"
	"time"
)

type Provider string

const (
	ProviderCodex Provider = "codex"
	ProviderAgy   Provider = "agy"

	shortIDLength = 8
)

func (p Provider) Label() string {
	switch p {
	case ProviderCodex:
		return "Codex"
	case ProviderAgy:
		return "Agy"
	default:
		return string(p)
	}
}

// ParseProvider accepts all, codex, agy, or antigravity.
func ParseProvider(raw string) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "codex":
		return ProviderCodex, nil
	case "agy", "antigravity", "antigravity-cli":
		return ProviderAgy, nil
	default:
		return "", fmt.Errorf("无效来源 %q；可选：all、codex、agy", raw)
	}
}

// Locations contains the local data roots for supported coding agents.
type Locations struct {
	CodexHome string `json:"codex_home"`
	AgyHome   string `json:"agy_home"`
}

// Session is a local coding-agent conversation merged from its files and indexes.
type Session struct {
	Provider    Provider  `json:"provider"`
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Name        string    `json:"name,omitempty"`
	CWD         string    `json:"cwd,omitempty"`
	DataPath    string    `json:"data_path,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Size        int64     `json:"size_bytes"`
	Indexed     bool      `json:"indexed"`
	MissingFile bool      `json:"missing_file,omitempty"`
	Active      bool      `json:"active,omitempty"`
	Pinned      bool      `json:"pinned,omitempty"`
	Archived    bool      `json:"archived,omitempty"`
}

// Catalog is the complete local view of supported agent sessions.
type Catalog struct {
	Locations Locations
	Sessions  []Session
	Warnings  []string
}

func (s Session) DisplayTitle() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Title != "" {
		return s.Title
	}
	return "(untitled)"
}

func (s Session) ShortID() string {
	runes := []rune(s.ID)
	if len(runes) <= shortIDLength {
		return s.ID
	}
	return string(runes[:shortIDLength])
}
