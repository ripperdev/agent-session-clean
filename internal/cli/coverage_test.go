package cli

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

func replaceCLIDependency[T any](t *testing.T, target *T, replacement T) {
	t.Helper()
	original := *target
	*target = replacement
	t.Cleanup(func() {
		*target = original
	})
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

type failingReader struct {
	err error
}

func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestExitErrorsAndRunFallback(t *testing.T) {
	if got := (&exitError{message: "failure"}).Error(); got != "failure" {
		t.Fatalf("exitError with message = %q", got)
	}
	if got := (&exitError{code: 3}).Error(); got != "exit status 3" {
		t.Fatalf("exitError.Error = %q", got)
	}
	if err := silentExit(4); err == nil {
		t.Fatal("silentExit returned nil")
	}

	replaceCLIDependency(t, &executeRoot, func(*cobra.Command) error {
		return errors.New("execute failed")
	})
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"list"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 2 {
		t.Fatalf("Run fallback code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "execute failed") ||
		!strings.Contains(stderr.String(), "用法:") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestFilterOptionsBuildErrors(t *testing.T) {
	tests := []filterOptions{
		{provider: "unknown"},
		{provider: "all", olderThan: "bad"},
		{provider: "all", largerThan: "bad"},
	}
	for _, options := range tests {
		if _, err := options.build(); err == nil {
			t.Fatalf("filterOptions.build(%+v) unexpectedly succeeded", options)
		}
	}
}

func TestRenderHelpers(t *testing.T) {
	var out bytes.Buffer
	printCleanResult(&out, cleaner.Result{
		Sessions:           2,
		SessionFiles:       3,
		SessionBytes:       2048,
		IndexEntries:       4,
		DatabaseRows:       5,
		DatabasesChanged:   2,
		DatabaseBytesFreed: 1024,
	}, true)
	printCleanResult(&out, cleaner.Result{DatabasesChanged: 1}, false)
	printProtectionSummary(&out, 0, 0)
	printProtectionSummary(&out, 1, 2)
	printWarnings(&out, []string{"first", "second"})
	output := out.String()
	for _, want := range []string{"SQLite 回收空间", "空间尚未压缩", "活动会话", "警告: first", "警告: second"} {
		if !strings.Contains(output, want) {
			t.Fatalf("render output missing %q:\n%s", want, output)
		}
	}
}

func TestIsTerminalBranches(t *testing.T) {
	if isTerminal(strings.NewReader("")) {
		t.Fatal("strings.Reader treated as terminal")
	}
	regular, err := os.CreateTemp(t.TempDir(), "regular")
	if err != nil {
		t.Fatal(err)
	}
	defer regular.Close()
	if isTerminal(regular) {
		t.Fatal("regular file treated as terminal")
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	if !isTerminal(devNull) {
		t.Fatal("character device was not treated as terminal")
	}
	closed, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if isTerminal(closed) {
		t.Fatal("closed file treated as terminal")
	}
}

func TestReadSelectionAndConfirmBranches(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	chosen, cancelled, err := readSelection(bufio.NewReader(strings.NewReader("1,3\n")), &out, 4)
	if err != nil || cancelled || len(chosen) != 2 {
		t.Fatalf("readSelection = %v, %v, %v", chosen, cancelled, err)
	}
	chosen, cancelled, err = readSelection(bufio.NewReader(strings.NewReader("\n")), &out, 4)
	if err != nil || !cancelled || chosen != nil {
		t.Fatalf("cancelled readSelection = %v, %v, %v", chosen, cancelled, err)
	}
	_, _, err = readSelection(bufio.NewReader(failingReader{err: errors.New("read failed")}), &out, 4)
	if err == nil || !strings.Contains(err.Error(), "read failed") {
		t.Fatalf("readSelection error = %v", err)
	}
	_, _, err = readSelection(bufio.NewReader(strings.NewReader("bad\nbad\nbad\n")), &out, 4)
	if err == nil || !strings.Contains(err.Error(), "次数过多") {
		t.Fatalf("readSelection retry error = %v", err)
	}
	if _, err := parseSelection("1-2-3", 4); err == nil {
		t.Fatal("multi-dash range was accepted")
	}

	reader := bufio.NewReader(strings.NewReader("YeS\n"))
	if !confirmClean(reader, &out, 2) {
		t.Fatal("case-insensitive yes was rejected")
	}
	reader = bufio.NewReader(strings.NewReader("no\n"))
	if confirmClean(reader, &out, 2) {
		t.Fatal("no was accepted")
	}
	reader = bufio.NewReader(failingReader{err: errors.New("confirm failed")})
	if confirmClean(reader, &out, 2) {
		t.Fatal("confirmation read error was accepted")
	}
}

func TestStartLineSourceBranches(t *testing.T) {
	t.Parallel()

	input := startLineSource(bufio.NewReader(strings.NewReader("line")))
	got := <-input
	if got.line != "line" || got.err != nil || got.eof {
		t.Fatalf("line result = %+v", got)
	}
	if eof := <-input; !eof.eof {
		t.Fatalf("EOF result = %+v", eof)
	}

	input = startLineSource(bufio.NewReader(failingReader{err: errors.New("source failed")}))
	if got := <-input; got.err == nil {
		t.Fatalf("source error result = %+v", got)
	}
}

func TestInteractiveChannelHelpers(t *testing.T) {
	t.Parallel()

	closed := make(chan inputResult)
	close(closed)
	resize := make(chan os.Signal, 1)
	if _, ok, err := readInteractiveCommand(closed, resize, func() {}); err != nil || ok {
		t.Fatalf("closed command channel = ok %v, err %v", ok, err)
	}

	input := make(chan inputResult, 1)
	input <- inputResult{err: errors.New("command failed")}
	if _, _, err := readInteractiveCommand(input, resize, func() {}); err == nil {
		t.Fatal("command channel error was ignored")
	}
	input <- inputResult{eof: true}
	if _, ok, err := readInteractiveCommand(input, resize, func() {}); err != nil || ok {
		t.Fatalf("command EOF = ok %v, err %v", ok, err)
	}

	if confirmed, err := waitForConfirmation(closed, resize, func() {}); err != nil || confirmed {
		t.Fatalf("closed confirmation channel = %v, %v", confirmed, err)
	}
	input <- inputResult{eof: true}
	if confirmed, err := waitForConfirmation(input, resize, func() {}); err != nil || confirmed {
		t.Fatalf("confirmation EOF = %v, %v", confirmed, err)
	}
	input <- inputResult{err: errors.New("confirm failed")}
	if _, err := waitForConfirmation(input, resize, func() {}); err == nil {
		t.Fatal("confirmation channel error was ignored")
	}
	input <- inputResult{line: " YES "}
	if confirmed, err := waitForConfirmation(input, resize, func() {}); err != nil || !confirmed {
		t.Fatalf("confirmation yes = %v, %v", confirmed, err)
	}

	redrawn := make(chan struct{})
	input = make(chan inputResult, 1)
	go func() {
		resize <- os.Interrupt
		<-redrawn
		input <- inputResult{line: "yes"}
	}()
	if confirmed, err := waitForConfirmation(input, resize, func() {
		close(redrawn)
	}); err != nil || !confirmed {
		t.Fatalf("confirmation after resize = %v, %v", confirmed, err)
	}
}

func TestInteractiveDisplayHelpers(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	locations := catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}
	const (
		activeID = "019a0001-0000-7000-8000-000000000451"
		pinnedID = "019a0002-0000-7000-8000-000000000452"
		safeID   = "019a0003-0000-7000-8000-000000000453"
	)
	sessions := []catalog.Session{
		{Provider: catalog.ProviderCodex, ID: activeID, Active: true},
		{Provider: catalog.ProviderAgy, ID: pinnedID, Pinned: true},
		{Provider: catalog.ProviderCodex, ID: safeID, Size: 10},
	}
	var out bytes.Buffer
	printInteractiveOverview(&out, locations, catalog.ProviderCodex, sessions, now)
	if strings.Contains(out.String(), activeID) || !strings.Contains(out.String(), "019a0001") {
		t.Fatalf("interactive overview did not shorten ID:\n%s", out.String())
	}
	empty := out.Len()
	printInteractiveOverview(&out, locations, "", nil, now)
	if out.Len() <= empty || !strings.Contains(out.String(), "当前没有本地") {
		t.Fatalf("interactive overview output:\n%s", out.String())
	}
	clearTerminal(&out, true)
	if !strings.Contains(out.String(), "\x1b[2J") {
		t.Fatal("clearTerminal did not write escape sequence")
	}
	clearTerminal(&out, false)
	printInteractiveCommands(&out, sessions, catalog.ProviderAgy)
	printSelectedSessions(&out, sessions[2:])
	if strings.Contains(out.String(), activeID) || strings.Contains(out.String(), pinnedID) ||
		strings.Contains(out.String(), safeID) || !strings.Contains(out.String(), "019a0003") {
		t.Fatalf("interactive selection output contained a full ID:\n%s", out.String())
	}
	if got := len(interactiveSafeSessions(sessions)); got != 1 {
		t.Fatalf("safe session count = %d", got)
	}
	if got := interactiveProtectedReason(sessions[:1]); !strings.Contains(got, "活动") {
		t.Fatalf("active protected reason = %q", got)
	} else if strings.Contains(got, activeID) || !strings.Contains(got, "019a0001") {
		t.Fatalf("active protected reason did not shorten ID = %q", got)
	}
	if got := interactiveProtectedReason(sessions[1:2]); !strings.Contains(got, "置顶") {
		t.Fatalf("pinned protected reason = %q", got)
	} else if strings.Contains(got, pinnedID) || !strings.Contains(got, "019a0002") {
		t.Fatalf("pinned protected reason did not shorten ID = %q", got)
	}
	if got := interactiveProtectedReason(sessions[2:]); got != "" {
		t.Fatalf("safe protected reason = %q", got)
	}

	var filteredProvider catalog.Provider
	handledProvider, handled := applyInteractiveAgentCommand("selection", filteredProvider, &out)
	if handled || handledProvider != filteredProvider {
		t.Fatalf("non-agent command handled = %v, %v", handled, handledProvider)
	}
	if _, handled := applyInteractiveAgentCommand("agent", "", &out); !handled {
		t.Fatal("empty agent command was not handled")
	}
	if _, handled := applyInteractiveAgentCommand("agent agy extra", "", &out); !handled {
		t.Fatal("invalid agent arity was not handled")
	}
	if _, handled := applyInteractiveAgentCommand("agent invalid", "", &out); !handled {
		t.Fatal("invalid agent was not handled")
	}
	next, handled := applyInteractiveAgentCommand("agent agy", "", &out)
	if !handled || next != catalog.ProviderAgy {
		t.Fatalf("agent agy = %q, %v", next, handled)
	}
}

func TestResizeSubscriptionEnabled(t *testing.T) {
	stop := subscribeResize(make(chan os.Signal, 1), true)
	stop()
	stop = subscribeResize(make(chan os.Signal, 1), false)
	stop()
}
