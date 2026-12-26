package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

func TestRunInteractiveSetupErrors(t *testing.T) {
	t.Run("resolve error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return catalog.Locations{}, errors.New("resolve failed")
		})
		var stdout, stderr bytes.Buffer
		application := &app{
			stdin:  strings.NewReader(""),
			stdout: &stdout,
			stderr: &stderr,
		}
		err := application.runInteractive(interactiveOptions{})
		requireExitCode(t, err, 1)
		if err == nil || !strings.Contains(err.Error(), "resolve failed") {
			t.Fatalf("runInteractive error = %v", err)
		}
	})

	t.Run("provider error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}, nil
		})
		var stdout, stderr bytes.Buffer
		application := &app{
			stdin:  strings.NewReader(""),
			stdout: &stdout,
			stderr: &stderr,
		}
		err := application.runInteractive(interactiveOptions{provider: "invalid"})
		requireExitCode(t, err, 2)
		if err == nil || !strings.Contains(err.Error(), "无效来源") {
			t.Fatalf("runInteractive error = %v", err)
		}
	})

	t.Run("loop error", func(t *testing.T) {
		replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
			return catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}, nil
		})
		replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
			return catalog.Catalog{}, errors.New("scan failed")
		})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"interactive"}, strings.NewReader(""), &stdout, &stderr); code != 1 {
			t.Fatalf("interactive exit code = %d, stderr = %s", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "scan failed") {
			t.Fatalf("stderr = %s", stderr.String())
		}
	})
}

func TestInteractiveLoopCoverage(t *testing.T) {
	replaceCLIDependency(t, &resolveLocations, func(string, string) (catalog.Locations, error) {
		return catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}, nil
	})
	replaceCLIDependency(t, &isTerminalOutputFn, func(io.Writer) bool { return true })
	replaceCLIDependency(t, &subscribeResizeFn, func(chan<- os.Signal, bool) func() {
		return func() {}
	})

	sessions := []catalog.Session{
		{Provider: catalog.ProviderCodex, ID: "active", Active: true, Size: 10},
		{Provider: catalog.ProviderCodex, ID: "pinned", Pinned: true, Size: 20},
		{Provider: catalog.ProviderCodex, ID: "safe", Title: "Safe", Size: 30},
	}
	scanCount := 0
	replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
		scanCount++
		if scanCount >= 12 {
			return catalog.Catalog{
				Sessions: []catalog.Session{sessions[0], sessions[1]},
				Warnings: []string{"loop warning"},
			}, nil
		}
		return catalog.Catalog{Sessions: sessions}, nil
	})

	commands := []struct {
		command string
		ok      bool
		err     error
	}{
		{command: "", ok: true},
		{command: "h", ok: true},
		{command: "r", ok: true},
		{command: "agent", ok: true},
		{command: "agent invalid", ok: true},
		{command: "agent all", ok: true},
		{command: "bad", ok: true},
		{command: "1", ok: true},
		{command: "2", ok: true},
		{command: "3", ok: true},
		{command: "all", ok: true},
		{command: "a", ok: true},
		{command: "q", ok: true},
	}
	readIndex := 0
	replaceCLIDependency(t, &readInteractiveCommandFn, func(
		_ <-chan inputResult,
		_ <-chan os.Signal,
		redraw func(),
	) (string, bool, error) {
		command := commands[readIndex]
		readIndex++
		if readIndex == 1 {
			redraw()
		}
		return command.command, command.ok, command.err
	})

	confirmationIndex := 0
	replaceCLIDependency(t, &waitForConfirmationFn, func(
		_ <-chan inputResult,
		_ <-chan os.Signal,
		redraw func(),
	) (bool, error) {
		redraw()
		confirmed := confirmationIndex == 1
		confirmationIndex++
		return confirmed, nil
	})
	replaceCLIDependency(t, &cleanSessions, func(
		catalog.Locations,
		[]catalog.Session,
		cleaner.Options,
		io.Writer,
	) (cleaner.Result, error) {
		return cleaner.Result{Sessions: 1, Warnings: []string{"clean warning"}}, errors.New("clean failed")
	})

	var stdout, stderr bytes.Buffer
	code := run([]string{"interactive"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("interactive exit code = %d, stderr = %s", code, stderr.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"\x1b[2J",
		"交互命令:",
		"已切换 Agent 筛选",
		"不能清理活动会话",
		"置顶会话受保护",
		"已取消，未修改任何文件",
		"清理未完整完成",
		"没有可清理",
		"已退出",
	} {
		if !strings.Contains(output+stderr.String(), want) {
			t.Fatalf("interactive output missing %q:\nstdout:\n%s\nstderr:\n%s", want, output, stderr.String())
		}
	}
	if scanCount < 12 || confirmationIndex != 2 {
		t.Fatalf("scan count = %d, confirmation count = %d", scanCount, confirmationIndex)
	}
}

func TestInteractiveLoopInputErrors(t *testing.T) {
	locations := catalog.Locations{CodexHome: "/codex", AgyHome: "/agy"}
	sessions := []catalog.Session{{Provider: catalog.ProviderCodex, ID: "safe", Title: "Safe"}}

	tests := []struct {
		name          string
		readResult    func() (string, bool, error)
		confirmation  func() (bool, error)
		wantCode      int
		wantText      string
		cleanSessions func(io.Writer) (cleaner.Result, error)
	}{
		{
			name: "command error",
			readResult: func() (string, bool, error) {
				return "", false, errors.New("read command failed")
			},
			wantCode: 1,
			wantText: "读取输入失败",
		},
		{
			name: "end of input",
			readResult: func() (string, bool, error) {
				return "", false, nil
			},
			wantCode: 0,
			wantText: "已退出",
		},
		{
			name: "confirmation error",
			readResult: func() (string, bool, error) {
				return "1", true, nil
			},
			confirmation: func() (bool, error) {
				return false, errors.New("confirmation failed")
			},
			wantCode: 1,
			wantText: "读取确认失败",
		},
		{
			name: "clean success",
			readResult: func() (string, bool, error) {
				return "q", true, nil
			},
			wantCode: 0,
			wantText: "已退出",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
				return catalog.Catalog{Sessions: sessions}, nil
			})
			replaceCLIDependency(t, &isTerminalOutputFn, func(io.Writer) bool { return false })
			replaceCLIDependency(t, &subscribeResizeFn, func(chan<- os.Signal, bool) func() {
				return func() {}
			})
			replaceCLIDependency(t, &readInteractiveCommandFn, func(
				<-chan inputResult,
				<-chan os.Signal,
				func(),
			) (string, bool, error) {
				return test.readResult()
			})
			if test.confirmation != nil {
				replaceCLIDependency(t, &waitForConfirmationFn, func(
					<-chan inputResult,
					<-chan os.Signal,
					func(),
				) (bool, error) {
					return test.confirmation()
				})
			}
			if test.cleanSessions != nil {
				replaceCLIDependency(t, &cleanSessions, func(
					catalog.Locations,
					[]catalog.Session,
					cleaner.Options,
					io.Writer,
				) (cleaner.Result, error) {
					return test.cleanSessions(nil)
				})
			}

			var stdout, stderr bytes.Buffer
			application := &app{
				stdin:  strings.NewReader(""),
				stdout: &stdout,
				stderr: &stderr,
				now:    time.Now,
			}
			code := application.interactiveLoop(locations, "", false)
			if code != test.wantCode {
				t.Fatalf("code = %d, want %d, stdout = %s, stderr = %s", code, test.wantCode, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String()+stderr.String(), test.wantText) {
				t.Fatalf("output missing %q:\nstdout:\n%s\nstderr:\n%s", test.wantText, stdout.String(), stderr.String())
			}
		})
	}
}

func TestInteractiveCleanSuccess(t *testing.T) {
	replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
		return catalog.Catalog{Sessions: []catalog.Session{{
			Provider: catalog.ProviderCodex,
			ID:       "safe",
			Title:    "Safe",
		}}}, nil
	})
	replaceCLIDependency(t, &isTerminalOutputFn, func(io.Writer) bool { return false })
	replaceCLIDependency(t, &subscribeResizeFn, func(chan<- os.Signal, bool) func() {
		return func() {}
	})
	readIndex := 0
	replaceCLIDependency(t, &readInteractiveCommandFn, func(
		<-chan inputResult,
		<-chan os.Signal,
		func(),
	) (string, bool, error) {
		readIndex++
		if readIndex == 1 {
			return "1", true, nil
		}
		return "q", true, nil
	})
	replaceCLIDependency(t, &waitForConfirmationFn, func(
		_ <-chan inputResult,
		_ <-chan os.Signal,
		redraw func(),
	) (bool, error) {
		redraw()
		return true, nil
	})
	replaceCLIDependency(t, &cleanSessions, func(
		catalog.Locations,
		[]catalog.Session,
		cleaner.Options,
		io.Writer,
	) (cleaner.Result, error) {
		return cleaner.Result{Sessions: 1}, nil
	})

	var stdout, stderr bytes.Buffer
	application := &app{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
		now:    time.Now,
	}
	if code := application.interactiveLoop(catalog.Locations{}, "", true); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "已清理 1 个会话") {
		t.Fatalf("stdout missing success message:\n%s", stdout.String())
	}
}

func TestInteractiveLoopInitialScanError(t *testing.T) {
	replaceCLIDependency(t, &scanCatalog, func(catalog.Locations) (catalog.Catalog, error) {
		return catalog.Catalog{}, errors.New("initial scan failed")
	})
	replaceCLIDependency(t, &subscribeResizeFn, func(chan<- os.Signal, bool) func() {
		return func() {}
	})
	var stdout, stderr bytes.Buffer
	application := &app{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
	}
	if code := application.interactiveLoop(catalog.Locations{}, "", false); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "initial scan failed") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func requireExitCode(t *testing.T, err error, want int) {
	t.Helper()
	var exited *exitError
	if !errors.As(err, &exited) {
		t.Fatalf("error %v is not exitError", err)
	}
	if exited.code != want {
		t.Fatalf("exit code = %d, want %d", exited.code, want)
	}
}
