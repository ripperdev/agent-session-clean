package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

func readSelection(
	reader *bufio.Reader,
	stdout io.Writer,
	count int,
) ([]int, bool, error) {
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
