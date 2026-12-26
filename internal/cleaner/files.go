package cleaner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

type removedFileSummary struct {
	files    int
	bytes    int64
	warnings []string
}

func removeSessionFiles(
	home string,
	ids map[string]struct{},
	trustedPaths map[string]struct{},
) (removedFileSummary, error) {
	var result removedFileSummary
	var errs []error
	sessionsRoot := filepath.Join(home, "sessions")

	paths := make([]string, 0, len(trustedPaths))
	for path := range trustedPaths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("读取会话文件 %s 失败: %w", path, err))
			continue
		}
		if err := os.Remove(path); err != nil {
			errs = append(errs, fmt.Errorf("删除会话文件 %s 失败: %w", path, err))
			continue
		}
		result.files++
		if !info.IsDir() {
			result.bytes += info.Size()
		}
		pruneEmptyParents(filepath.Dir(path), sessionsRoot)
	}

	for id := range ids {
		capabilityPath := filepath.Join(home, "tui-thread-reference-capabilities", id)
		if err := os.Remove(capabilityPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("删除会话引用文件 %s 失败: %w", capabilityPath, err))
		}
	}

	if len(errs) > 0 {
		return result, errors.Join(errs...)
	}
	return result, nil
}

func pruneEmptyParents(start, stop string) {
	current := cleanAbsolute(start)
	stop = cleanAbsolute(stop)
	for current != stop && within(stop, current) {
		if err := os.Remove(current); err != nil {
			return
		}
		current = filepath.Dir(current)
	}
}

func rewriteJSONLIndex(path, key string, ids map[string]struct{}) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	for attempt := 0; attempt < 3; attempt++ {
		before, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if before.Mode()&os.ModeSymlink != 0 {
			return 0, fmt.Errorf("%s 是符号链接，拒绝改写", path)
		}
		if !before.Mode().IsRegular() {
			return 0, fmt.Errorf("%s 不是普通文件", path)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		filtered, removed := filterJSONLLines(data, key, ids)
		if removed == 0 {
			return 0, nil
		}

		tempPath, err := writeTempFile(path, filtered, before.Mode().Perm())
		if err != nil {
			return 0, err
		}

		after, err := os.Stat(path)
		if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			_ = os.Remove(tempPath)
			continue
		}
		if err := os.Rename(tempPath, path); err != nil {
			_ = os.Remove(tempPath)
			return 0, err
		}
		return removed, nil
	}
	return 0, errors.New("文件在改写期间持续变化，请稍后重试")
}

func filterJSONLLines(data []byte, key string, ids map[string]struct{}) ([]byte, int) {
	trailingNewline := bytes.HasSuffix(data, []byte("\n"))
	lines := bytes.Split(data, []byte("\n"))
	if trailingNewline {
		lines = lines[:len(lines)-1]
	}

	var out bytes.Buffer
	removed := 0
	wrote := false
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		keep := true
		if len(trimmed) > 0 {
			var entry map[string]json.RawMessage
			if json.Unmarshal(trimmed, &entry) == nil {
				var value string
				if raw, ok := entry[key]; ok && json.Unmarshal(raw, &value) == nil {
					_, keep = ids[value]
					keep = !keep
				}
			}
		}
		if !keep {
			removed++
			continue
		}
		if wrote {
			out.WriteByte('\n')
		}
		out.Write(line)
		wrote = true
	}
	if trailingNewline && wrote {
		out.WriteByte('\n')
	}
	return out.Bytes(), removed
}

func writeTempFile(target string, data []byte, mode os.FileMode) (string, error) {
	dir := filepath.Dir(target)
	temp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return "", err
	}
	tempPath := temp.Name()
	success := false
	defer func() {
		if !success {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()

	if err := temp.Chmod(mode); err != nil {
		return "", err
	}
	if _, err := temp.Write(data); err != nil {
		return "", err
	}
	if err := temp.Sync(); err != nil {
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	success = true
	return tempPath, nil
}
