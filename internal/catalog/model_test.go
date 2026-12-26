package catalog

import (
	"testing"
	"time"
)

func TestProviderLabelAndParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		provider Provider
		label    string
	}{
		{ProviderCodex, "Codex"},
		{ProviderAgy, "Agy"},
		{Provider("custom"), "custom"},
	}
	for _, test := range tests {
		if got := test.provider.Label(); got != test.label {
			t.Errorf("Provider(%q).Label() = %q, want %q", test.provider, got, test.label)
		}
	}

	parseTests := []struct {
		raw  string
		want Provider
	}{
		{"", ""},
		{" all ", ""},
		{"CODEX", ProviderCodex},
		{"agy", ProviderAgy},
		{"Antigravity", ProviderAgy},
		{"antigravity-cli", ProviderAgy},
	}
	for _, test := range parseTests {
		got, err := ParseProvider(test.raw)
		if err != nil {
			t.Fatalf("ParseProvider(%q): %v", test.raw, err)
		}
		if got != test.want {
			t.Errorf("ParseProvider(%q) = %q, want %q", test.raw, got, test.want)
		}
	}
	if _, err := ParseProvider("unknown"); err == nil {
		t.Fatal("ParseProvider(unknown) unexpectedly succeeded")
	}
}

func TestSessionDisplayTitle(t *testing.T) {
	t.Parallel()

	if got := (Session{Name: "name", Title: "title"}).DisplayTitle(); got != "name" {
		t.Fatalf("DisplayTitle with name = %q", got)
	}
	if got := (Session{Title: "title"}).DisplayTitle(); got != "title" {
		t.Fatalf("DisplayTitle with title = %q", got)
	}
	if got := (Session{}).DisplayTitle(); got != "(untitled)" {
		t.Fatalf("DisplayTitle fallback = %q", got)
	}
}

func TestSessionShortID(t *testing.T) {
	t.Parallel()

	const fullID = "019a0000-0000-7000-8000-000000000001"
	if got := (Session{ID: fullID}).ShortID(); got != "019a0000" {
		t.Fatalf("ShortID full = %q", got)
	}
	if got := (Session{ID: "short"}).ShortID(); got != "short" {
		t.Fatalf("ShortID short = %q", got)
	}
	if got := (Session{ID: "你好世界一二三四五六"}).ShortID(); got != "你好世界一二三四" {
		t.Fatalf("ShortID unicode = %q", got)
	}
}

func TestUnixMillis(t *testing.T) {
	t.Parallel()

	if got := unixMillis(1234, 10); !got.Equal(time.UnixMilli(1234)) {
		t.Fatalf("unixMillis millis = %s", got)
	}
	if got := unixMillis(0, 10); !got.Equal(time.Unix(10, 0)) {
		t.Fatalf("unixMillis seconds = %s", got)
	}
	if got := unixMillis(0, 0); !got.IsZero() {
		t.Fatalf("unixMillis zero = %s", got)
	}
}
