package cli

import (
	"fmt"
	"io"
	"os"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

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
