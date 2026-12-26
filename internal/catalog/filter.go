package catalog

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Filter struct {
	Provider   Provider
	OlderThan  time.Duration
	LargerThan int64
	IDs        map[string]struct{}
	CWD        string
	Match      string
}

// Matches applies the user-visible selection filters. Active and pinned
// protection is handled separately so listings can still show those sessions.
func (f Filter) Matches(session Session, now time.Time) bool {
	if f.Provider != "" && session.Provider != f.Provider {
		return false
	}
	if f.OlderThan > 0 && !now.After(session.UpdatedAt.Add(f.OlderThan)) {
		return false
	}
	if f.LargerThan > 0 && session.Size <= f.LargerThan {
		return false
	}
	if len(f.IDs) > 0 {
		if _, ok := f.IDs[session.ID]; !ok {
			return false
		}
	}
	if f.CWD != "" {
		want := filepath.Clean(f.CWD)
		if filepath.Clean(session.CWD) != want {
			return false
		}
	}
	if f.Match != "" {
		needle := strings.ToLower(f.Match)
		haystack := strings.ToLower(strings.Join([]string{
			string(session.Provider),
			session.ID,
			session.Title,
			session.Name,
			session.CWD,
		}, "\n"))
		if !strings.Contains(haystack, needle) {
			return false
		}
	}
	return true
}

func (f Filter) Apply(sessions []Session, now time.Time) []Session {
	matched := make([]Session, 0, len(sessions))
	for _, session := range sessions {
		if f.Matches(session, now) {
			matched = append(matched, session)
		}
	}
	return matched
}

var agePartPattern = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)([smhdw])`)

// ParseAge accepts values such as 30m, 12h, 30d, 2w, and 1w2d.
func ParseAge(raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}

	var total float64
	offset := 0
	for offset < len(value) {
		match := agePartPattern.FindStringSubmatchIndex(value[offset:])
		if match == nil || match[0] != 0 {
			return 0, fmt.Errorf("无效时长 %q；示例：12h、30d、2w", raw)
		}
		number, err := strconv.ParseFloat(value[offset+match[2]:offset+match[3]], 64)
		if err != nil {
			return 0, fmt.Errorf("无效时长 %q", raw)
		}
		unit := strings.ToLower(value[offset+match[4] : offset+match[5]])
		multiplier, ok := map[string]float64{
			"s": float64(time.Second),
			"m": float64(time.Minute),
			"h": float64(time.Hour),
			"d": float64(24 * time.Hour),
			"w": float64(7 * 24 * time.Hour),
		}[unit]
		if !ok {
			return 0, fmt.Errorf("无效时长 %q", raw)
		}
		total += number * multiplier
		if total > float64(math.MaxInt64) {
			return 0, fmt.Errorf("时长 %q 过大", raw)
		}
		offset += match[1]
	}
	return time.Duration(total), nil
}

var sizePartPattern = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)(tib|gib|mib|kib|tb|gb|mb|kb|b)`)

// ParseSize accepts decimal units such as MB and binary units such as MiB.
func ParseSize(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	if parsed, err := strconv.ParseInt(value, 10, 64); err == nil {
		if parsed < 0 {
			return 0, fmt.Errorf("大小不能为负数")
		}
		return parsed, nil
	}

	var total float64
	offset := 0
	for offset < len(value) {
		match := sizePartPattern.FindStringSubmatchIndex(value[offset:])
		if match == nil || match[0] != 0 {
			return 0, fmt.Errorf("无效大小 %q；示例：100MB、10MiB", raw)
		}
		number, err := strconv.ParseFloat(value[offset+match[2]:offset+match[3]], 64)
		if err != nil {
			return 0, fmt.Errorf("无效大小 %q", raw)
		}
		unit := strings.ToLower(value[offset+match[4] : offset+match[5]])
		multiplier := map[string]float64{
			"b":   1,
			"kb":  1e3,
			"kib": 1 << 10,
			"mb":  1e6,
			"mib": 1 << 20,
			"gb":  1e9,
			"gib": 1 << 30,
			"tb":  1e12,
			"tib": 1 << 40,
		}[unit]
		total += number * multiplier
		if total > float64(math.MaxInt64) {
			return 0, fmt.Errorf("大小 %q 过大", raw)
		}
		offset += match[1]
	}
	return int64(math.Round(total)), nil
}
