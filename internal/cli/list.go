package cli

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"agent-session-clean/internal/catalog"
)

type listOptions struct {
	filterOptions
	jsonOutput bool
	limit      int
}

func (a *app) newListCommand() *cobra.Command {
	options := &listOptions{}
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Codex 与 Agy 会话",
		Long: `列出 Codex 与 Agy 会话、大小、来源、活动状态和工作目录。

可用 --agent codex、--agent agy 或 --agent all 按 Agent 筛选。
SIZE 支持 B、KB/MB/GB/TB（十进制）和 KiB/MiB/GiB/TiB（二进制）。
AGE 支持组合单位，例如 1w2d、36h。`,
		Args: noArgs("list"),
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.runList(*options)
		},
	}
	options.filterOptions.bind(command.Flags())
	command.Flags().BoolVar(&options.jsonOutput, "json", false, "以 JSON 输出")
	command.Flags().IntVar(&options.limit, "limit", 0, "最多显示 N 个会话，0 表示不限制")
	return command
}

func (a *app) runList(options listOptions) error {
	if options.limit < 0 {
		return statusError(2, fmt.Errorf("--limit 不能为负数"))
	}

	filter, err := options.build()
	if err != nil {
		return statusError(2, err)
	}
	locations, err := catalog.ResolveLocations(options.codexHome, options.agyHome)
	if err != nil {
		return statusError(1, err)
	}
	cat, err := catalog.Scan(locations)
	if err != nil {
		return statusError(1, err)
	}
	printWarnings(a.stderr, cat.Warnings)

	now := a.now()
	matched := filter.Apply(cat.Sessions, now)
	totalBytes := sessionBytes(matched)
	shown := matched
	if options.limit > 0 && len(shown) > options.limit {
		shown = shown[:options.limit]
	}

	if options.jsonOutput {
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
			Provider:     options.provider,
			Total:        len(cat.Sessions),
			Matched:      len(matched),
			Shown:        len(shown),
			MatchedBytes: totalBytes,
			Sessions:     shown,
			Warnings:     cat.Warnings,
		}
		encoder := json.NewEncoder(a.stdout)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(output); err != nil {
			return statusError(1, fmt.Errorf("输出 JSON 失败: %w", err))
		}
		return nil
	}

	fmt.Fprintf(
		a.stdout,
		"%s\n共 %d 个会话，匹配 %d 个，显示 %d 个，合计 %s。\n\n",
		formatLocations(locations),
		len(cat.Sessions),
		len(matched),
		len(shown),
		catalog.FormatSize(totalBytes),
	)
	if len(shown) == 0 {
		fmt.Fprintln(a.stdout, "没有符合条件的会话。")
		return nil
	}
	catalog.WriteTable(a.stdout, shown, now)
	return nil
}
