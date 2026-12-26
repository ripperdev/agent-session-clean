package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const usageTemplate = `用法:
  {{.UseLine}}{{if .HasAvailableSubCommands}}

可用命令:
{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}  {{rpad .Name .NamePadding }} {{.Short}}
{{end}}{{end}}{{else}}
{{end}}{{if .HasAvailableLocalFlags}}
选项:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasExample}}

示例:
{{.Example}}{{end}}
`

type app struct {
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	now     func() time.Time
	version string
}

type exitError struct {
	code    int
	message string
	command *cobra.Command
	usage   bool
}

func (e *exitError) Error() string {
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("exit status %d", e.code)
}

// Run executes the command-line application and returns its process exit code.
func Run(
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	version string,
) int {
	application := &app{
		stdin:   stdin,
		stdout:  stdout,
		stderr:  stderr,
		now:     time.Now,
		version: version,
	}
	return application.run(args)
}

func (a *app) run(args []string) int {
	root := a.newRootCommand()
	root.SetArgs(args)

	err := root.Execute()
	if err == nil {
		return 0
	}

	var exited *exitError
	if errors.As(err, &exited) {
		if exited.message != "" {
			if exited.usage {
				fmt.Fprintf(a.stderr, "参数错误: %s\n\n", exited.message)
			} else {
				fmt.Fprintln(a.stderr, exited.message)
			}
		}
		if exited.usage && exited.command != nil {
			fmt.Fprint(a.stderr, exited.command.UsageString())
		}
		return exited.code
	}

	fmt.Fprintf(a.stderr, "参数错误: %v\n\n", err)
	fmt.Fprint(a.stderr, root.UsageString())
	return 2
}

func (a *app) newRootCommand() *cobra.Command {
	options := &interactiveOptions{}
	root := &cobra.Command{
		Use:     "agent-session-clean",
		Version: a.version,
		Short:   "安全清理 Codex 与 Agy 本地会话",
		Long: `agent-session-clean - 安全清理 Codex 与 Agy 本地会话

同时读取会话文件与对应索引，避免只删除正文后留下失效记录。`,
		Example: `  agent-session-clean
  agent-session-clean --provider agy --vacuum
  agent-session-clean list --larger-than 10MB --match rust
  agent-session-clean clean --older-than 30d --dry-run`,
		Args: noArgs("agent-session-clean"),
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.runInteractive(*options)
		},
	}

	root.SetIn(a.stdin)
	root.SetOut(a.stdout)
	root.SetErr(a.stderr)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.DisableAutoGenTag = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetUsageTemplate(usageTemplate)
	root.SetHelpTemplate(
		"{{with (or .Long .Short)}}{{.}}\n\n{{end}}{{.UsageString}}",
	)
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	root.SetFlagErrorFunc(func(command *cobra.Command, err error) error {
		return usageError(command, err)
	})

	options.bind(root.Flags())
	root.AddCommand(
		a.newListCommand(),
		a.newCleanCommand(),
		a.newInteractiveCommand(),
		a.newVersionCommand(),
	)
	localizeCobraDefaults(root)
	return root
}

func localizeCobraDefaults(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	for _, command := range root.Commands() {
		command.InitDefaultHelpFlag()
		if flag := command.Flags().Lookup("help"); flag != nil {
			flag.Usage = "显示帮助"
		}
		if command.Name() == "help" {
			command.Short = "显示任意命令的帮助"
		}
	}
	if flag := root.Flags().Lookup("help"); flag != nil {
		flag.Usage = "显示帮助"
	}
	if flag := root.Flags().Lookup("version"); flag != nil {
		flag.Usage = "显示版本号"
	}
}

func (a *app) newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "version",
		Short:  "显示版本号",
		Hidden: true,
		Args:   noArgs("version"),
		RunE: func(_ *cobra.Command, _ []string) error {
			fmt.Fprintf(a.stdout, "agent-session-clean %s\n", a.version)
			return nil
		},
	}
}

func noArgs(command string) cobra.PositionalArgs {
	return func(commandObj *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usageError(
				commandObj,
				fmt.Errorf("%s 不接受位置参数: %s", command, strings.Join(args, " ")),
			)
		}
		return nil
	}
}

func usageError(command *cobra.Command, err error) error {
	return &exitError{
		code:    2,
		message: err.Error(),
		command: command,
		usage:   true,
	}
}

func statusError(code int, err error) error {
	return &exitError{code: code, message: err.Error()}
}

func silentExit(code int) error {
	return &exitError{code: code}
}

func bindLocationAliases(
	flags *pflag.FlagSet,
	codexHome *string,
	agyHome *string,
	codexDescription, agyDescription string,
) {
	flags.StringVar(codexHome, "codex-home", "", codexDescription)
	flags.StringVar(codexHome, "home", "", "兼容旧版参数，等同于 --codex-home")
	flags.StringVar(agyHome, "agy-home", "", agyDescription)
}
