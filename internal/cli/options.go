package cli

import (
	"strings"

	"github.com/spf13/pflag"

	"agent-session-clean/internal/catalog"
)

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(raw string) error {
	for _, value := range strings.Split(raw, ",") {
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" {
			*s = append(*s, value)
		}
	}
	return nil
}

func (s *stringList) Type() string {
	return "id"
}

type filterOptions struct {
	codexHome  string
	agyHome    string
	provider   string
	olderThan  string
	largerThan string
	ids        stringList
	cwd        string
	match      string
}

func (o *filterOptions) bind(flags *pflag.FlagSet) {
	bindLocationAliases(
		flags,
		&o.codexHome,
		&o.agyHome,
		"Codex 数据目录，默认使用 $CODEX_HOME 或 ~/.codex",
		"Agy 数据目录，默认使用 AGY_HOME 或 ~/.gemini/antigravity-cli",
	)
	bindAgentFlag(flags, &o.provider)
	flags.StringVar(&o.olderThan, "older-than", "", "仅选择最后活动时间早于该时长的会话，例如 30d、12h")
	flags.StringVar(&o.largerThan, "larger-than", "", "仅选择会话数据大于该大小的项，例如 100MB、10MiB")
	flags.Var(&o.ids, "id", "按会话 ID 精确选择，可重复或使用逗号分隔")
	flags.StringVar(&o.cwd, "cwd", "", "按会话工作目录精确匹配")
	flags.StringVar(&o.match, "match", "", "在来源、ID、标题、名称和工作目录中做不区分大小写匹配")
}

func (o *filterOptions) build() (catalog.Filter, error) {
	provider, err := catalog.ParseProvider(o.provider)
	if err != nil {
		return catalog.Filter{}, err
	}
	olderThan, err := catalog.ParseAge(o.olderThan)
	if err != nil {
		return catalog.Filter{}, err
	}
	largerThan, err := catalog.ParseSize(o.largerThan)
	if err != nil {
		return catalog.Filter{}, err
	}
	idSet := make(map[string]struct{}, len(o.ids))
	for _, id := range o.ids {
		idSet[id] = struct{}{}
	}
	return catalog.Filter{
		Provider:   provider,
		OlderThan:  olderThan,
		LargerThan: largerThan,
		IDs:        idSet,
		CWD:        o.cwd,
		Match:      o.match,
	}, nil
}

func (o *filterOptions) selectorUsed() bool {
	provider, _ := catalog.ParseProvider(o.provider)
	return provider != "" ||
		strings.TrimSpace(o.olderThan) != "" ||
		strings.TrimSpace(o.largerThan) != "" ||
		len(o.ids) > 0 ||
		strings.TrimSpace(o.cwd) != "" ||
		strings.TrimSpace(o.match) != ""
}

type interactiveOptions struct {
	codexHome string
	agyHome   string
	provider  string
	vacuum    bool
}

func (o *interactiveOptions) bind(flags *pflag.FlagSet) {
	bindLocationAliases(
		flags,
		&o.codexHome,
		&o.agyHome,
		"Codex 数据目录，默认使用 $CODEX_HOME 或 ~/.codex",
		"Agy 数据目录，默认使用 AGY_HOME 或 ~/.gemini/antigravity-cli",
	)
	bindAgentFlag(flags, &o.provider)
	flags.BoolVar(&o.vacuum, "vacuum", false, "每次清理后压缩已修改的 SQLite 数据库")
}

func bindAgentFlag(flags *pflag.FlagSet, target *string) {
	flags.StringVar(target, "agent", "all", "按 Agent 筛选：all、codex 或 agy")
	flags.StringVar(target, "provider", "all", "兼容旧版参数，等同于 --agent")
}
