package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return Run(args, stdin, stdout, stderr, "test")
}

func TestParseSelection(t *testing.T) {
	t.Parallel()

	got, err := parseSelection("1, 3-5，3", 6)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{0, 2, 3, 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSelection = %v, want %v", got, want)
	}

	got, err = parseSelection("all", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Fatalf("parseSelection(all) = %v", got)
	}

	for _, input := range []string{"", "0", "7", "4-2", "1-9", "abc"} {
		if _, err := parseSelection(input, 6); err == nil {
			t.Fatalf("parseSelection(%q) unexpectedly succeeded", input)
		}
	}
}

func TestRunCleanDryRunAndConfirmedDelete(t *testing.T) {
	home := t.TempDir()
	emptyAgy := filepath.Join(home, "missing-agy")
	const id = "019a0000-0000-7000-8000-000000000020"
	sessionPath := filepath.Join(home, "sessions", "2026", "12", "26", "rollout-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(sessionPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		`{"timestamp":"2026-12-26T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/demo","timestamp":"2026-12-26T10:00:00Z"}}`,
		`{"timestamp":"2026-12-26T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"demo prompt"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(sessionPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	exitCode := run(
		[]string{"clean", "--home", home, "--agy-home", emptyAgy, "--id", id, "--dry-run"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != 0 {
		t.Fatalf("dry-run exit code = %d, stderr = %s", exitCode, stderr.String())
	}
	if !strings.Contains(stdout.String(), "[DRY-RUN]") {
		t.Fatalf("dry-run output missing marker:\n%s", stdout.String())
	}
	if _, err := os.Stat(sessionPath); err != nil {
		t.Fatalf("dry-run removed session file: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = run(
		[]string{"clean", "--home", home, "--agy-home", emptyAgy, "--id", id, "--yes"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != 0 {
		t.Fatalf("clean exit code = %d, stderr = %s\nstdout:\n%s", exitCode, stderr.String(), stdout.String())
	}
	if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
		t.Fatalf("expected session file to be removed, stat error = %v", err)
	}
	if !strings.Contains(stdout.String(), "清理结果") {
		t.Fatalf("clean output missing summary:\n%s", stdout.String())
	}
}

func TestRunWithoutArgsStartsInteractiveMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("AGY_HOME", filepath.Join(home, "missing-agy"))

	const id = "019a0000-0000-7000-8000-000000000030"
	sessionPath := filepath.Join(home, "sessions", "2026", "12", "26", "rollout-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(sessionPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		`{"timestamp":"2026-12-26T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/demo","timestamp":"2026-12-26T10:00:00Z"}}`,
		`{"timestamp":"2026-12-26T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"interactive prompt"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(sessionPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	exitCode := run(
		nil,
		strings.NewReader("1\nyes\nq\n"),
		&stdout,
		&stderr,
	)
	if exitCode != 0 {
		t.Fatalf("interactive exit code = %d, stderr = %s\nstdout:\n%s", exitCode, stderr.String(), stdout.String())
	}
	output := stdout.String()
	if !strings.Contains(output, "interactive prompt") {
		t.Fatalf("interactive mode did not display session immediately:\n%s", output)
	}
	if strings.Count(output, "Codex 数据目录:") != 2 {
		t.Fatalf("interactive mode did not refresh after cleanup:\n%s", output)
	}
	if !strings.Contains(output, "清理结果") || !strings.Contains(output, "已退出") {
		t.Fatalf("interactive output missing expected sections:\n%s", output)
	}
	if strings.Contains(output, "\x1b") {
		t.Fatalf("non-terminal output must not contain ANSI escape sequences:\n%q", output)
	}
	if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
		t.Fatalf("expected session file to be removed, stat error = %v", err)
	}
}

func TestRunCleanAgyAgentFilter(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")

	root := t.TempDir()
	codexHome := filepath.Join(root, "missing-codex")
	agyHome := filepath.Join(root, "agy")
	const id = "019a0000-0000-7000-8000-000000000040"
	sessionDir := filepath.Join(agyHome, "brain", id)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "transcript.jsonl"), []byte("session"), 0o600); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(agyHome, "cache", "conversation_metadata.json")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatal(err)
	}
	cache := `{"conversations":{"` + id + `":{"summary":{"ID":"` + id + `","Title":"Agy target"}}}}`
	if err := os.WriteFile(cachePath, []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	exitCode := run(
		[]string{
			"clean",
			"--codex-home", codexHome,
			"--agy-home", agyHome,
			"--agent", "agy",
			"--id", id,
			"--yes",
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if exitCode != 0 {
		t.Fatalf("Agy clean exit code = %d, stderr = %s\nstdout:\n%s", exitCode, stderr.String(), stdout.String())
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("expected Agy brain directory to be removed, stat error = %v", err)
	}
	cacheData, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cacheData), id) {
		t.Fatalf("Agy metadata cache still contains removed session:\n%s", cacheData)
	}
}

func TestInteractiveCommandRedrawsOnResize(t *testing.T) {
	input := make(chan inputResult, 1)
	resize := make(chan os.Signal, 1)
	redrawn := make(chan struct{})
	result := make(chan struct {
		command string
		ok      bool
		err     error
	}, 1)

	go func() {
		command, ok, err := readInteractiveCommand(input, resize, func() {
			close(redrawn)
		})
		result <- struct {
			command string
			ok      bool
			err     error
		}{command: command, ok: ok, err: err}
	}()

	resize <- os.Interrupt
	select {
	case <-redrawn:
	case <-time.After(2 * time.Second):
		t.Fatal("resize did not trigger a redraw")
	}
	input <- inputResult{line: "r\n"}

	select {
	case got := <-result:
		if got.err != nil || !got.ok || got.command != "r" {
			t.Fatalf("unexpected command result: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("command reader did not return after input")
	}
}

func TestRunVersionForms(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		exitCode := run(args, strings.NewReader(""), &stdout, &stderr)
		if exitCode != 0 {
			t.Fatalf("run(%v) exit code = %d, stderr = %s", args, exitCode, stderr.String())
		}
		if got := stdout.String(); got != "agent-session-clean test\n" {
			t.Fatalf("run(%v) stdout = %q", args, got)
		}
		if stderr.Len() != 0 {
			t.Fatalf("run(%v) stderr = %q", args, stderr.String())
		}
	}
}

func TestRunCommandHelp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"--help"}, want: "agent-session-clean clean"},
		{args: []string{"list", "--help"}, want: "agent-session-clean list [flags]"},
		{args: []string{"clean", "--help"}, want: "--dry-run"},
		{args: []string{"interactive", "--help"}, want: "agent-session-clean interactive [flags]"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		exitCode := run(test.args, strings.NewReader(""), &stdout, &stderr)
		if exitCode != 0 {
			t.Fatalf("run(%v) exit code = %d, stderr = %s", test.args, exitCode, stderr.String())
		}
		if !strings.Contains(stdout.String(), test.want) {
			t.Fatalf("run(%v) output missing %q:\n%s", test.args, test.want, stdout.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("run(%v) stderr = %q", test.args, stderr.String())
		}
	}
}

func TestRunRejectsInvalidArguments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args       []string
		wantStderr string
	}{
		{args: []string{"clean", "--keep", "-1"}, wantStderr: "--keep 不能为负数"},
		{args: []string{"list", "--limit", "-1"}, wantStderr: "--limit 不能为负数"},
		{args: []string{"clean", "--yes"}, wantStderr: "--yes 不能在没有筛选条件时使用"},
		{args: []string{"list", "unexpected"}, wantStderr: "list 不接受位置参数"},
		{args: []string{"--unknown"}, wantStderr: "unknown flag: --unknown"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		exitCode := run(test.args, strings.NewReader(""), &stdout, &stderr)
		if exitCode != 2 {
			t.Fatalf("run(%v) exit code = %d, want 2", test.args, exitCode)
		}
		if !strings.Contains(stderr.String(), test.wantStderr) {
			t.Fatalf("run(%v) stderr missing %q:\n%s", test.args, test.wantStderr, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("run(%v) stdout = %q", test.args, stdout.String())
		}
	}
}

func TestRunListFiltersByAgent(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")

	codexHome, agyHome, codexTitle, agyTitle := prepareAgentFilterFixture(t)
	tests := []struct {
		name string
		args []string
		want string
		deny string
	}{
		{
			name: "agent codex",
			args: []string{"list", "--codex-home", codexHome, "--agy-home", agyHome, "--agent", "codex"},
			want: codexTitle,
			deny: agyTitle,
		},
		{
			name: "agent agy",
			args: []string{"list", "--codex-home", codexHome, "--agy-home", agyHome, "--agent", "agy"},
			want: agyTitle,
			deny: codexTitle,
		},
		{
			name: "legacy provider alias",
			args: []string{"list", "--codex-home", codexHome, "--agy-home", agyHome, "--provider", "codex"},
			want: codexTitle,
			deny: agyTitle,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exitCode := run(test.args, strings.NewReader(""), &stdout, &stderr)
			if exitCode != 0 {
				t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), test.want) {
				t.Fatalf("output missing %q:\n%s", test.want, stdout.String())
			}
			if strings.Contains(stdout.String(), test.deny) {
				t.Fatalf("output unexpectedly contains %q:\n%s", test.deny, stdout.String())
			}
		})
	}
}

func TestRunInteractiveAgentFilter(t *testing.T) {
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("AGY_CONVERSATION_ID", "")

	codexHome, agyHome, codexTitle, agyTitle := prepareAgentFilterFixture(t)

	t.Run("startup flag", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		exitCode := run(
			[]string{
				"--codex-home", codexHome,
				"--agy-home", agyHome,
				"--agent", "codex",
			},
			strings.NewReader("q\n"),
			&stdout,
			&stderr,
		)
		if exitCode != 0 {
			t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr.String())
		}
		output := stdout.String()
		if !strings.Contains(output, "Agent 筛选: codex") || !strings.Contains(output, codexTitle) {
			t.Fatalf("Codex filter was not applied:\n%s", output)
		}
		if strings.Contains(output, agyTitle) {
			t.Fatalf("Codex filter displayed Agy session:\n%s", output)
		}
	})

	t.Run("interactive switch", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		exitCode := run(
			[]string{"--codex-home", codexHome, "--agy-home", agyHome},
			strings.NewReader("agent agy\nq\n"),
			&stdout,
			&stderr,
		)
		if exitCode != 0 {
			t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr.String())
		}
		const marker = "已切换 Agent 筛选: agy。"
		output := stdout.String()
		position := strings.Index(output, marker)
		if position < 0 {
			t.Fatalf("switch marker missing:\n%s", output)
		}
		afterSwitch := output[position+len(marker):]
		if !strings.Contains(afterSwitch, "Agent 筛选: agy") ||
			!strings.Contains(afterSwitch, agyTitle) {
			t.Fatalf("Agy filter was not applied after switch:\n%s", afterSwitch)
		}
		if strings.Contains(afterSwitch, codexTitle) {
			t.Fatalf("Codex session remained after switching to Agy:\n%s", afterSwitch)
		}
	})
}

func prepareAgentFilterFixture(
	t *testing.T,
) (codexHome, agyHome, codexTitle, agyTitle string) {
	t.Helper()

	root := t.TempDir()
	codexHome = filepath.Join(root, "codex")
	agyHome = filepath.Join(root, "agy")
	codexTitle = "Unique Codex Agent filter prompt"
	agyTitle = "Unique Agy Agent filter prompt"

	const (
		codexID = "019a0000-0000-7000-8000-000000000061"
		agyID   = "019a0000-0000-7000-8000-000000000062"
	)
	codexSession := filepath.Join(
		codexHome,
		"sessions",
		"2026",
		"12",
		"26",
		"rollout-"+codexID+".jsonl",
	)
	if err := os.MkdirAll(filepath.Dir(codexSession), 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		`{"timestamp":"2026-12-26T10:00:00Z","type":"session_meta","payload":{"id":"` + codexID + `","cwd":"/work/codex","timestamp":"2026-12-26T10:00:00Z"}}`,
		`{"timestamp":"2026-12-26T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"` + codexTitle + `"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexSession, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	agyMetadata := filepath.Join(agyHome, "cache", "conversation_metadata.json")
	if err := os.MkdirAll(filepath.Dir(agyMetadata), 0o755); err != nil {
		t.Fatal(err)
	}
	metadata := `{"conversations":{"` + agyID + `":{"summary":{"ID":"` + agyID +
		`","Title":"` + agyTitle + `","UpdatedAt":"2026-12-25T10:00:00Z"}}}}`
	if err := os.WriteFile(agyMetadata, []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	return codexHome, agyHome, codexTitle, agyTitle
}
