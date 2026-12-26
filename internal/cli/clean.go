package cli

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

type cleanOptions struct {
	filterOptions
	keep          int
	includePinned bool
	dryRun        bool
	yes           bool
	vacuum        bool
}

func (a *app) newCleanCommand() *cobra.Command {
	options := &cleanOptions{}
	command := &cobra.Command{
		Use:   "clean",
		Short: "永久清理选中的会话",
		Long: `永久清理选中的 Codex 与 Agy 会话及其本地索引。

可用 --agent codex、--agent agy 或 --agent all 按 Agent 筛选。
不提供筛选条件时，会列出可清理会话并接受 1,3-5 或 all 这样的选择。
活动中的 Codex 或 Agy 会话始终受保护，不会被清理。`,
		Args: noArgs("clean"),
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.runClean(*options)
		},
	}
	options.filterOptions.bind(command.Flags())
	command.Flags().IntVar(&options.keep, "keep", 0, "在匹配结果中保护最新的 N 个会话")
	command.Flags().BoolVar(&options.includePinned, "include-pinned", false, "允许清理已置顶会话")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "只预览，不修改任何文件")
	command.Flags().BoolVar(&options.yes, "yes", false, "跳过最终确认，必须同时提供筛选条件")
	command.Flags().BoolVar(&options.vacuum, "vacuum", false, "清理后压缩已修改的 SQLite 数据库以回收空间")
	return command
}

func (a *app) runClean(options cleanOptions) error {
	if options.keep < 0 {
		return statusError(2, fmt.Errorf("--keep 不能为负数"))
	}
	if options.yes && !options.dryRun && !options.selectorUsed() {
		return statusError(2, fmt.Errorf(
			"--yes 不能在没有筛选条件时使用；请先指定 --older-than、--larger-than、--id、--cwd 或 --match",
		))
	}

	filter, err := options.build()
	if err != nil {
		return statusError(2, err)
	}
	locations, err := resolveLocations(options.codexHome, options.agyHome)
	if err != nil {
		return statusError(1, err)
	}
	cat, err := scanCatalog(locations)
	if err != nil {
		return statusError(1, err)
	}
	printWarnings(a.stderr, cat.Warnings)

	now := a.now()
	if err := validateRequestedIDs(cat.Sessions, filter.IDs); err != nil {
		return statusError(1, err)
	}
	if err := validateExplicitIDProtection(cat.Sessions, filter.IDs, options.includePinned); err != nil {
		return statusError(1, err)
	}
	matched := filter.Apply(cat.Sessions, now)
	candidates, skippedActive, skippedPinned := protectSessions(matched, options.includePinned)
	if options.keep > 0 && len(filter.IDs) == 0 && len(candidates) > options.keep {
		candidates = candidates[options.keep:]
	}

	printProtectionSummary(a.stderr, skippedActive, skippedPinned)
	reader := bufio.NewReader(a.stdin)
	selected := candidates
	selectorUsed := options.selectorUsed()

	if !selectorUsed {
		if !options.dryRun && !isTerminalInput(a.stdin) {
			return statusError(2, fmt.Errorf(
				"没有筛选条件且标准输入不是终端；请指定筛选选项，或先使用 --dry-run",
			))
		}
		if len(candidates) == 0 {
			fmt.Fprintln(a.stdout, "没有可清理的会话。")
			return nil
		}
		printCandidateTable(a.stdout, locations, candidates, now)
		if options.dryRun {
			printDryRunSummary(a.stdout, candidates)
			return nil
		}
		chosen, cancelled, err := readSelection(reader, a.stdout, len(candidates))
		if err != nil {
			return statusError(2, err)
		}
		if cancelled || len(chosen) == 0 {
			fmt.Fprintln(a.stdout, "已取消，未修改任何文件。")
			return nil
		}
		selected = make([]catalog.Session, 0, len(chosen))
		for _, index := range chosen {
			selected = append(selected, candidates[index])
		}
		if !options.yes && !confirmClean(reader, a.stdout, len(selected)) {
			fmt.Fprintln(a.stdout, "已取消，未修改任何文件。")
			return nil
		}
	} else {
		if len(candidates) == 0 {
			fmt.Fprintln(a.stdout, "没有符合条件的会话。")
			return nil
		}
		printCandidateTable(a.stdout, locations, candidates, now)
		if options.dryRun {
			printDryRunSummary(a.stdout, candidates)
			return nil
		}
		if !options.yes {
			if !isTerminalInput(a.stdin) {
				return statusError(2, fmt.Errorf("当前不是交互终端，实际清理需要添加 --yes"))
			}
			if !confirmClean(reader, a.stdout, len(selected)) {
				fmt.Fprintln(a.stdout, "已取消，未修改任何文件。")
				return nil
			}
		}
	}

	fmt.Fprintln(a.stdout)
	result, cleanErr := cleanSessions(
		locations,
		selected,
		cleaner.Options{Vacuum: options.vacuum},
		a.stdout,
	)
	printCleanResult(a.stdout, result, options.vacuum)
	printWarnings(a.stderr, result.Warnings)
	if cleanErr != nil {
		return statusError(1, fmt.Errorf("清理未完整完成: %w", cleanErr))
	}
	return nil
}

func validateRequestedIDs(sessions []catalog.Session, requested map[string]struct{}) error {
	if len(requested) == 0 {
		return nil
	}
	found := make(map[string]struct{}, len(sessions))
	for _, session := range sessions {
		found[session.ID] = struct{}{}
	}
	var missing []string
	for id := range requested {
		if _, ok := found[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("未找到会话 ID: %s", strings.Join(missing, ", "))
}

func protectSessions(
	sessions []catalog.Session,
	includePinned bool,
) ([]catalog.Session, int, int) {
	candidates := make([]catalog.Session, 0, len(sessions))
	skippedActive := 0
	skippedPinned := 0
	for _, session := range sessions {
		if session.Active {
			skippedActive++
			continue
		}
		if session.Pinned && !includePinned {
			skippedPinned++
			continue
		}
		candidates = append(candidates, session)
	}
	return candidates, skippedActive, skippedPinned
}

func validateExplicitIDProtection(
	sessions []catalog.Session,
	requested map[string]struct{},
	includePinned bool,
) error {
	if len(requested) == 0 {
		return nil
	}
	byID := make(map[string]catalog.Session, len(sessions))
	for _, session := range sessions {
		byID[session.ID] = session
	}
	var problems []string
	hasPinned := false
	for id := range requested {
		session, ok := byID[id]
		if !ok {
			continue
		}
		if session.Active {
			problems = append(problems, id+" 正在使用中")
			continue
		}
		if session.Pinned && !includePinned {
			problems = append(problems, id+" 已置顶")
			hasPinned = true
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	hint := ""
	if hasPinned {
		hint = "；置顶会话需要显式添加 --include-pinned"
	}
	return fmt.Errorf("不能清理指定会话: %s%s", strings.Join(problems, "; "), hint)
}

func printCandidateTable(
	w io.Writer,
	locations catalog.Locations,
	sessions []catalog.Session,
	now time.Time,
) {
	fmt.Fprintf(
		w,
		"%s\n待处理 %d 个会话，会话数据合计 %s。\n\n",
		formatLocations(locations),
		len(sessions),
		catalog.FormatSize(sessionBytes(sessions)),
	)
	catalog.WriteTable(w, sessions, now)
}

func printDryRunSummary(w io.Writer, sessions []catalog.Session) {
	fmt.Fprintf(
		w,
		"\n[DRY-RUN] 将清理 %d 个会话，会话数据 %s；未修改任何文件。\n",
		len(sessions),
		catalog.FormatSize(sessionBytes(sessions)),
	)
}
