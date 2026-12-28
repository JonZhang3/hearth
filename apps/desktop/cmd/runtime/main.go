// Command hearth-runtime owns native application persistence and project operations.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	r "github.com/JonZhang3/hearth/apps/desktop/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type runtimeOptions struct {
	root, workRoot, relayAssets, mcpHostPipe, browserHostPipe string
	desktopPID                                                int
	awaitOpening, development                                 bool
	appVersion                                                string
}

func main() {
	if err := run(); err != nil {
		if classified := r.ClassifyStorageError(err); errors.Is(classified, r.ErrStorageCorrupt) {
			err = runtimeStorageFailure(classified)
		}
		var storage *storageStartupFailure
		if errors.As(err, &storage) {
			log.Print(storage)
			os.Exit(storage.status)
		}
		log.Fatal(err)
	}
}

type storageStartupFailure struct{ status int }

func (e *storageStartupFailure) Error() string {
	return c.RuntimeStorageStartupError(e.status).Error()
}

func runtimeStorageFailure(err error) error {
	switch err = r.ClassifyStorageError(err); {
	case errors.Is(err, r.ErrStorageVersion):
		return &storageStartupFailure{c.RuntimeExitStorageVersion}
	case errors.Is(err, r.ErrStorageCorrupt):
		return &storageStartupFailure{c.RuntimeExitStorageCorrupt}
	default:
		return &storageStartupFailure{c.RuntimeExitStorageUnavailable}
	}
}

func run() error {
	if len(os.Args) == 3 && os.Args[1] == r.TerminalAgentMode {
		return r.RunTerminalAgent(os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == r.AgentHookMode {
		r.RunAgentHook(os.Args[2])
		return nil
	}
	if len(os.Args) >= 2 && os.Args[1] == r.BrowserBridgeMode {
		return r.RunBrowserBridge(os.Args[2:])
	}
	var options runtimeOptions
	flag.StringVar(&options.root, "data-root", "", "absolute application data directory")
	flag.StringVar(&options.workRoot, "work-root", "", "absolute managed Worktree directory")
	flag.StringVar(&options.relayAssets, "relay-assets", "", "packaged relay assets directory")
	flag.StringVar(&options.mcpHostPipe, "mcp-host", "", "inherited MCP host pipe handles")
	flag.StringVar(&options.browserHostPipe, "browser-host", "", "inherited browser host pipe handles")
	flag.IntVar(&options.desktopPID, "desktop-pid", 0, "PID of the supervising desktop")
	flag.BoolVar(&options.awaitOpening, "await-opening", false, "start no program until the desktop's opening animation has ended")
	flag.BoolVar(&options.development, "development", false, "read the plugins from the server on this computer instead of Hearth's own")
	flag.StringVar(&options.appVersion, "app-version", "", "version of the desktop")
	flag.Parse()
	if !filepath.IsAbs(options.root) {
		return errors.New("absolute --data-root is required")
	}
	if options.workRoot == "" {
		options.workRoot = filepath.Join(options.root, "worktrees")
	}
	if !filepath.IsAbs(options.workRoot) {
		return errors.New("absolute --work-root is required")
	}
	r.SurviveSignals(os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	return runRuntime(ctx, options)
}
