package catalog

import (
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

	for _, input := range []string{"30", "d", "30days", "-1d"} {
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

	for _, input := range []string{"-1", "10XB", "10MBjunk"} {
		if _, err := ParseSize(input); err == nil {
			t.Fatalf("ParseSize(%q) unexpectedly succeeded", input)
		}
	}
}

func TestFilterMatches(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	session := Session{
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
}
