package providers

import (
	"context"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A probe decides whether a CLI counts as installed and signed in. It must run
// the CLI of the owned environment with its arguments as given, keep a failing
// CLI's answer, and end with its cancellation.
func TestWindowsProbeRunsTheSelectedCLI(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AMBIENT_PROVIDER_SECRET", "private-other-account")
	name := filepath.Base(binary)
	options := ProbeCommandOptions{Cwd: t.TempDir(), Env: []string{"Path=" + filepath.Dir(binary), "SELECTED=owned"}, Kind: "codex"}
	child := func(args ...string) []string {
		return append([]string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child"}, args...)
	}
	literal := `%PATH% "quoted" & value`
	result, err := RunProbeCommandResult(t.Context(), name, child("arguments", literal), options)
	var reply struct {
		Args              []string
		Selected, Ambient string
	}
	if err != nil || json.Unmarshal([]byte(result.Stdout), &reply) != nil || reply.Selected != "owned" || reply.Ambient != "" || len(reply.Args) != 1 || reply.Args[0] != literal {
		t.Fatalf("probe launch changed: %+v %v", result, err)
	}
	result, err = RunProbeCommandResult(t.Context(), name, child("failure"), options)
	if err != nil || result.ExitCode != 7 || result.Stdout != "partial progress" || result.Stderr != "recoverable diagnostic" {
		t.Fatalf("failing CLI lost its answer: %+v %v", result, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err = RunProbeCommandResult(ctx, name, child("timeout"), options); err == nil || time.Since(started) > 4*time.Second {
		t.Fatal("cancelled probe kept running", err)
	}
	if _, err = RunProbeCommandResult(t.Context(), "missing", nil, options); err == nil {
		t.Fatal("missing CLI answered a probe")
	}
}

// npm puts CLIs on PATH as batch files. Asking one for its version is safe, but
// cmd.exe would run what other arguments contain, so none may reach it.
func TestWindowsCommandScriptsGetNoFreeArguments(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "provider.cmd"), []byte("@echo 1.2.3 %1\r\n"), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + root}
	options := ProbeCommandOptions{Cwd: root, Env: env}
	output, err := RunProbeCommand(t.Context(), "provider", []string{"--version"}, options)
	if err != nil || trimCommandText(output.Stdout) != "1.2.3 --version" {
		t.Fatalf("script version: %+v %v", output, err)
	}
	if _, err := RunProbeCommand(t.Context(), "provider", []string{`"&echo injected>marker&"`}, options); err == nil {
		t.Fatal("script got an argument cmd.exe can run")
	}
	launched := false
	if err := LaunchProviderProcess("provider", root, env, func(Launch) error { launched = true; return nil }); err == nil || launched {
		t.Fatal("script launched as a transport", err)
	}
	if err := LaunchProviderProcess("missing", root, env, func(Launch) error { return nil }); !errors.Is(err, ErrExecutableNotFound) {
		t.Fatal("missing CLI is not reported as such", err)
	}
	if _, err := os.Stat(filepath.Join(root, "marker")); !os.IsNotExist(err) {
		t.Fatal("argument ran as a command", err)
	}
}

// A Chat passes text and configuration to a CLI from npm, so its program must
// start without cmd.exe. Only a batch file npm wrote may be passed over.
func TestWindowsLaunchesWhatNpmInstalled(t *testing.T) {
	root := t.TempDir()
	const head = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n"
	program, script, node := filepath.Join(root, "node_modules", "program", "cli.exe"), filepath.Join(root, "node_modules", "script", "cli.js"), filepath.Join(root, "node.exe")
	npm := filepath.Join(root, "node_modules", "npm", "bin", "npm-cli.js")
	for path, body := range map[string]string{
		program: "", script: "", node: "", npm: "",
		filepath.Join(root, "npm.cmd"):     "@ECHO OFF\r\nSET \"NPM_CLI_JS=%~dp0\\node_modules\\npm\\bin\\npm-cli.js\"\r\n\"%NODE_EXE%\" \"%NPM_CLI_JS%\" %*\r\n",
		filepath.Join(root, "program.cmd"): head + `"%dp0%\node_modules\program\cli.exe"   %*` + "\r\n",
		filepath.Join(root, "script.cmd"): head + "\r\nIF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
			`endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & "%_prog%"  "%dp0%\node_modules\script\cli.js" %*` + "\r\n",
		// Its first line is "#!/usr/bin/env -S node --no-warnings --stack-size=2000".
		filepath.Join(root, "flags.cmd"): head + "\r\nIF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
			`endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & "%_prog%" --no-warnings --stack-size=2000 "%dp0%\node_modules\script\cli.js" %*` + "\r\n",
		filepath.Join(root, "gone.cmd"): head + `"%dp0%\node_modules\gone\cli.exe"   %*` + "\r\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string][]string{"program": {program, "a&b"}, "script": {node, script, "a&b"}, "flags": {node, "--no-warnings", "--stack-size=2000", script, "a&b"}, "npm": {node, npm, "a&b"}} {
		var got []string
		if err := LaunchProviderProcess(name, root, []string{"PATH=" + root}, func(launch Launch) error { got = launch.Argv("a&b"); return nil }); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: launched %q, want %q: %v", name, got, want, err)
		}
	}
	if err := LaunchProviderProcess("gone", root, []string{"PATH=" + root}, func(Launch) error { return nil }); err == nil {
		t.Fatal("launched a program that is not installed")
	}
}

// Stopping a probe, an update or a sign-in must stop the CLI itself. npm's batch file
// starts it as a child, which would otherwise run on unowned.
func TestWindowsStoppedCommandEndsWhatItStarted(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stopped := map[string]func(root string, env []string) error{
		"probe": func(root string, env []string) error {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, err := RunProbeCommandResult(ctx, "provider", nil, ProbeCommandOptions{Cwd: root, Env: env})
			return err
		},
		"update": func(root string, env []string) error {
			_, err := RunCommand("provider", nil, CommandOptions{Cwd: root, Env: env, Timeout: 2 * time.Second, MaxBuffer: 1024})
			return err
		},
		"sign-in": func(root string, env []string) error {
			_, err := RunAccountCommand("provider", nil, AccountCommandOptions{Cwd: root, Env: env, Timeout: 2 * time.Second, Interactive: true})
			return err
		},
	}
	for name, run := range stopped {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			script := `@"` + binary + `" "-test.run=^TestProviderCommandChild$" -- provider-command-child linger pid` + "\r\n"
			if err := os.WriteFile(filepath.Join(root, "provider.cmd"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := run(root, []string{"PATH=" + root}); err == nil {
				t.Fatal("stopped command reported success")
			}
			raw, err := os.ReadFile(filepath.Join(root, "pid"))
			if err != nil {
				t.Fatal("the CLI never started", err)
			}
			pid, _ := strconv.Atoi(string(raw))
			child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
			if err != nil {
				return // Gone.
			}
			defer func() { _ = windows.CloseHandle(child) }()
			if ended, _ := windows.WaitForSingleObject(child, 2000); ended != windows.WAIT_OBJECT_0 {
				_ = windows.TerminateProcess(child, 1)
				t.Fatal("the CLI kept running")
			}
		})
	}
}

// A folder or shell script named like the CLI is not an installation. It must
// not hide the one that follows on PATH.
func TestWindowsLaunchPassesOverWhatCannotRun(t *testing.T) {
	root := t.TempDir()
	folder, script, installed := filepath.Join(root, "folder"), filepath.Join(root, "script"), filepath.Join(root, "installed")
	for _, directory := range []string{filepath.Join(folder, "provider"), script, installed} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{filepath.Join(script, "provider"): "#!/bin/sh\n", filepath.Join(installed, "provider.cmd"): "@echo 1.2.3\r\n"} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	output, err := RunProbeCommand(t.Context(), "provider", []string{"--version"}, ProbeCommandOptions{Cwd: root, Env: []string{"PATH=" + folder + ";" + script + ";" + installed}})
	if err != nil || trimCommandText(output.Stdout) != "1.2.3" {
		t.Fatalf("installed CLI not found: %+v %v", output, err)
	}
}

// A cancelled sign-in deletes the account it began, with its credentials. Windows
// deletes no open file, so the CLI and what it started must be gone by then.
func TestWindowsCancelledSignInReleasesItsAccount(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		root := t.TempDir()
		account := filepath.Join(root, "account")
		if err := os.Mkdir(account, 0700); err != nil {
			t.Fatal(err)
		}
		files := []string{filepath.Join(account, "log"), filepath.Join(account, "state"), filepath.Join(account, "auth")}
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			waitForFiles(ctx, files...)
			cancel()
		}()
		_, err := RunAccountCommand(binary, append([]string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", "hold"}, files...),
			AccountCommandOptions{Context: ctx, Cwd: root, Env: []string{}, Timeout: 20 * time.Second, Interactive: true})
		var login *AccountLoginError
		if !errors.As(err, &login) || login.Status != "cancelled" {
			t.Fatal("the sign-in was not cancelled", err)
		}
		if err := os.RemoveAll(account); err != nil {
			t.Fatal("the cancelled account stayed on disk:", err)
		}
	}
}

// waitForFiles waits until each file has content, or ctx ends.
func waitForFiles(ctx context.Context, paths ...string) {
	for _, path := range paths {
		for ctx.Err() == nil {
			if info, err := os.Stat(path); err == nil && info.Size() > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// The browser a sign-in opens may be the person's own. Ending the sign-in must
// leave it running with the programs it started, such as a password manager's.
func TestWindowsEndedSignInKeepsTheBrowser(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	// The same program, marked as one with windows.
	optional := int(binary.LittleEndian.Uint32(program[0x3c:])) + 24
	copy(program[optional+68:], []byte{pe.IMAGE_SUBSYSTEM_WINDOWS_GUI, 0})
	root := t.TempDir()
	browser := filepath.Join(root, "browser.exe")
	if err := os.WriteFile(browser, program, 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child"}
	page, helper, command := filepath.Join(root, "page"), filepath.Join(root, "helper"), filepath.Join(root, "command")
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		waitForFiles(ctx, page, helper, command)
		cancel()
	}()
	_, err = RunAccountCommand(self, append(args, "open", command, browser, page, self, helper),
		AccountCommandOptions{Context: ctx, Cwd: root, Env: []string{}, Timeout: 20 * time.Second, Interactive: true})
	var login *AccountLoginError
	if !errors.As(err, &login) || login.Status != "cancelled" {
		t.Fatal("the sign-in was not cancelled", err)
	}
	for path, want := range map[string]bool{page: true, helper: true, command: false} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := strconv.Atoi(string(raw))
		running := false
		if process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
			ended, _ := windows.WaitForSingleObject(process, 0)
			running = ended != windows.WAIT_OBJECT_0
			_ = windows.TerminateProcess(process, 1)
			_, _ = windows.WaitForSingleObject(process, 5000)
			_ = windows.CloseHandle(process)
		}
		if running != want {
			t.Errorf("%s running after the sign-in ended: %t, want %t", filepath.Base(path), running, want)
		}
	}
}
