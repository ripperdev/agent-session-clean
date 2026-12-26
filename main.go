package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

var version = "0.2.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return runInteractive(nil, stdin, stdout, stderr)
	}
	switch args[0] {
	case "-h", "--help", "help":
		printRootHelp(stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "agent-session-clean %s\n", version)
		return 0
	}
	if strings.HasPrefix(args[0], "-") {
		return runInteractive(args, stdin, stdout, stderr)
	}
	switch args[0] {
	case "list":
		return runList(args[1:], stdout, stderr)
	case "clean":
		return runClean(args[1:], stdin, stdout, stderr)
	case "interactive":
		return runInteractive(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "未知命令 %q\n\n", args[0])
		printRootHelp(stderr)
		return 2
	}
}

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(raw string) error {
	for _, value := range strings.Split(raw, ",") {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		*s = append(*s, value)
	}
	return nil
}

type filterFlags struct {
	codexHome  string
	agyHome    string
	provider   string
	olderThan  string
	largerThan string
	ids        stringList
	cwd        string
	match      string
}

func (f *filterFlags) add(fs *flag.FlagSet) {
	fs.StringVar(&f.codexHome, "codex-home", "", "Codex 数据目录，默认使用 $CODEX_HOME 或 ~/.codex")
	fs.StringVar(&f.codexHome, "home", "", "兼容旧版参数，等同于 --codex-home")
	fs.StringVar(&f.agyHome, "agy-home", "", "Agy 数据目录，默认使用 AGY_HOME 或 ~/.gemini/antigravity-cli")
	fs.StringVar(&f.provider, "provider", "all", "会话来源：all、codex 或 agy")
	fs.StringVar(&f.olderThan, "older-than", "", "仅选择最后活动时间早于该时长的会话，例如 30d、12h")
	fs.StringVar(&f.largerThan, "larger-than", "", "仅选择会话数据大于该大小的项，例如 100MB、10MiB")
	fs.Var(&f.ids, "id", "按会话 ID 精确选择，可重复或使用逗号分隔")
	fs.StringVar(&f.cwd, "cwd", "", "按会话工作目录精确匹配")
	fs.StringVar(&f.match, "match", "", "在来源、ID、标题、名称和工作目录中做不区分大小写匹配")
}

func (f *filterFlags) build() (catalog.Filter, error) {
	provider, err := catalog.ParseProvider(f.provider)
	if err != nil {
		return catalog.Filter{}, err
	}
	olderThan, err := catalog.ParseAge(f.olderThan)
	if err != nil {
		return catalog.Filter{}, err
	}
	largerThan, err := catalog.ParseSize(f.largerThan)
	if err != nil {
		return catalog.Filter{}, err
	}
	idSet := make(map[string]struct{}, len(f.ids))
	for _, id := range f.ids {
		idSet[id] = struct{}{}
	}
	return catalog.Filter{
		Provider:   provider,
		OlderThan:  olderThan,
		LargerThan: largerThan,
		IDs:        idSet,
		CWD:        f.cwd,
		Match:      f.match,
	}, nil
}

func (f *filterFlags) selectorUsed() bool {
	provider, _ := catalog.ParseProvider(f.provider)
	return provider != "" ||
		strings.TrimSpace(f.olderThan) != "" ||
		strings.TrimSpace(f.largerThan) != "" ||
		len(f.ids) > 0 ||
		strings.TrimSpace(f.cwd) != "" ||
		strings.TrimSpace(f.match) != ""
}

func runList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var flags filterFlags
	flags.add(fs)
	jsonOutput := fs.Bool("json", false, "以 JSON 输出")
	limit := fs.Int("limit", 0, "最多显示 N 个会话，0 表示不限制")
	fs.Usage = func() { printListHelp(io.Discard) }

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printListHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "参数错误: %v\n\n", err)
		printListHelp(stderr)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "list 不接受位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if *limit < 0 {
		fmt.Fprintln(stderr, "--limit 不能为负数")
		return 2
	}

	filter, err := flags.build()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	locations, err := catalog.ResolveLocations(flags.codexHome, flags.agyHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cat, err := catalog.Scan(locations)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	printWarnings(stderr, cat.Warnings)

	now := time.Now()
	matched := filter.Apply(cat.Sessions, now)
	totalBytes := sessionBytes(matched)
	shown := matched
	if *limit > 0 && len(shown) > *limit {
		shown = shown[:*limit]
	}

	if *jsonOutput {
		output := struct {
			Locations    catalog.Locations `json:"locations"`
			Generated    time.Time         `json:"generated_at"`
			Provider     string            `json:"provider"`
			Total        int               `json:"total"`
			Matched      int               `json:"matched"`
			Shown        int               `json:"shown"`
			MatchedBytes int64             `json:"matched_size_bytes"`
			Sessions     []catalog.Session `json:"sessions"`
			Warnings     []string          `json:"warnings,omitempty"`
		}{
			Locations:    locations,
			Generated:    now,
			Provider:     flags.provider,
			Total:        len(cat.Sessions),
			Matched:      len(matched),
			Shown:        len(shown),
			MatchedBytes: totalBytes,
			Sessions:     shown,
			Warnings:     cat.Warnings,
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(output); err != nil {
			fmt.Fprintf(stderr, "输出 JSON 失败: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(
		stdout,
		"%s\n共 %d 个会话，匹配 %d 个，显示 %d 个，合计 %s。\n\n",
		formatLocations(locations),
		len(cat.Sessions),
		len(matched),
		len(shown),
		catalog.FormatSize(totalBytes),
	)
	if len(shown) == 0 {
		fmt.Fprintln(stdout, "没有符合条件的会话。")
		return 0
	}
	catalog.WriteTable(stdout, shown, now)
	return 0
}

func runClean(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var flags filterFlags
	flags.add(fs)
	keep := fs.Int("keep", 0, "在匹配结果中保护最新的 N 个会话")
	includePinned := fs.Bool("include-pinned", false, "允许清理已置顶会话")
	dryRun := fs.Bool("dry-run", false, "只预览，不修改任何文件")
	yes := fs.Bool("yes", false, "跳过最终确认，必须同时提供筛选条件")
	vacuum := fs.Bool("vacuum", false, "清理后压缩已修改的 SQLite 数据库以回收空间")
	fs.Usage = func() { printCleanHelp(io.Discard) }

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printCleanHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "参数错误: %v\n\n", err)
		printCleanHelp(stderr)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "clean 不接受位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if *keep < 0 {
		fmt.Fprintln(stderr, "--keep 不能为负数")
		return 2
	}
	if *yes && !*dryRun && !flags.selectorUsed() {
		fmt.Fprintln(stderr, "--yes 不能在没有筛选条件时使用；请先指定 --older-than、--larger-than、--id、--cwd 或 --match")
		return 2
	}

	filter, err := flags.build()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	locations, err := catalog.ResolveLocations(flags.codexHome, flags.agyHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cat, err := catalog.Scan(locations)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	printWarnings(stderr, cat.Warnings)

	now := time.Now()
	if err := validateRequestedIDs(cat.Sessions, filter.IDs); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := validateExplicitIDProtection(cat.Sessions, filter.IDs, *includePinned); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	matched := filter.Apply(cat.Sessions, now)
	candidates, skippedActive, skippedPinned := protectSessions(matched, *includePinned)
	if *keep > 0 && len(filter.IDs) == 0 && len(candidates) > *keep {
		candidates = candidates[*keep:]
	}

	printProtectionSummary(stderr, skippedActive, skippedPinned)
	reader := bufio.NewReader(stdin)
	selected := candidates
	selectorUsed := flags.selectorUsed()

	if !selectorUsed {
		if !*dryRun && !isTerminal(stdin) {
			fmt.Fprintln(stderr, "没有筛选条件且标准输入不是终端；请指定筛选选项，或先使用 --dry-run")
			return 2
		}
		if len(candidates) == 0 {
			fmt.Fprintln(stdout, "没有可清理的会话。")
			return 0
		}
		printCandidateTable(stdout, locations, candidates, now)
		if *dryRun {
			printDryRunSummary(stdout, candidates)
			return 0
		}
		chosen, cancelled, err := readSelection(reader, stdout, len(candidates))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		if cancelled || len(chosen) == 0 {
			fmt.Fprintln(stdout, "已取消，未修改任何文件。")
			return 0
		}
		selected = make([]catalog.Session, 0, len(chosen))
		for _, index := range chosen {
			selected = append(selected, candidates[index])
		}
		if !*yes && !confirmClean(reader, stdout, len(selected)) {
			fmt.Fprintln(stdout, "已取消，未修改任何文件。")
			return 0
		}
	} else {
		if len(candidates) == 0 {
			fmt.Fprintln(stdout, "没有符合条件的会话。")
			return 0
		}
		printCandidateTable(stdout, locations, candidates, now)
		if *dryRun {
			printDryRunSummary(stdout, candidates)
			return 0
		}
		if !*yes {
			if !isTerminal(stdin) {
				fmt.Fprintln(stderr, "当前不是交互终端，实际清理需要添加 --yes")
				return 2
			}
			if !confirmClean(reader, stdout, len(selected)) {
				fmt.Fprintln(stdout, "已取消，未修改任何文件。")
				return 0
			}
		}
	}

	fmt.Fprintln(stdout)
	result, cleanErr := cleaner.Clean(
		locations,
		selected,
		cleaner.Options{Vacuum: *vacuum},
		stdout,
	)
	printCleanResult(stdout, result, *vacuum)
	printWarnings(stderr, result.Warnings)
	if cleanErr != nil {
		fmt.Fprintf(stderr, "清理未完整完成: %v\n", cleanErr)
		return 1
	}
	return 0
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

func protectSessions(sessions []catalog.Session, includePinned bool) ([]catalog.Session, int, int) {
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

func printCandidateTable(w io.Writer, locations catalog.Locations, sessions []catalog.Session, now time.Time) {
	fmt.Fprintf(w, "%s\n待处理 %d 个会话，会话数据合计 %s。\n\n",
		formatLocations(locations), len(sessions), catalog.FormatSize(sessionBytes(sessions)))
	catalog.WriteTable(w, sessions, now)
}

func printDryRunSummary(w io.Writer, sessions []catalog.Session) {
	fmt.Fprintf(w, "\n[DRY-RUN] 将清理 %d 个会话，会话数据 %s；未修改任何文件。\n",
		len(sessions), catalog.FormatSize(sessionBytes(sessions)))
}

func printCleanResult(w io.Writer, result cleaner.Result, vacuum bool) {
	fmt.Fprintln(w, "\n清理结果:")
	fmt.Fprintf(w, "  会话: %d 个\n", result.Sessions)
	fmt.Fprintf(w, "  会话数据项: %d 个，%s\n", result.SessionFiles, catalog.FormatSize(result.SessionBytes))
	fmt.Fprintf(w, "  索引记录: %d 条\n", result.IndexEntries)
	fmt.Fprintf(w, "  SQLite 记录: %d 行，涉及 %d 个数据库\n", result.DatabaseRows, result.DatabasesChanged)
	if vacuum {
		fmt.Fprintf(w, "  SQLite 回收空间: %s\n", catalog.FormatSize(result.DatabaseBytesFreed))
	} else if result.DatabasesChanged > 0 {
		fmt.Fprintln(w, "  提示: SQLite 空间尚未压缩，添加 --vacuum 可在清理后回收数据库文件空间。")
	}
}

func printProtectionSummary(w io.Writer, active, pinned int) {
	if active == 0 && pinned == 0 {
		return
	}
	fmt.Fprintf(w, "已自动跳过 %d 个活动会话、%d 个置顶会话。\n", active, pinned)
}

func readSelection(reader *bufio.Reader, stdout io.Writer, count int) ([]int, bool, error) {
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Fprint(stdout, "\n输入要清理的序号，例如 1,3-5；输入 all 选择全部，直接回车取消: ")
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return nil, true, nil
		}
		chosen, parseErr := parseSelection(line, count)
		if parseErr == nil {
			return chosen, false, nil
		}
		fmt.Fprintf(stdout, "\n选择无效: %v\n", parseErr)
	}
	return nil, false, errors.New("选择无效次数过多，已取消")
}

func parseSelection(raw string, count int) ([]int, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "all" {
		result := make([]int, count)
		for i := range result {
			result[i] = i
		}
		return result, nil
	}
	value = strings.NewReplacer("，", ",", " ", ",", "\t", ",", "~", "-", "–", "-").Replace(value)
	selected := make(map[int]struct{})
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "-") {
			bounds := strings.Split(part, "-")
			if len(bounds) != 2 {
				return nil, fmt.Errorf("范围 %q 格式错误", part)
			}
			start, startErr := strconv.Atoi(strings.TrimSpace(bounds[0]))
			end, endErr := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if startErr != nil || endErr != nil || start < 1 || end < start || end > count {
				return nil, fmt.Errorf("范围 %q 超出 1-%d", part, count)
			}
			for number := start; number <= end; number++ {
				selected[number-1] = struct{}{}
			}
			continue
		}
		number, err := strconv.Atoi(part)
		if err != nil || number < 1 || number > count {
			return nil, fmt.Errorf("序号 %q 超出 1-%d", part, count)
		}
		selected[number-1] = struct{}{}
	}
	if len(selected) == 0 {
		return nil, errors.New("没有选择任何序号")
	}
	result := make([]int, 0, len(selected))
	for index := range selected {
		result = append(result, index)
	}
	sort.Ints(result)
	return result, nil
}

func confirmClean(reader *bufio.Reader, stdout io.Writer, count int) bool {
	fmt.Fprintf(stdout, "\n确认永久删除以上 %d 个会话？输入 yes 继续，其他任意输入取消: ", count)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(line), "yes")
}

func isTerminal(reader io.Reader) bool {
	file, ok := reader.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func sessionBytes(sessions []catalog.Session) int64 {
	var total int64
	for _, session := range sessions {
		total += session.Size
	}
	return total
}

func formatLocations(locations catalog.Locations) string {
	return fmt.Sprintf("Codex 数据目录: %s\nAgy 数据目录: %s", locations.CodexHome, locations.AgyHome)
}

func printWarnings(w io.Writer, warnings []string) {
	for _, warning := range warnings {
		fmt.Fprintf(w, "警告: %s\n", warning)
	}
}

func printRootHelp(w io.Writer) {
	fmt.Fprintln(w, `agent-session-clean - 安全清理 Codex 与 Agy 本地会话

用法:
  agent-session-clean [选项]          进入交互模式并立即显示全部会话
  agent-session-clean interactive     进入交互模式，可指定数据目录或 --vacuum
  agent-session-clean list  [选项]    列出会话、大小、来源、活动状态和工作目录
  agent-session-clean clean [选项]    交互选择或按条件永久清理会话

常用示例:
  agent-session-clean
  agent-session-clean --provider agy --vacuum
  agent-session-clean list --larger-than 10MB --match rust
  agent-session-clean clean --provider codex --older-than 30d --dry-run
  agent-session-clean clean --older-than 30d --yes
  agent-session-clean clean --larger-than 100MB --keep 5 --vacuum

运行 "agent-session-clean list --help" 或 "agent-session-clean clean --help" 查看完整选项。`)
}

func printListHelp(w io.Writer) {
	fmt.Fprintln(w, `用法:
  agent-session-clean list [选项]

筛选选项:
  --codex-home DIR         Codex 数据目录，默认 $CODEX_HOME 或 ~/.codex
  --agy-home DIR           Agy 数据目录，默认 AGY_HOME 或 ~/.gemini/antigravity-cli
  --provider NAME          来源：all、codex 或 agy
  --older-than AGE         仅显示最后活动时间早于 AGE 的会话，例如 30d、12h
  --larger-than SIZE       仅显示会话数据大于 SIZE 的项，例如 100MB、10MiB
  --id ID                  按 ID 精确筛选，可重复或逗号分隔
  --cwd DIR                按工作目录精确筛选
  --match TEXT             在来源、ID、标题、名称、工作目录中匹配

输出选项:
  --json                   以 JSON 输出
  --limit N                最多显示 N 个会话
  -h, --help               显示帮助

说明:
  SIZE 支持 B、KB/MB/GB/TB（十进制）和 KiB/MiB/GiB/TiB（二进制）。
  AGE 支持组合单位，例如 1w2d、36h。`)
}

func printCleanHelp(w io.Writer) {
	fmt.Fprintln(w, `用法:
  agent-session-clean clean [选项]

筛选选项:
  --codex-home DIR         Codex 数据目录，默认 $CODEX_HOME 或 ~/.codex
  --agy-home DIR           Agy 数据目录，默认 AGY_HOME 或 ~/.gemini/antigravity-cli
  --provider NAME          来源：all、codex 或 agy
  --older-than AGE         清理最后活动时间早于 AGE 的会话，例如 30d、12h
  --larger-than SIZE       清理会话数据大于 SIZE 的项，例如 100MB、10MiB
  --id ID                  按 ID 精确清理，可重复或逗号分隔
  --cwd DIR                按工作目录精确清理
  --match TEXT             在来源、ID、标题、名称、工作目录中匹配
  --keep N                 保护匹配结果中最新的 N 个会话

安全选项:
  --include-pinned         允许清理已置顶会话
  --dry-run                只显示将被清理的内容，不修改文件
  --yes                    跳过最终确认，必须同时提供筛选条件
  --vacuum                 清理后压缩已修改的 SQLite 数据库以回收空间
  -h, --help               显示帮助

交互模式:
  不提供筛选条件时，会列出可清理会话并接受 1,3-5 或 all 这样的选择。
  活动中的 Codex 或 Agy 会话始终受保护，不会被清理。

清理范围:
  Codex: 会话 JSONL、JSONL 索引、会话引用与锁文件，以及关联 SQLite 记录。
  Agy: 会话 brain 目录、历史与缓存索引、已保存会话及 conversation_summaries.db。`)
}
