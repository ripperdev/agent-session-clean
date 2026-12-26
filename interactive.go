package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
	"golang.org/x/term"
)

func runInteractive(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("interactive", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	codexHome := fs.String("codex-home", "", "Codex 数据目录")
	homeAlias := fs.String("home", "", "兼容旧版参数，等同于 --codex-home")
	agyHome := fs.String("agy-home", "", "Agy 数据目录")
	providerRaw := fs.String("provider", "all", "会话来源：all、codex 或 agy")
	vacuum := fs.Bool("vacuum", false, "每次清理后压缩已修改的 SQLite 数据库")
	fs.Usage = func() { printInteractiveHelp(io.Discard) }

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printInteractiveHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "参数错误: %v\n\n", err)
		printInteractiveHelp(stderr)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "interactive 不接受位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	if *codexHome == "" {
		*codexHome = *homeAlias
	}
	locations, err := catalog.ResolveLocations(*codexHome, *agyHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	provider, err := catalog.ParseProvider(*providerRaw)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return interactiveLoop(locations, provider, *vacuum, stdin, stdout, stderr)
}

func interactiveLoop(
	locations catalog.Locations,
	provider catalog.Provider,
	vacuum bool,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	reader := bufio.NewReader(stdin)
	input := startLineSource(reader)
	resize := make(chan os.Signal, 1)
	terminalOutput := isTerminalOutput(stdout)
	stopResize := subscribeResize(resize, terminalOutput)
	defer stopResize()

	for {
		cat, err := catalog.Scan(locations)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		printWarnings(stderr, cat.Warnings)
		now := time.Now()
		sessions := catalog.Filter{Provider: provider}.Apply(cat.Sessions, now)
		renderOverview := func(clear bool) {
			clearTerminal(stdout, terminalOutput && clear)
			printInteractiveOverview(stdout, locations, sessions, now)
			printInteractivePrompt(stdout)
		}
		renderOverview(false)

		command, ok, err := readInteractiveCommand(
			input,
			resize,
			func() { renderOverview(true) },
		)
		if err != nil {
			fmt.Fprintf(stderr, "读取输入失败: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintln(stdout, "\n已退出。")
			return 0
		}
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}

		switch strings.ToLower(command) {
		case "q", "quit", "exit":
			fmt.Fprintln(stdout, "已退出。")
			return 0
		case "h", "help", "?":
			printInteractiveCommands(stdout, sessions)
			continue
		case "r", "refresh":
			continue
		}

		var selected []catalog.Session
		if strings.EqualFold(command, "a") || strings.EqualFold(command, "all") {
			selected = interactiveSafeSessions(sessions)
			if len(selected) == 0 {
				fmt.Fprintln(stdout, "没有可清理的非活动、非置顶会话。")
				continue
			}
		} else {
			indexes, parseErr := parseSelection(command, len(sessions))
			if parseErr != nil {
				fmt.Fprintf(stdout, "输入无效: %v\n", parseErr)
				continue
			}
			selected = make([]catalog.Session, 0, len(indexes))
			for _, index := range indexes {
				selected = append(selected, sessions[index])
			}
			if protected := interactiveProtectedReason(selected); protected != "" {
				fmt.Fprintln(stdout, protected)
				continue
			}
		}

		renderConfirmation := func(clear bool) {
			clearTerminal(stdout, terminalOutput && clear)
			printSelectedSessions(stdout, selected)
			printConfirmationPrompt(stdout, len(selected))
		}
		renderConfirmation(false)
		confirmed, err := waitForConfirmation(input, resize, func() {
			renderConfirmation(true)
		})
		if err != nil {
			fmt.Fprintf(stderr, "读取确认失败: %v\n", err)
			return 1
		}
		if !confirmed {
			fmt.Fprintln(stdout, "已取消，未修改任何文件。")
			continue
		}

		fmt.Fprintln(stdout)
		result, cleanErr := cleaner.Clean(
			locations,
			selected,
			cleaner.Options{Vacuum: vacuum},
			stdout,
		)
		printCleanResult(stdout, result, vacuum)
		printWarnings(stderr, result.Warnings)
		if cleanErr != nil {
			fmt.Fprintf(stderr, "清理未完整完成: %v\n", cleanErr)
		} else {
			fmt.Fprintf(stdout, "\n已清理 %d 个会话，列表即将刷新。\n", result.Sessions)
		}
	}
}

type inputResult struct {
	line string
	err  error
	eof  bool
}

func startLineSource(reader *bufio.Reader) <-chan inputResult {
	input := make(chan inputResult, 1)
	go func() {
		defer close(input)
		for {
			line, err := reader.ReadString('\n')
			if line != "" {
				input <- inputResult{line: line}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					input <- inputResult{eof: true}
				} else {
					input <- inputResult{err: err}
				}
				return
			}
		}
	}()
	return input
}

func readInteractiveCommand(
	input <-chan inputResult,
	resize <-chan os.Signal,
	redraw func(),
) (string, bool, error) {
	for {
		select {
		case <-resize:
			redraw()
		case result, ok := <-input:
			if !ok {
				return "", false, nil
			}
			if result.err != nil {
				return "", false, result.err
			}
			if result.eof {
				return "", false, nil
			}
			return strings.TrimSpace(result.line), true, nil
		}
	}
}

func waitForConfirmation(
	input <-chan inputResult,
	resize <-chan os.Signal,
	redraw func(),
) (bool, error) {
	for {
		select {
		case <-resize:
			redraw()
		case result, ok := <-input:
			if !ok || result.eof {
				return false, nil
			}
			if result.err != nil {
				return false, result.err
			}
			return strings.EqualFold(strings.TrimSpace(result.line), "yes"), nil
		}
	}
}

func printInteractiveOverview(w io.Writer, locations catalog.Locations, sessions []catalog.Session, now time.Time) {
	active := 0
	pinned := 0
	cleanable := 0
	byProvider := make(map[catalog.Provider]int)
	for _, session := range sessions {
		byProvider[session.Provider]++
		if session.Active {
			active++
		}
		if session.Pinned {
			pinned++
		}
		if !session.Active && !session.Pinned {
			cleanable++
		}
	}

	fmt.Fprintf(
		w,
		"\n%s\n共 %d 个会话（Codex %d，Agy %d），可清理 %d 个，活动 %d 个，置顶 %d 个，合计 %s。\n\n",
		formatLocations(locations),
		len(sessions),
		byProvider[catalog.ProviderCodex],
		byProvider[catalog.ProviderAgy],
		cleanable,
		active,
		pinned,
		catalog.FormatSize(sessionBytes(sessions)),
	)
	if len(sessions) == 0 {
		fmt.Fprintln(w, "当前没有本地 Codex 或 Agy 会话。")
		return
	}
	catalog.WriteTable(w, sessions, now)
}

func printInteractivePrompt(stdout io.Writer) {
	fmt.Fprint(stdout, "\n序号(1,3-5) | a 可清理 | r 刷新 | h 帮助 | q 退出 > ")
}

func printConfirmationPrompt(stdout io.Writer, count int) {
	fmt.Fprintf(stdout, "\n确认永久删除以上 %d 个会话？输入 yes 继续，其他任意输入取消: ", count)
}

func isTerminalOutput(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func clearTerminal(w io.Writer, enabled bool) {
	if enabled {
		fmt.Fprint(w, "\x1b[2J\x1b[H")
	}
}

func interactiveSafeSessions(sessions []catalog.Session) []catalog.Session {
	selected := make([]catalog.Session, 0, len(sessions))
	for _, session := range sessions {
		if session.Active || session.Pinned {
			continue
		}
		selected = append(selected, session)
	}
	return selected
}

func interactiveProtectedReason(sessions []catalog.Session) string {
	active := make([]string, 0)
	pinned := make([]string, 0)
	for _, session := range sessions {
		if session.Active {
			active = append(active, session.ID)
		} else if session.Pinned {
			pinned = append(pinned, session.ID)
		}
	}
	if len(active) > 0 {
		return "不能清理活动会话: " + strings.Join(active, ", ")
	}
	if len(pinned) > 0 {
		return "置顶会话受保护，请退出交互模式后使用 agent-session-clean clean --include-pinned: " +
			strings.Join(pinned, ", ")
	}
	return ""
}

func printSelectedSessions(w io.Writer, sessions []catalog.Session) {
	fmt.Fprintf(w, "\n已选择 %d 个会话:\n", len(sessions))
	for _, session := range sessions {
		fmt.Fprintf(
			w,
			"  [%s] %s  %s  %s\n",
			session.Provider.Label(),
			session.ID,
			catalog.FormatSize(session.Size),
			session.DisplayTitle(),
		)
	}
}

func printInteractiveCommands(w io.Writer, sessions []catalog.Session) {
	cleanable := len(interactiveSafeSessions(sessions))
	fmt.Fprintf(w, `
交互命令:
  1,3-5    选择一个或多个会话序号后确认清理
  all / a  选择全部 %d 个非活动、非置顶会话
  r        重新扫描会话目录
  h        显示本帮助
  q        退出

活动会话和置顶会话不会通过交互命令被清理。
`, cleanable)
}

func printInteractiveHelp(w io.Writer) {
	fmt.Fprintln(w, `用法:
  agent-session-clean
  agent-session-clean interactive [选项]

进入后立即显示全部会话，并持续接受清理、刷新和退出命令。

选项:
  --codex-home DIR  Codex 数据目录
  --agy-home DIR    Agy 数据目录
  --provider NAME   会话来源：all、codex 或 agy
  --vacuum          每次清理后压缩已修改的 SQLite 数据库
  -h, --help        显示帮助`)
}
