package catalog

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

var getTerminalSize = term.GetSize

func FormatSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(size)/float64(div), "KMGTP"[exp])
}

func FormatAge(then, now time.Time) string {
	if then.IsZero() || !now.After(then) {
		return "0m"
	}
	age := now.Sub(then)
	days := int(age / (24 * time.Hour))
	switch {
	case days >= 365:
		return fmt.Sprintf("%dy", days/365)
	case days >= 30:
		return fmt.Sprintf("%dmo", days/30)
	case days >= 1:
		return fmt.Sprintf("%dd", days)
	case age >= time.Hour:
		return fmt.Sprintf("%dh", int(age/time.Hour))
	default:
		return fmt.Sprintf("%dm", int(age/time.Minute))
	}
}

// WriteTable renders a terminal-width-aware session table.
func WriteTable(w io.Writer, sessions []Session, now time.Time) {
	width := terminalWidth(w)
	showCWD := width >= 140
	const idWidth = shortIDLength
	flagWidth := 19
	if width < 110 {
		flagWidth = 8
	} else if width < 140 {
		flagWidth = 10
	}

	const (
		indexWidth    = 3
		providerWidth = 5
		sizeWidth     = 9
		updateWidth   = 16
		ageWidth      = 4
	)
	separators := 7
	if showCWD {
		separators++
	}
	fixed := indexWidth + providerWidth + sizeWidth + updateWidth + ageWidth + idWidth + flagWidth + separators
	remaining := width - fixed
	titleWidth := remaining
	cwdWidth := 0
	if showCWD {
		cwdWidth = max(18, remaining*2/5)
		titleWidth = max(18, remaining-cwdWidth)
	}
	titleWidth = max(8, titleWidth)

	header := []string{
		pad("#", indexWidth),
		pad("来源", providerWidth),
		pad("大小", sizeWidth),
		pad("更新时间", updateWidth),
		pad("年龄", ageWidth),
		pad("ID", idWidth),
		pad("标题", titleWidth),
	}
	if showCWD {
		header = append(header, pad("目录", cwdWidth))
	}
	header = append(header, pad("状态", flagWidth))
	fmt.Fprintln(w, strings.Join(header, " "))

	for i, session := range sessions {
		flags := sessionFlags(session)
		row := []string{
			pad(strconv.Itoa(i+1), indexWidth),
			pad(session.Provider.Label(), providerWidth),
			pad(FormatSize(session.Size), sizeWidth),
			pad(session.UpdatedAt.Local().Format("2006-01-02 15:04"), updateWidth),
			pad(FormatAge(session.UpdatedAt, now), ageWidth),
			pad(session.ShortID(), idWidth),
			pad(session.DisplayTitle(), titleWidth),
		}
		if showCWD {
			row = append(row, pad(session.CWD, cwdWidth))
		}
		row = append(row, pad(flags, flagWidth))
		fmt.Fprintln(w, strings.Join(row, " "))
	}
}

func sessionFlags(session Session) string {
	flags := make([]string, 0, 4)
	if session.Active {
		flags = append(flags, "活动")
	}
	if session.Pinned {
		flags = append(flags, "置顶")
	}
	if session.Archived {
		flags = append(flags, "归档")
	}
	if session.MissingFile {
		flags = append(flags, "无文件")
	} else if !session.Indexed {
		flags = append(flags, "孤立")
	}
	return strings.Join(flags, ",")
}

func terminalWidth(w io.Writer) int {
	if terminal, ok := w.(interface{ Fd() uintptr }); ok {
		if columns, _, err := getTerminalSize(int(terminal.Fd())); err == nil && columns >= 80 {
			return columns
		}
	}
	if raw := os.Getenv("COLUMNS"); raw != "" {
		if columns, err := strconv.Atoi(raw); err == nil && columns >= 80 {
			return columns
		}
	}
	return 160
}

func pad(value string, width int) string {
	value = truncate(value, width)
	padding := width - runewidth.StringWidth(value)
	if padding > 0 {
		value += strings.Repeat(" ", padding)
	}
	return value
}

func truncate(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(value) <= width {
		return value
	}
	if width <= 3 {
		return strings.Repeat(".", width)
	}

	limit := width - 3
	var b strings.Builder
	used := 0
	for _, r := range value {
		runeWidth := runewidth.RuneWidth(r)
		if used+runeWidth > limit {
			break
		}
		b.WriteRune(r)
		used += runeWidth
	}
	b.WriteString("...")
	return b.String()
}
