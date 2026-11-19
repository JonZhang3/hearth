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

	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
)

type runtimeOptions struct {
	root, workRoot, relayAssets, mcpHostPipe string
	desktopPID                               int
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) == 3 && os.Args[1] == r.NativeTerminalAgentMode {
		return r.RunNativeTerminalAgent(os.Args[2])
	}
	var options runtimeOptions
	flag.StringVar(&options.root, "data-root", "", "absolute native application data directory")
	flag.StringVar(&options.workRoot, "work-root", "", "absolute managed Workspace directory")
	flag.StringVar(&options.relayAssets, "relay-assets", "", "packaged native relay assets directory")
	flag.StringVar(&options.mcpHostPipe, "mcp-host", "", "inherited MCP host pipe handles")
	flag.IntVar(&options.desktopPID, "desktop-pid", 0, "PID of the supervising desktop")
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
	signal.Ignore(os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	return runRuntime(ctx, options)
}
