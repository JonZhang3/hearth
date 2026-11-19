package main

import (
	"context"
	hearthruntime "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	"os"
)

func main() {
	prompt := ""
	if len(os.Args) > 1 {
		prompt = os.Args[1]
	}
	if err := hearthruntime.RunSSHAskpassHelper(context.Background(), os.Getenv("HEARTH_ASKPASS_PORT"), os.Getenv("HEARTH_ASKPASS_TOKEN"), os.Getenv("SSH_ASKPASS_PROMPT"), prompt, os.Stdout); err != nil {
		os.Exit(1)
	}
}
