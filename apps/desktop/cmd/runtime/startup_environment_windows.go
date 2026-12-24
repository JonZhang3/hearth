package main

import (
	"context"
	"log"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// currentPath adds the folders that installers put on PATH after this process
// started, which Windows shows only to new processes. It keeps the folders of
// the inherited PATH, as whoever started Hearth may have added some.
func currentPath(context.Context, string) string {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token); err != nil {
		log.Printf("Read the current PATH: %v", err)
		return ""
	}
	defer func() { _ = token.Close() }()
	environment, err := token.Environ(false)
	if err != nil {
		log.Printf("Read the current PATH: %v", err)
		return ""
	}
	for _, entry := range environment {
		if name, value, ok := strings.Cut(entry, "="); ok && strings.EqualFold(name, "PATH") {
			return joinNewFolders(os.Getenv("PATH"), value)
		}
	}
	return ""
}
