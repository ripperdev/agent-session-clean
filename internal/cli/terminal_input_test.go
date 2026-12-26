package cli

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestNewInteractiveInputBranches(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	t.Run("non-terminal output", func(t *testing.T) {
		input := newInteractiveInput(strings.NewReader("q\n"), &bytes.Buffer{}, false)
		if _, ok := input.(*streamInput); !ok {
			t.Fatalf("input type = %T, want *streamInput", input)
		}
		input.Close()
	})

	t.Run("non-terminal input", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return false })
		input := newInteractiveInput(strings.NewReader("q\n"), &bytes.Buffer{}, true)
		if _, ok := input.(*streamInput); !ok {
			t.Fatalf("input type = %T, want *streamInput", input)
		}
		input.Close()
	})

	t.Run("terminal flag without file", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		input := newInteractiveInput(strings.NewReader("q\n"), &bytes.Buffer{}, true)
		if _, ok := input.(*streamInput); !ok {
			t.Fatalf("input type = %T, want *streamInput", input)
		}
		input.Close()
	})

	t.Run("terminal setup failure", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		replaceCLIDependency(t, &prepareTerminalInputFn, func(*os.File) (func() error, error) {
			return nil, errors.New("mode failed")
		})
		input := newInteractiveInput(file, &bytes.Buffer{}, true)
		if _, ok := input.(*streamInput); !ok {
			t.Fatalf("input type = %T, want *streamInput", input)
		}
		input.Close()
	})

	t.Run("terminal setup success", func(t *testing.T) {
		replaceCLIDependency(t, &isTerminalInput, func(io.Reader) bool { return true })
		restored := false
		replaceCLIDependency(t, &prepareTerminalInputFn, func(*os.File) (func() error, error) {
			return func() error {
				restored = true
				return nil
			}, nil
		})
		input := newInteractiveInput(file, &bytes.Buffer{}, true)
		terminal, ok := input.(*terminalInput)
		if !ok {
			t.Fatalf("input type = %T, want *terminalInput", input)
		}
		terminal.Close()
		if !restored {
			t.Fatal("terminal restore was not called")
		}
	})
}

func TestLineEditorApply(t *testing.T) {
	history := []string{"first", "second"}
	editor := lineEditor{
		history:      &history,
		historyIndex: len(history),
		buffer:       []rune("draft"),
		cursor:       len([]rune("draft")),
	}

	editor.apply(keyResult{key: keyUp})
	if string(editor.buffer) != "second" || editor.historyIndex != 1 {
		t.Fatalf("up after draft = %q, %d", string(editor.buffer), editor.historyIndex)
	}
	editor.apply(keyResult{key: keyUp})
	if string(editor.buffer) != "first" || editor.historyIndex != 0 {
		t.Fatalf("second up = %q, %d", string(editor.buffer), editor.historyIndex)
	}
	editor.apply(keyResult{key: keyUp})
	if string(editor.buffer) != "first" || editor.historyIndex != 0 {
		t.Fatalf("up at oldest = %q, %d", string(editor.buffer), editor.historyIndex)
	}
	editor.apply(keyResult{key: keyDown})
	if string(editor.buffer) != "second" || editor.historyIndex != 1 {
		t.Fatalf("down = %q, %d", string(editor.buffer), editor.historyIndex)
	}
	editor.apply(keyResult{key: keyDown})
	if string(editor.buffer) != "draft" || editor.historyIndex != 2 {
		t.Fatalf("down to draft = %q, %d", string(editor.buffer), editor.historyIndex)
	}
	editor.apply(keyResult{key: keyDown})
	if string(editor.buffer) != "draft" {
		t.Fatalf("down at draft = %q", string(editor.buffer))
	}

	empty := lineEditor{history: &[]string{}}
	empty.apply(keyResult{key: keyUp})
	empty.apply(keyResult{key: keyDown})

	editor = lineEditor{buffer: []rune("ab"), cursor: 2}
	editor.apply(keyResult{key: keyRune, value: 'c'})
	editor.apply(keyResult{key: keyLeft})
	editor.apply(keyResult{key: keyRune, value: 'X'})
	if string(editor.buffer) != "abXc" || editor.cursor != 3 {
		t.Fatalf("insert in middle = %q, cursor %d", string(editor.buffer), editor.cursor)
	}
	editor.apply(keyResult{key: keyHome})
	editor.apply(keyResult{key: keyDelete})
	editor.apply(keyResult{key: keyEnd})
	editor.apply(keyResult{key: keyBackspace})
	editor.apply(keyResult{key: keyRight})
	editor.apply(keyResult{key: keyLeft})
	editor.apply(keyResult{key: keyRight})
	editor.apply(keyResult{key: keyLeft})
	editor.apply(keyResult{key: keyBackspace})
	editor.apply(keyResult{key: keyBackspace})
	editor.apply(keyResult{key: keyEOF})
	if string(editor.buffer) != "" || editor.cursor != 0 {
		t.Fatalf("editing result = %q, cursor %d", string(editor.buffer), editor.cursor)
	}
	editor.apply(keyResult{key: keyLeft})
	editor.apply(keyResult{key: keyDelete})
	editor.apply(keyResult{key: keyUnknown})
}

func TestTerminalInputReadLineAndHistory(t *testing.T) {
	keys := make(chan keyResult, 16)
	keys <- keyResult{key: keyRune, value: 'h'}
	keys <- keyResult{key: keyRune, value: 'i'}
	keys <- keyResult{key: keyLeft}
	keys <- keyResult{key: keyRune, value: '!'}
	keys <- keyResult{key: keyEnter}

	var out bytes.Buffer
	input := &terminalInput{keys: keys, out: &out}
	line, ok, err := input.ReadCommand("> ", nil, func() {})
	if err != nil || !ok || line != "h!i" {
		t.Fatalf("ReadCommand = %q, %v, %v", line, ok, err)
	}
	if !strings.Contains(out.String(), "\x1b[1D") {
		t.Fatalf("cursor movement was not rendered: %q", out.String())
	}
	if len(input.history) != 1 || input.history[0] != "h!i" {
		t.Fatalf("history = %v", input.history)
	}

	keys <- keyResult{key: keyUp}
	keys <- keyResult{key: keyEnter}
	line, ok, err = input.ReadCommand("> ", nil, func() {})
	if err != nil || !ok || line != "h!i" {
		t.Fatalf("history ReadCommand = %q, %v, %v", line, ok, err)
	}
	if len(input.history) != 2 {
		t.Fatalf("history after recall = %v", input.history)
	}

	keys <- keyResult{key: keyEnter}
	line, ok, err = input.ReadCommand("> ", nil, func() {})
	if err != nil || !ok || line != "" || len(input.history) != 2 {
		t.Fatalf("empty ReadCommand = %q, %v, %v, history %v", line, ok, err, input.history)
	}

	keys <- keyResult{key: keyEOF}
	if _, ok, err := input.ReadCommand("> ", nil, func() {}); err != nil || ok {
		t.Fatalf("empty EOF = ok %v, err %v", ok, err)
	}

	keys <- keyResult{key: keyRune, value: 'x'}
	keys <- keyResult{key: keyLeft}
	keys <- keyResult{key: keyEOF}
	keys <- keyResult{key: keyEnter}
	line, ok, err = input.ReadCommand("> ", nil, func() {})
	if err != nil || !ok || line != "" {
		t.Fatalf("non-empty EOF = %q, %v, %v", line, ok, err)
	}

	keys <- keyResult{key: keyError, err: errors.New("key failed")}
	if _, _, err := input.ReadCommand("> ", nil, func() {}); err == nil {
		t.Fatal("key error was ignored")
	}

	closed := make(chan keyResult)
	close(closed)
	input.keys = closed
	if _, ok, err := input.ReadCommand("> ", nil, func() {}); err != nil || ok {
		t.Fatalf("closed keys = ok %v, err %v", ok, err)
	}
}

func TestTerminalInputResizeRedraw(t *testing.T) {
	keys := make(chan keyResult)
	resize := make(chan os.Signal, 1)
	redrawn := make(chan struct{})
	type readResult struct {
		line string
		ok   bool
		err  error
	}
	result := make(chan readResult, 1)
	input := &terminalInput{keys: keys, out: &bytes.Buffer{}}

	go func() {
		line, ok, err := input.ReadCommand("[all] > ", resize, func() {
			close(redrawn)
		})
		result <- readResult{line: line, ok: ok, err: err}
	}()

	resize <- os.Interrupt
	<-redrawn
	keys <- keyResult{key: keyEnter}
	got := <-result
	if got.err != nil || !got.ok || got.line != "" {
		t.Fatalf("resize result = %+v", got)
	}
}

func TestTerminalInputConfirmation(t *testing.T) {
	tests := []struct {
		name    string
		history []string
		input   []keyResult
		want    bool
		wantErr bool
	}{
		{
			name:  "yes",
			input: []keyResult{{key: keyRune, value: 'y'}, {key: keyRune, value: 'e'}, {key: keyRune, value: 's'}, {key: keyEnter}},
			want:  true,
		},
		{
			name:    "ignores command history",
			history: []string{"q"},
			input:   []keyResult{{key: keyUp}, {key: keyRune, value: 'y'}, {key: keyRune, value: 'e'}, {key: keyRune, value: 's'}, {key: keyEnter}},
			want:    true,
		},
		{
			name:  "no",
			input: []keyResult{{key: keyRune, value: 'n'}, {key: keyRune, value: 'o'}, {key: keyEnter}},
			want:  false,
		},
		{name: "EOF", input: []keyResult{{key: keyEOF}}, want: false},
		{name: "error", input: []keyResult{{key: keyError, err: errors.New("confirm failed")}}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keys := make(chan keyResult, len(test.input))
			for _, result := range test.input {
				keys <- result
			}
			input := &terminalInput{keys: keys, out: &bytes.Buffer{}, history: test.history}
			confirmed, err := input.ReadConfirmation("confirm: ", nil, func() {})
			if test.wantErr {
				if err == nil {
					t.Fatal("confirmation error was ignored")
				}
				return
			}
			if err != nil || confirmed != test.want {
				t.Fatalf("confirmed = %v, err = %v, want %v", confirmed, err, test.want)
			}
			if len(input.history) != len(test.history) {
				t.Fatalf("confirmation modified history: got %v, want %v", input.history, test.history)
			}
			for i := range test.history {
				if input.history[i] != test.history[i] {
					t.Fatalf("confirmation modified history: got %v, want %v", input.history, test.history)
				}
			}
		})
	}
}

func TestRenderTerminalLine(t *testing.T) {
	var out bytes.Buffer
	input := &terminalInput{out: &out}
	input.renderLine("> ", []rune("你好a"), 1)
	if !strings.Contains(out.String(), "> 你好a") || !strings.Contains(out.String(), "\x1b[3D") {
		t.Fatalf("renderLine = %q", out.String())
	}

	out.Reset()
	input.renderLine("> ", []rune("ok"), 2)
	if strings.Contains(out.String(), "D") {
		t.Fatalf("end-of-line render moved cursor: %q", out.String())
	}
}

func TestTerminalInputClose(t *testing.T) {
	restored := false
	input := &terminalInput{
		restore: func() error {
			restored = true
			return errors.New("restore failed")
		},
	}
	input.Close()
	if !restored {
		t.Fatal("terminal input was not restored")
	}
}

func TestReadTerminalKeys(t *testing.T) {
	tests := []struct {
		input string
		key   terminalKey
		value rune
	}{
		{"\r", keyEnter, 0},
		{"\n", keyEnter, 0},
		{"\x7f", keyBackspace, 0},
		{"\x08", keyBackspace, 0},
		{"\x04", keyEOF, 0},
		{"a", keyRune, 'a'},
		{"你", keyRune, '你'},
		{"\t", keyUnknown, 0},
		{"\x1b[A", keyUp, 0},
		{"\x1b[B", keyDown, 0},
		{"\x1b[C", keyRight, 0},
		{"\x1b[D", keyLeft, 0},
		{"\x1b[H", keyHome, 0},
		{"\x1b[F", keyEnd, 0},
		{"\x1bOA", keyUp, 0},
		{"\x1b[1;5A", keyUp, 0},
		{"\x1b[1~", keyHome, 0},
		{"\x1b[7~", keyHome, 0},
		{"\x1b[3~", keyDelete, 0},
		{"\x1b[4~", keyEnd, 0},
		{"\x1b[8~", keyEnd, 0},
		{"\x1b[99~", keyUnknown, 0},
		{"\x1bX", keyUnknown, 0},
		{"\x1b", keyError, 0},
		{"\x1b[", keyError, 0},
		{"", keyError, 0},
	}
	for _, test := range tests {
		result := readTerminalKey(bufio.NewReader(strings.NewReader(test.input)))
		if result.key != test.key || result.value != test.value {
			t.Errorf("readTerminalKey(%q) = %+v, want key %v value %q", test.input, result, test.key, test.value)
		}
	}
}

func TestStartTerminalKeySource(t *testing.T) {
	results := startTerminalKeySource(bufio.NewReader(strings.NewReader("a\r")))
	if got := <-results; got.key != keyRune || got.value != 'a' {
		t.Fatalf("first key = %+v", got)
	}
	if got := <-results; got.key != keyEnter {
		t.Fatalf("second key = %+v", got)
	}
	if got := <-results; got.key != keyEOF {
		t.Fatalf("third key = %+v", got)
	}
	if _, ok := <-results; ok {
		t.Fatal("key source remained open after EOF")
	}

	results = startTerminalKeySource(bufio.NewReader(failingReader{err: errors.New("read failed")}))
	if got := <-results; got.key != keyError || got.err == nil {
		t.Fatalf("error key = %+v", got)
	}
	if _, ok := <-results; ok {
		t.Fatal("key source remained open after read error")
	}
}
