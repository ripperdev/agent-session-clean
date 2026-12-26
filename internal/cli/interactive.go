package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

func (a *app) newInteractiveCommand() *cobra.Command {
	options := &interactiveOptions{}
	command := &cobra.Command{
		Use:   "interactive",
		Short: "进入常驻交互模式",
		Long: `进入常驻交互模式，立即显示全部会话并持续接受清理、刷新和退出命令。

界面会监听终端尺寸变化并按可用宽度重绘。`,
		Args: noArgs("interactive"),
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.runInteractive(*options)
		},
	}
	options.bind(command.Flags())
	return command
}

func (a *app) runInteractive(options interactiveOptions) error {
	locations, err := resolveLocations(options.codexHome, options.agyHome)
	if err != nil {
		return statusError(1, err)
	}
	provider, err := catalog.ParseProvider(options.provider)
	if err != nil {
		return statusError(2, err)
	}
	if code := a.interactiveLoop(
		locations,
		provider,
		options.vacuum,
	); code != 0 {
		return silentExit(code)
	}
	return nil
}

func (a *app) interactiveLoop(
	locations catalog.Locations,
	agentFilter catalog.Provider,
	vacuum bool,
) int {
	reader := bufio.NewReader(a.stdin)
	input := startLineSourceFn(reader)
	resize := make(chan os.Signal, 1)
	terminalOutput := isTerminalOutputFn(a.stdout)
	stopResize := subscribeResizeFn(resize, terminalOutput)
	defer stopResize()

	for {
		cat, err := scanCatalog(locations)
		if err != nil {
			fmt.Fprintln(a.stderr, err)
			return 1
		}
		printWarnings(a.stderr, cat.Warnings)
		now := a.now()
		sessions := catalog.Filter{Provider: agentFilter}.Apply(cat.Sessions, now)
		renderOverview := func(clear bool) {
			clearTerminal(a.stdout, terminalOutput && clear)
			printInteractiveOverview(a.stdout, locations, agentFilter, sessions, now)
			printInteractivePrompt(a.stdout, agentFilter)
		}
		renderOverview(false)

		command, ok, err := readInteractiveCommandFn(
			input,
			resize,
			func() { renderOverview(true) },
		)
		if err != nil {
			fmt.Fprintf(a.stderr, "读取输入失败: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintln(a.stdout, "\n已退出。")
			return 0
		}
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}
		if nextFilter, handled := applyInteractiveAgentCommand(
			command,
			agentFilter,
			a.stdout,
		); handled {
			agentFilter = nextFilter
			continue
		}

		switch strings.ToLower(command) {
		case "q", "quit", "exit":
			fmt.Fprintln(a.stdout, "已退出。")
			return 0
		case "h", "help", "?":
			printInteractiveCommands(a.stdout, sessions, agentFilter)
			continue
		case "r", "refresh":
			continue
		}

		var selected []catalog.Session
		if strings.EqualFold(command, "a") || strings.EqualFold(command, "all") {
			selected = interactiveSafeSessions(sessions)
			if len(selected) == 0 {
				fmt.Fprintln(a.stdout, "没有可清理的非活动、非置顶会话。")
				continue
			}
		} else {
			indexes, parseErr := parseSelection(command, len(sessions))
			if parseErr != nil {
				fmt.Fprintf(a.stdout, "输入无效: %v\n", parseErr)
				continue
			}
			selected = make([]catalog.Session, 0, len(indexes))
			for _, index := range indexes {
				selected = append(selected, sessions[index])
			}
			if protected := interactiveProtectedReason(selected); protected != "" {
				fmt.Fprintln(a.stdout, protected)
				continue
			}
		}

		renderConfirmation := func(clear bool) {
			clearTerminal(a.stdout, terminalOutput && clear)
			printSelectedSessions(a.stdout, selected)
			printConfirmationPrompt(a.stdout, len(selected))
		}
		renderConfirmation(false)
		confirmed, err := waitForConfirmationFn(input, resize, func() {
			renderConfirmation(true)
		})
		if err != nil {
			fmt.Fprintf(a.stderr, "读取确认失败: %v\n", err)
			return 1
		}
		if !confirmed {
			fmt.Fprintln(a.stdout, "已取消，未修改任何文件。")
			continue
		}

		fmt.Fprintln(a.stdout)
		result, cleanErr := cleanSessions(
			locations,
			selected,
			cleaner.Options{Vacuum: vacuum},
			a.stdout,
		)
		printCleanResult(a.stdout, result, vacuum)
		printWarnings(a.stderr, result.Warnings)
		if cleanErr != nil {
			fmt.Fprintf(a.stderr, "清理未完整完成: %v\n", cleanErr)
		} else {
			fmt.Fprintf(a.stdout, "\n已清理 %d 个会话，列表即将刷新。\n", result.Sessions)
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

func printInteractiveOverview(
	w io.Writer,
	locations catalog.Locations,
	agentFilter catalog.Provider,
	sessions []catalog.Session,
	now time.Time,
) {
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
		"\n%s\nAgent 筛选: %s\n共 %d 个会话（Codex %d，Agy %d），可清理 %d 个，活动 %d 个，置顶 %d 个，合计 %s。\n\n",
		formatLocations(locations),
		formatAgentFilter(agentFilter),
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

func printInteractivePrompt(stdout io.Writer, agentFilter catalog.Provider) {
	fmt.Fprintf(
		stdout,
		"\n[%s] 序号(1,3-5) | agent 筛选 | a 可清理 | r 刷新 | h 帮助 | q 退出 > ",
		formatAgentFilter(agentFilter),
	)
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
			active = append(active, session.ShortID())
		} else if session.Pinned {
			pinned = append(pinned, session.ShortID())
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
			session.ShortID(),
			catalog.FormatSize(session.Size),
			session.DisplayTitle(),
		)
	}
}

func printInteractiveCommands(
	w io.Writer,
	sessions []catalog.Session,
	agentFilter catalog.Provider,
) {
	cleanable := len(interactiveSafeSessions(sessions))
	fmt.Fprintf(w, `
交互命令:
  agent NAME  按 Agent 筛选：all、codex 或 agy
  1,3-5       选择一个或多个会话序号后确认清理
  all / a     选择全部 %d 个非活动、非置顶会话
  r           重新扫描会话目录
  h           显示本帮助
  q           退出

当前 Agent 筛选: %s
活动会话和置顶会话不会通过交互命令被清理。
`, cleanable, formatAgentFilter(agentFilter))
}

func applyInteractiveAgentCommand(
	command string,
	current catalog.Provider,
	stdout io.Writer,
) (catalog.Provider, bool) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(command)))
	if len(fields) == 0 || fields[0] != "agent" {
		return current, false
	}
	if len(fields) != 2 {
		fmt.Fprintf(
			stdout,
			"当前 Agent 筛选: %s\n用法: agent all | codex | agy\n",
			formatAgentFilter(current),
		)
		return current, true
	}

	next, err := catalog.ParseProvider(fields[1])
	if err != nil {
		fmt.Fprintf(stdout, "输入无效: %v\n", err)
		return current, true
	}
	fmt.Fprintf(stdout, "已切换 Agent 筛选: %s。\n", formatAgentFilter(next))
	return next, true
}

func formatAgentFilter(provider catalog.Provider) string {
	if provider == "" {
		return "all"
	}
	return string(provider)
}
