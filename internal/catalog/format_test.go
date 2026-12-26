package catalog

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFormatSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		size int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{1024 * 1024 * 1024, "1.0 GiB"},
		{1024 * 1024 * 1024 * 1024, "1.0 TiB"},
		{1024 * 1024 * 1024 * 1024 * 1024, "1.0 PiB"},
	}
	for _, test := range tests {
		if got := FormatSize(test.size); got != test.want {
			t.Errorf("FormatSize(%d) = %q, want %q", test.size, got, test.want)
		}
	}
}

func TestFormatAge(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		then time.Time
		want string
	}{
		{time.Time{}, "0m"},
		{now.Add(time.Minute), "0m"},
		{now.Add(-5 * time.Minute), "5m"},
		{now.Add(-3 * time.Hour), "3h"},
		{now.Add(-3 * 24 * time.Hour), "3d"},
		{now.Add(-65 * 24 * time.Hour), "2mo"},
		{now.Add(-800 * 24 * time.Hour), "2y"},
	}
	for _, test := range tests {
		if got := FormatAge(test.then, now); got != test.want {
			t.Errorf("FormatAge(%s) = %q, want %q", test.then, got, test.want)
		}
	}
}

func TestWriteTableWidthsAndFlags(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	sessions := []Session{
		{
			Provider:  ProviderCodex,
			ID:        "019a0000-0000-7000-8000-000000000001",
			Title:     "A very long title that must be truncated for narrow output",
			CWD:       "/work/example/very/long/project/path",
			UpdatedAt: now.Add(-90 * time.Minute),
			Size:      2 * 1024,
			Indexed:   true,
			Active:    true,
			Pinned:    true,
			Archived:  true,
		},
		{
			Provider:    ProviderAgy,
			ID:          "019a0000-0000-7000-8000-000000000002",
			Name:        "Name preferred",
			UpdatedAt:   now.Add(-2 * time.Hour),
			Size:        10,
			MissingFile: true,
		},
		{
			Provider:  Provider("custom"),
			ID:        "orphan",
			UpdatedAt: now.Add(-3 * time.Hour),
		},
	}

	for _, width := range []string{"100", "120", "150"} {
		t.Run(width, func(t *testing.T) {
			t.Setenv("COLUMNS", width)
			var out bytes.Buffer
			WriteTable(&out, sessions, now)
			output := out.String()
			for _, want := range []string{"#", "Codex", "Agy", "活动", "无文件", "孤立"} {
				if !strings.Contains(output, want) {
					t.Fatalf("table missing %q:\n%s", want, output)
				}
			}
			if width == "150" && !strings.Contains(output, "活动,置顶,归档") {
				t.Fatalf("wide table truncated flags:\n%s", output)
			}
			if width == "150" && !strings.Contains(output, "目录") {
				t.Fatalf("wide table missing CWD column:\n%s", output)
			}
			if !strings.Contains(output, "019a0000") ||
				strings.Contains(output, "019a0000-0000-7000-8000-000000000001") {
				t.Fatalf("table did not use a short full-width ID:\n%s", output)
			}
			if width != "150" && strings.Contains(output, "目录") {
				t.Fatalf("narrow table contains CWD column:\n%s", output)
			}
		})
	}
}

func TestTerminalWidth(t *testing.T) {
	original := getTerminalSize
	t.Cleanup(func() { getTerminalSize = original })

	getTerminalSize = func(int) (int, int, error) {
		return 123, 40, nil
	}
	file, err := os.CreateTemp(t.TempDir(), "terminal")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if got := terminalWidth(file); got != 123 {
		t.Fatalf("terminalWidth from terminal = %d, want 123", got)
	}
	getTerminalSize = func(int) (int, int, error) {
		return 79, 40, nil
	}
	t.Setenv("COLUMNS", "invalid")
	if got := terminalWidth(file); got != 160 {
		t.Fatalf("terminalWidth invalid fallback = %d, want 160", got)
	}
	getTerminalSize = func(int) (int, int, error) {
		return 0, 0, errors.New("not a terminal")
	}
	t.Setenv("COLUMNS", "90")
	if got := terminalWidth(file); got != 90 {
		t.Fatalf("terminalWidth from COLUMNS = %d, want 90", got)
	}
}

func TestPadAndTruncate(t *testing.T) {
	t.Parallel()

	if got := pad("abc", 3); got != "abc" {
		t.Fatalf("pad exact = %q", got)
	}
	if got := pad("abc", 5); got != "abc  " {
		t.Fatalf("pad short = %q", got)
	}
	if got := pad("abcdef", 5); got != "ab..." {
		t.Fatalf("pad long = %q", got)
	}
	if got := truncate("abcdef", 0); got != "" {
		t.Fatalf("truncate zero = %q", got)
	}
	if got := truncate("abc", 3); got != "abc" {
		t.Fatalf("truncate exact = %q", got)
	}
	if got := truncate("abcdef", 2); got != ".." {
		t.Fatalf("truncate tiny = %q", got)
	}
	if got := truncate("abcdef", 5); got != "ab..." {
		t.Fatalf("truncate long = %q", got)
	}
	if got := truncate("你好世界", 7); got != "你好..." {
		t.Fatalf("truncate wide runes = %q", got)
	}
}
