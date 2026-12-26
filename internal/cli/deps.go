package cli

import (
	"github.com/spf13/cobra"

	"agent-session-clean/internal/catalog"
	"agent-session-clean/internal/cleaner"
)

var (
	executeRoot              = func(root *cobra.Command) error { return root.Execute() }
	resolveLocations         = catalog.ResolveLocations
	scanCatalog              = catalog.Scan
	cleanSessions            = cleaner.Clean
	isTerminalInput          = isTerminal
	isTerminalOutputFn       = isTerminalOutput
	startLineSourceFn        = startLineSource
	subscribeResizeFn        = subscribeResize
	readInteractiveCommandFn = readInteractiveCommand
	waitForConfirmationFn    = waitForConfirmation
	prepareTerminalInputFn   = prepareTerminalInput
)
