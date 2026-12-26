# agent-session-clean

`agent-session-clean` 是一个用 Go 编写的本地 AI 编程助手会话清理工具，当前支持：

- Codex CLI
- Antigravity CLI（`agy`）

工具会同时读取会话文件与对应索引，避免只删除正文后留下失效记录，并在交互界面中统一展示。

## 功能

- 直接运行即进入常驻交互模式，立即显示 Codex 与 Agy 的全部会话
- 按 Agent（Codex/Agy）、年龄、大小、ID、工作目录和关键词筛选
- 交互选择序号或按条件批量清理
- 通过会话锁、活动状态和置顶状态保护重要会话
- 同时清理会话正文、JSON/JSONL 索引、缓存和关联 SQLite 记录
- 监听终端窗口变化，缩放时按实际宽度即时重绘列表和输入提示
- 可选 `--vacuum` 压缩 SQLite 数据库并回收磁盘空间
- 支持 JSON 输出，便于脚本或定时任务调用

## 构建

```bash
make build
make clean
```

`make build` 默认生成当前目录下的 `agent-session-clean`，`make clean` 删除该文件。
可通过变量覆盖工具链和输出路径：

```bash
make build BINARY=dist/agent-session-clean
make clean BINARY=dist/agent-session-clean
```

也可以直接使用 Go：

```bash
go build -buildvcs=false -o agent-session-clean ./cmd/agent-session-clean
```

SQLite 驱动是纯 Go 实现，不依赖系统 `sqlite3` 命令或 CGO。
`-buildvcs=false` 可避免在缺少有效 Git 元数据的目录中触发 Go 的版本信息探测。

## 项目结构

```text
cmd/agent-session-clean/  可执行程序入口与版本号
internal/cli/             命令解析、输出、筛选选择与交互模式
internal/catalog/         会话扫描、元数据合并、筛选和表格渲染
internal/cleaner/         Codex 与 Agy 会话清理实现
internal/filelock/        跨平台进程与文件锁
internal/sqlitex/         SQLite 连接和公共操作
```

命令行解析使用 Cobra，根命令可直接进入交互模式，也可通过 `list`、`clean`、
`interactive` 和 `version` 子命令调用具体功能。

## 交互模式

直接启动：

```bash
./agent-session-clean
```

界面会立即显示全部会话，包括来源、大小、更新时间、年龄、ID、标题、目录和状态。提示符支持：

- `1` 或 `1,3-5`：选择对应序号的会话，确认后永久清理
- `all` 或 `a`：选择全部非活动、非置顶会话
- `agent codex`、`agent agy` 或 `agent all`：切换 Agent 筛选并立即刷新
- `r`：重新扫描并刷新列表
- `h`：查看交互帮助
- `q`：退出
- `↑` / `↓`：在本次交互会话的命令历史中前后切换
- `←` / `→`、`Home` / `End`、`Backspace` / `Delete`：编辑当前输入

清理完成后会自动重新扫描，显示最新会话列表并继续接受操作。等待输入期间调整终端窗口大小时，界面会立即按新宽度重绘；窄终端使用紧凑列，宽终端显示标题、目录和状态。

指定来源或数据目录：

```bash
./agent-session-clean --agent agy
./agent-session-clean --agent codex --vacuum
./agent-session-clean --agy-home /path/to/antigravity-cli
```

## 清单与筛选

```bash
./agent-session-clean list
./agent-session-clean list --agent codex
./agent-session-clean list --agent agy
./agent-session-clean list --larger-than 50MB
./agent-session-clean list --older-than 30d
./agent-session-clean list --cwd "$HOME/code/src/demo"
./agent-session-clean list --match rust
./agent-session-clean list --json
```

终端表格、交互确认和保护提示只显示会话 ID 的前 8 位；`--id` 筛选和 JSON
输出仍使用完整 ID。

先预览再清理：

```bash
./agent-session-clean clean --older-than 30d --dry-run
./agent-session-clean clean --agent agy --larger-than 10MB --dry-run
./agent-session-clean clean --agent codex --larger-than 100MB --dry-run
```

实际清理：

```bash
# 清理两个来源中 30 天前未活动的会话
./agent-session-clean clean --older-than 30d --yes

# 只清理 Agy 会话
./agent-session-clean clean --agent agy --older-than 30d --yes

# 清理超过 100MB 的会话，保护最新 5 个，并压缩数据库
./agent-session-clean clean --larger-than 100MB --keep 5 --vacuum

# 按 ID 清理一个或多个会话
./agent-session-clean clean --id 019a... --yes
./agent-session-clean clean --id 019a...,019b... --yes
```

`clean` 不带筛选参数时会进入一次性的选号清理流程；常驻交互模式建议直接运行
`agent-session-clean`。交互模式和未指定 `--yes` 的清理命令，在永久删除前都必须输入
`yes` 二次确认。

## 常用参数

| 参数 | 说明 |
| --- | --- |
| `--agent NAME` | 按 Agent 筛选：`all`、`codex` 或 `agy` |
| `--provider NAME` | 兼容旧版参数，等同于 `--agent` |
| `--codex-home DIR` | Codex 数据目录，默认使用 `$CODEX_HOME` 或 `~/.codex` |
| `--agy-home DIR` | Agy 数据目录，默认使用 `$AGY_HOME` 或 `~/.gemini/antigravity-cli` |
| `--home DIR` | 兼容旧版参数，等同于 `--codex-home` |
| `--older-than AGE` | 最后活动时间早于指定时长，如 `12h`、`30d`、`1w2d` |
| `--larger-than SIZE` | 会话数据大于指定大小，如 `100MB`、`10MiB` |
| `--id ID` | 按完整会话 ID 精确匹配，可重复或逗号分隔 |
| `--cwd DIR` | 按工作目录精确匹配 |
| `--match TEXT` | 在来源、ID、标题、名称、工作目录中不区分大小写匹配 |
| `--keep N` | 保护匹配结果中最新的 N 个会话 |
| `--include-pinned` | 允许清理置顶会话 |
| `--dry-run` | 只显示候选会话，不修改任何内容 |
| `--yes` | 跳过确认，必须同时提供筛选条件 |
| `--vacuum` | 清理后压缩发生变化的 SQLite 数据库 |

Agy 数据目录也可以通过 `AGY_HOME`、`ANTIGRAVITY_APP_DATA_DIR` 或
`JETSKI_APP_DATA_DIR` 指定。

## 清理范围

### Codex

- `sessions/` 下对应的 JSONL 会话文件及空日期目录
- `session_index.jsonl` 和 `history.jsonl` 中的对应行
- `tui-thread-reference-capabilities/` 下的会话引用文件
- `thread-writer-locks/` 下的非活动锁文件
- `state_*.sqlite` 中的线程、附件、动态工具、读取回执、模型记录、派生边和迁移记录
- `thread_history_*.sqlite` 中的分页历史、轮次、条目和实时条目
- `turn_metadata_*.sqlite` 中的轮次和 facts
- `logs_*.sqlite`、`goals_*.sqlite`、`memories_*.sqlite`、`queue_*.sqlite`
  中对应的会话记录

### Agy

- `brain/` 下对应的会话目录，包括转录、scratch、上传文件和子代理数据
- `conversations/` 下对应的已保存会话数据
- `cache/conversation_metadata.json`、`cache/last_conversations.json` 和
  `cache/agent_view_working_set.json` 中的对应项
- `history.jsonl` 中对应 `conversationId` 的历史行
- `jetbox_summaries_proto.pb` 摘要缓存
- `conversation_summaries.db` 中的会话摘要、父子关系和全文索引记录

认证文件、配置、插件、技能、项目定义、与目标会话无关的日志和缓存不会被清理。

## 安全行为

- Codex 会话通过 `thread-writer-locks` 文件锁检测活动状态。
- Agy 会识别 `ANTIGRAVITY_CONVERSATION_ID` 和 `AGY_CONVERSATION_ID`，并检查
  presence/lease 文件锁。
- 活动会话始终跳过，不能被强制清理。
- 置顶会话默认跳过，必须显式指定 `--include-pinned`。
- 同一数据目录只允许一个 `agent-session-clean` 实例执行清理。
- 会话路径经过边界校验，不会删除数据目录之外的文件。
- Codex SQLite 删除在事务中执行；缺少的表或旧版本字段会自动跳过。
- JSON 和 JSONL 索引通过临时文件、`fsync`、原子重命名改写，并检测并发变化。
- Agy SQLite 清理在事务中执行，会话目录仅在索引、缓存和数据库处理成功后删除。

清理是永久操作。批量执行前建议先使用 `--dry-run`，并确认没有尚未备份的重要会话。

## 定时清理示例

每天清理两个来源中 30 天前未活动的非置顶会话，并回收数据库空间：

```cron
15 4 * * * /usr/local/bin/agent-session-clean clean --older-than 30d --yes --vacuum >>/var/log/agent-session-clean.log 2>&1
```

在定时任务中使用时，建议显式设置 `HOME`、`CODEX_HOME` 和 `AGY_HOME`。

## 开发验证

```bash
go test ./...
go test -race ./...
go vet ./...
go test ./... -coverprofile=/tmp/agent-session-clean.coverprofile
go tool cover -func=/tmp/agent-session-clean.coverprofile
```

全仓语句覆盖率应保持为 `100.0%`。
