package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
)

// runtimeCommands are words after the name of the program that the Runtime
// beside it handles, as in "hearth status".
var runtimeCommands = []string{"devices", "help", "login", "logs", "pair", "project", "remote", "serve", "service", "status", "stop", "version"}

// runRuntimeCommand becomes the Runtime if a command for it was typed in a
// terminal. The desktop program has no terminal on Windows.
func runRuntimeCommand(arguments []string) {
	if runtime.GOOS == "windows" || len(arguments) == 0 || !slices.Contains(runtimeCommands, arguments[0]) {
		return
	}
	executable, err := os.Executable()
	if err == nil {
		// The command may be a link to the program.
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err == nil {
		program := filepath.Join(filepath.Dir(executable), "hearth-runtime")
		err = syscall.Exec(program, append([]string{program}, arguments...), os.Environ())
	}
	fmt.Fprintln(os.Stderr, "hearth:", err)
	os.Exit(1)
}
