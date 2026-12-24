// Command hearth-codex-probe verifies the native transport without starting a turn.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	"github.com/JonZhang3/hearth/internal/contracts"
)

func main() {
	catalogPath := flag.String("catalog-output", "", "Optional file for normalized model metadata")
	threadProbe := flag.Bool("thread-probe", false, "Open an ephemeral scratch thread without starting a turn")
	flag.Parse()
	cwd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	binary, err := providers.ResolveExecutable("codex", cwd, os.Environ())
	if err != nil {
		panic(err)
	}
	client, err := codex.Start(providers.Launch{Path: binary.Path}, cwd, os.Environ(), nil)
	if err != nil {
		panic(err)
	}
	defer client.Close()
	// Drain informational notifications. This probe never starts a turn or
	// approves a server request; unexpected requests terminate the probe.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go func() {
		for event := range client.Events() {
			if len(event.ID) > 0 {
				cancel()
			}
		}
	}()
	if err := client.Initialize(ctx); err != nil {
		panic(err)
	}
	account, err := client.Account(ctx)
	if err != nil {
		panic(err)
	}
	models, err := client.Models(ctx)
	if err != nil {
		panic(err)
	}
	if *catalogPath != "" {
		data, err := json.MarshalIndent(models, "", "  ")
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(*catalogPath, data, 0600); err != nil {
			panic(err)
		}
	}
	threadOpened := false
	if *threadProbe {
		scratch, err := os.MkdirTemp("", "hearth-codex-thread-")
		if err != nil {
			panic(err)
		}
		defer func() { _ = os.RemoveAll(scratch) }()
		var selection *contracts.ModelSelection
		if len(models) > 0 {
			selection = &contracts.ModelSelection{Model: models[0].ID}
		}
		_, err = client.OpenThread(ctx, codex.ThreadOptions{CWD: scratch, RuntimeMode: "codex-default", Ephemeral: true, Selection: selection})
		if err != nil {
			panic(err)
		}
		threadOpened = true
	}
	// Account identity, tokens, model configuration, and home paths are not logged.
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"initialized": true, "accountPresent": account.Status == "authenticated", "modelCount": len(models), "hasMoreModels": false, "ephemeralThreadOpened": threadOpened}); err != nil {
		panic(err)
	}
}
