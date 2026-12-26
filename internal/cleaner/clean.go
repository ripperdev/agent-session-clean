package cleaner

import (
	"errors"
	"fmt"
	"io"
	"regexp"

	"agent-session-clean/internal/catalog"
)

type Options struct {
	Vacuum bool
}

type Result struct {
	Sessions           int
	SessionFiles       int
	SessionBytes       int64
	IndexEntries       int
	DatabaseRows       int64
	DatabasesChanged   int
	DatabaseBytesFreed int64
	Warnings           []string
}

var safeIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,160}$`)

// Clean dispatches selected sessions to their provider-specific cleaners.
func Clean(
	locations catalog.Locations,
	sessions []catalog.Session,
	options Options,
	progress io.Writer,
) (Result, error) {
	result := Result{Sessions: len(sessions)}
	if len(sessions) == 0 {
		return result, nil
	}

	byProvider := make(map[catalog.Provider][]catalog.Session)
	for _, session := range sessions {
		if !safeIDPattern.MatchString(session.ID) || session.ID == "." || session.ID == ".." {
			return result, fmt.Errorf("无效的会话 ID %q", session.ID)
		}
		switch session.Provider {
		case catalog.ProviderCodex, catalog.ProviderAgy:
			byProvider[session.Provider] = append(byProvider[session.Provider], session)
		default:
			return result, fmt.Errorf("不支持的会话来源 %q", session.Provider)
		}
	}

	var cleanErrors []error
	if codexSessions := byProvider[catalog.ProviderCodex]; len(codexSessions) > 0 {
		partial, err := cleanCodex(locations.CodexHome, codexSessions, options, progress)
		mergeResult(&result, partial)
		if err != nil {
			cleanErrors = append(cleanErrors, err)
		}
	}
	if agySessions := byProvider[catalog.ProviderAgy]; len(agySessions) > 0 {
		partial, err := cleanAgy(locations.AgyHome, agySessions, options, progress)
		mergeResult(&result, partial)
		if err != nil {
			cleanErrors = append(cleanErrors, err)
		}
	}
	return result, errors.Join(cleanErrors...)
}

func mergeResult(target *Result, partial Result) {
	target.SessionFiles += partial.SessionFiles
	target.SessionBytes += partial.SessionBytes
	target.IndexEntries += partial.IndexEntries
	target.DatabaseRows += partial.DatabaseRows
	target.DatabasesChanged += partial.DatabasesChanged
	target.DatabaseBytesFreed += partial.DatabaseBytesFreed
	target.Warnings = append(target.Warnings, partial.Warnings...)
}
