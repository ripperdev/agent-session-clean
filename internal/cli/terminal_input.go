package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-runewidth"
)

type interactiveInput interface {
	ReadCommand(prompt string, resize <-chan os.Signal, redraw func()) (string, bool, error)
	ReadConfirmation(prompt string, resize <-chan os.Signal, redraw func()) (bool, error)
	Close()
}

type streamInput struct {
	input <-chan inputResult
	out   io.Writer
}

func (s *streamInput) ReadCommand(
	prompt string,
	resize <-chan os.Signal,
	redraw func(),
) (string, bool, error) {
	fmt.Fprint(s.out, prompt)
	return readInteractiveCommandFn(s.input, resize, func() {
		redraw()
		fmt.Fprint(s.out, prompt)
	})
}

func (s *streamInput) ReadConfirmation(
	prompt string,
	resize <-chan os.Signal,
	redraw func(),
) (bool, error) {
	fmt.Fprint(s.out, prompt)
	return waitForConfirmationFn(s.input, resize, func() {
		redraw()
		fmt.Fprint(s.out, prompt)
	})
}

func (s *streamInput) Close() {}

type terminalKey uint8

const (
	keyUnknown terminalKey = iota
	keyRune
	keyEnter
	keyBackspace
	keyDelete
	keyUp
	keyDown
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyEOF
	keyError
)

type keyResult struct {
	key   terminalKey
	value rune
	err   error
}

type terminalInput struct {
	keys    <-chan keyResult
	out     io.Writer
	restore func() error
	history []string
}

func newInteractiveInput(
	stdin io.Reader,
	stdout io.Writer,
	terminalOutput bool,
) interactiveInput {
	if terminalOutput && isTerminalInput(stdin) {
		if file, ok := stdin.(*os.File); ok {
			restore, err := prepareTerminalInputFn(file)
			if err == nil {
				return &terminalInput{
					keys:    startTerminalKeySource(bufio.NewReader(file)),
					out:     stdout,
					restore: restore,
				}
			}
		}
	}
	return &streamInput{
		input: startLineSourceFn(bufio.NewReader(stdin)),
		out:   stdout,
	}
}

func (t *terminalInput) ReadCommand(
	prompt string,
	resize <-chan os.Signal,
	redraw func(),
) (string, bool, error) {
	return t.readLine(prompt, resize, redraw, true)
}

func (t *terminalInput) ReadConfirmation(
	prompt string,
	resize <-chan os.Signal,
	redraw func(),
) (bool, error) {
	line, ok, err := t.readLine(prompt, resize, redraw, false)
	if err != nil || !ok {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(line), "yes"), nil
}

func (t *terminalInput) readLine(
	prompt string,
	resize <-chan os.Signal,
	redraw func(),
	recordHistory bool,
) (string, bool, error) {
	history := &t.history
	if !recordHistory {
		history = &[]string{}
	}
	editor := lineEditor{
		history:      history,
		historyIndex: len(*history),
	}
	t.renderLine(prompt, editor.buffer, editor.cursor)

	for {
		select {
		case <-resize:
			redraw()
			t.renderLine(prompt, editor.buffer, editor.cursor)
		case result, ok := <-t.keys:
			if !ok {
				return "", false, nil
			}
			if result.key == keyError {
				return "", false, result.err
			}
			if result.key == keyEOF && len(editor.buffer) == 0 {
				return "", false, nil
			}
			if result.key == keyEnter {
				line := string(editor.buffer)
				if recordHistory {
					if trimmed := strings.TrimSpace(line); trimmed != "" {
						t.history = append(t.history, trimmed)
					}
				}
				_, _ = fmt.Fprintln(t.out)
				return line, true, nil
			}
			editor.apply(result)
			t.renderLine(prompt, editor.buffer, editor.cursor)
		}
	}
}

func (t *terminalInput) renderLine(prompt string, buffer []rune, cursor int) {
	_, _ = fmt.Fprintf(t.out, "\r\x1b[2K%s%s", prompt, string(buffer))
	if remaining := runewidth.StringWidth(string(buffer[cursor:])); remaining > 0 {
		_, _ = fmt.Fprintf(t.out, "\x1b[%dD", remaining)
	}
}

func (t *terminalInput) Close() {
	_ = t.restore()
}

type lineEditor struct {
	history      *[]string
	historyIndex int
	saved        []rune
	buffer       []rune
	cursor       int
}

func (e *lineEditor) apply(result keyResult) {
	switch result.key {
	case keyRune:
		e.buffer = append(e.buffer, 0)
		copy(e.buffer[e.cursor+1:], e.buffer[e.cursor:])
		e.buffer[e.cursor] = result.value
		e.cursor++
	case keyBackspace:
		if e.cursor > 0 {
			e.buffer = append(e.buffer[:e.cursor-1], e.buffer[e.cursor:]...)
			e.cursor--
		}
	case keyDelete, keyEOF:
		if e.cursor < len(e.buffer) {
			e.buffer = append(e.buffer[:e.cursor], e.buffer[e.cursor+1:]...)
		}
	case keyLeft:
		if e.cursor > 0 {
			e.cursor--
		}
	case keyRight:
		if e.cursor < len(e.buffer) {
			e.cursor++
		}
	case keyHome:
		e.cursor = 0
	case keyEnd:
		e.cursor = len(e.buffer)
	case keyUp:
		if len(*e.history) > 0 {
			if e.historyIndex == len(*e.history) {
				e.saved = append([]rune(nil), e.buffer...)
			}
			if e.historyIndex > 0 {
				e.historyIndex--
				e.load([]rune((*e.history)[e.historyIndex]))
			}
		}
	case keyDown:
		if e.historyIndex < len(*e.history) {
			e.historyIndex++
			if e.historyIndex == len(*e.history) {
				e.load(e.saved)
			} else {
				e.load([]rune((*e.history)[e.historyIndex]))
			}
		}
	}
}

func (e *lineEditor) load(buffer []rune) {
	e.buffer = append(e.buffer[:0], buffer...)
	e.cursor = len(e.buffer)
}

func readTerminalKey(reader *bufio.Reader) keyResult {
	value, _, err := reader.ReadRune()
	if err != nil {
		return keyResult{key: keyError, err: err}
	}
	switch value {
	case '\r', '\n':
		return keyResult{key: keyEnter}
	case 0x7f, 0x08:
		return keyResult{key: keyBackspace}
	case 0x04:
		return keyResult{key: keyEOF}
	case 0x1b:
		return readTerminalEscape(reader)
	default:
		if value >= 0x20 {
			return keyResult{key: keyRune, value: value}
		}
		return keyResult{key: keyUnknown}
	}
}

func readTerminalEscape(reader *bufio.Reader) keyResult {
	kind, _, err := reader.ReadRune()
	if err != nil {
		return keyResult{key: keyError, err: err}
	}
	if kind != '[' && kind != 'O' {
		return keyResult{key: keyUnknown}
	}

	var parameters []rune
	for {
		final, _, err := reader.ReadRune()
		if err != nil {
			return keyResult{key: keyError, err: err}
		}
		if final >= '@' && final <= '~' {
			return decodeTerminalSequence(final, string(parameters))
		}
		parameters = append(parameters, final)
	}
}

func decodeTerminalSequence(final rune, parameters string) keyResult {
	switch final {
	case 'A':
		return keyResult{key: keyUp}
	case 'B':
		return keyResult{key: keyDown}
	case 'C':
		return keyResult{key: keyRight}
	case 'D':
		return keyResult{key: keyLeft}
	case 'H':
		return keyResult{key: keyHome}
	case 'F':
		return keyResult{key: keyEnd}
	case '~':
		switch parameters {
		case "1", "7":
			return keyResult{key: keyHome}
		case "3":
			return keyResult{key: keyDelete}
		case "4", "8":
			return keyResult{key: keyEnd}
		}
	}
	return keyResult{key: keyUnknown}
}

func startTerminalKeySource(reader *bufio.Reader) <-chan keyResult {
	input := make(chan keyResult, 1)
	go func() {
		defer close(input)
		for {
			result := readTerminalKey(reader)
			if result.key == keyError {
				if errors.Is(result.err, io.EOF) {
					result = keyResult{key: keyEOF}
				} else {
					result = keyResult{key: keyError, err: result.err}
				}
			}
			input <- result
			if result.key == keyEOF || result.key == keyError {
				return
			}
		}
	}()
	return input
}
