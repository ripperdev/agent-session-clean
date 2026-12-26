package catalog

import (
	"strings"
	"testing"
	"time"
)

func TestParseAge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  time.Duration
	}{
		{"", 0},
		{"15m", 15 * time.Minute},
		{"36h", 36 * time.Hour},
		{"30d", 30 * 24 * time.Hour},
		{"1w2d", 9 * 24 * time.Hour},
		{"1.5d", 36 * time.Hour},
	}
	for _, test := range tests {
		got, err := ParseAge(test.input)
		if err != nil {
			t.Fatalf("ParseAge(%q) returned error: %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("ParseAge(%q) = %s, want %s", test.input, got, test.want)
		}
	}

	for _, input := range []string{
		"30",
		"d",
		"30days",
		"-1d",
		"1d!" + "2h",
		strings.Repeat("9", 400) + "s",
		"100000000w",
	} {
		if _, err := ParseAge(input); err == nil {
			t.Fatalf("ParseAge(%q) unexpectedly succeeded", input)
		}
	}
}

func TestParseSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  int64
	}{
		{"", 0},
		{"0", 0},
		{"512", 512},
		{"1KB", 1_000},
		{"1KiB", 1_024},
		{"100MB", 100_000_000},
		{"10MiB", 10 * 1024 * 1024},
		{"1.5GiB", 1536 * 1024 * 1024},
		{"2TB", 2_000_000_000_000},
	}
	for _, test := range tests {
		got, err := ParseSize(test.input)
		if err != nil {
			t.Fatalf("ParseSize(%q) returned error: %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("ParseSize(%q) = %d, want %d", test.input, got, test.want)
		}
	}

	for _, input := range []string{
		"-1",
		"10XB",
		"10MBjunk",
		strings.Repeat("9", 400) + "MB",
		"100000000TB",
	} {
		if _, err := ParseSize(input); err == nil {
			t.Fatalf("ParseSize(%q) unexpectedly succeeded", input)
		}
	}
}

func TestFilterMatches(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	session := Session{
		Provider:  ProviderCodex,
		ID:        "019a0000-0000-7000-8000-000000000001",
		Title:     "Optimize SQLite cleanup",
		Name:      "cleanup-tool",
		CWD:       "/work/project",
		UpdatedAt: now.Add(-40 * 24 * time.Hour),
		Size:      20 * 1024 * 1024,
	}
	filter := Filter{
		OlderThan:  30 * 24 * time.Hour,
		LargerThan: 10 * 1024 * 1024,
		IDs: map[string]struct{}{
			session.ID: {},
		},
		CWD:   "/work/project",
		Match: "SQLITE",
	}
	if !filter.Matches(session, now) {
		t.Fatal("expected session to match all filters")
	}

	filter.LargerThan = 20 * 1024 * 1024
	if filter.Matches(session, now) {
		t.Fatal("larger-than must be a strict comparison")
	}

	filter = Filter{Provider: ProviderAgy}
	if filter.Matches(session, now) {
		t.Fatal("provider mismatch must not match")
	}
	if !(Filter{Provider: Provider("")}).Matches(session, now) {
		t.Fatal("empty provider must match")
	}

	filter = Filter{OlderThan: 50 * 24 * time.Hour}
	if filter.Matches(session, now) {
		t.Fatal("recent enough session must not match older-than")
	}

	filter = Filter{IDs: map[string]struct{}{"other": {}}}
	if filter.Matches(session, now) {
		t.Fatal("ID mismatch must not match")
	}
	if !(Filter{IDs: map[string]struct{}{session.ID: {}}}).Matches(session, now) {
		t.Fatal("matching ID must match")
	}

	filter = Filter{CWD: "/work/other"}
	if filter.Matches(session, now) {
		t.Fatal("CWD mismatch must not match")
	}
	filter = Filter{CWD: "/work/project/"}
	if !filter.Matches(session, now) {
		t.Fatal("cleaned matching CWD must match")
	}

	filter = Filter{Match: "absent"}
	if filter.Matches(session, now) {
		t.Fatal("keyword mismatch must not match")
	}

	sessions := []Session{session, {ID: "other"}}
	filter = Filter{Provider: ProviderCodex}
	matched := filter.Apply(sessions, now)
	if len(matched) != 1 || matched[0].ID != session.ID {
		t.Fatalf("Filter.Apply = %+v", matched)
	}
}
