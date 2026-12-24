package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProviderCommandChild(t *testing.T) {
	marker := -1
	for i, arg := range os.Args {
		if arg == "provider-command-child" {
			marker = i
			break
		}
	}
	if marker < 0 {
		return
	}
	switch os.Args[marker+1] {
	case "arguments":
		cwd, _ := os.Getwd()
		raw, _ := json.Marshal(map[string]any{"args": os.Args[marker+2:], "selected": os.Getenv("SELECTED"), "ambient": os.Getenv("AMBIENT_PROVIDER_SECRET"), "cwd": cwd})
		_, _ = os.Stdout.Write(raw)
	case "failure":
		_, _ = os.Stdout.WriteString("partial progress")
		_, _ = os.Stderr.WriteString("recoverable diagnostic")
		os.Exit(7)
	case "dual":
		_, _ = os.Stdout.WriteString(strings.Repeat("o", 512))
		_, _ = os.Stderr.WriteString(strings.Repeat("e", 512))
	case "account-login":
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if line != "login-code\n" {
			os.Exit(9)
		}
		if err := os.WriteFile(os.Args[marker+2], []byte("credential changed"), 0600); err != nil {
			os.Exit(10)
		}
		if _, err := fmt.Fprint(os.Stdout, "signed in"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		os.Exit(7)
	case "timeout":
		time.Sleep(5 * time.Second)
	case "open":
		// A CLI that runs a command of its own and opens a browser, which starts
		// a helper: the file of the command, then program and file of each.
		rest := os.Args[marker+2:]
		child := func(program string, args ...string) {
			if exec.Command(program, append(slices.Clone(os.Args[1:marker+1]), args...)...).Start() != nil {
				os.Exit(11)
			}
		}
		if len(rest) == 5 {
			child(os.Args[0], "linger", rest[0])
			child(rest[1], append([]string{"open"}, rest[2:]...)...)
		} else {
			child(rest[1], "linger", rest[2])
			if err := os.WriteFile(rest[0], []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
				os.Exit(10)
			}
		}
		time.Sleep(30 * time.Second)
	case "hold":
		// It starts another of itself for each further file, and keeps them open.
		if len(os.Args) > marker+3 {
			next := exec.Command(os.Args[0], append(slices.Clone(os.Args[1:marker+2]), os.Args[marker+3:]...)...)
			if next.Start() != nil {
				os.Exit(11)
			}
		}
		file, err := os.Create(os.Args[marker+2])
		if err != nil {
			os.Exit(10)
		}
		_, _ = fmt.Fprint(file, os.Getpid())
		time.Sleep(30 * time.Second)
		_ = file.Close()
	case "linger":
		if err := os.WriteFile(os.Args[marker+2], []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			os.Exit(10)
		}
		time.Sleep(30 * time.Second)
	default:
		fmt.Fprint(os.Stderr, "unknown child mode")
		os.Exit(2)
	}
	os.Exit(0)
}

// Provider launches must not interpret arguments as shell code or inherit an
// unrelated account's ambient environment; selected cwd and diagnostics survive.
func TestProviderCommandPreservesLaunchOwnership(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("AMBIENT_PROVIDER_SECRET", "private-other-account")
	literal := `$(touch unwanted); "quoted" & value`
	args := []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", "arguments", literal}
	output, err := RunSelectedCommand(Executable{Path: binary}, args, CommandOptions{Cwd: root, Env: []string{"SELECTED=owned"}, Timeout: 5 * time.Second, MaxBuffer: 4096})
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Args                   []string
		Selected, Ambient, Cwd string
	}
	if err = json.Unmarshal([]byte(output.Stdout), &reply); err != nil {
		t.Fatal(err)
	}
	// macOS temporary-directory symlinks may canonicalize the child's cwd.
	actualRoot, _ := os.Stat(root)
	childRoot, _ := os.Stat(reply.Cwd)
	if reply.Selected != "owned" || reply.Ambient != "" || len(reply.Args) != 1 || reply.Args[0] != literal || actualRoot == nil || childRoot == nil || !os.SameFile(actualRoot, childRoot) {
		t.Fatal("launch ownership changed", reply)
	}
	output, err = RunSelectedCommand(Executable{Path: binary}, []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", "failure"}, CommandOptions{Cwd: root, Timeout: 5 * time.Second, MaxBuffer: 1024})
	if err == nil || output.Stdout != "partial progress" || output.Stderr != "recoverable diagnostic" {
		t.Fatal("failed process lost diagnostics", output, err)
	}
}

// Launch lookup must use the owned PATH, not discovery quote normalization or
// ambient PATH; executable text cannot acquire implicit shell execution.
func TestProviderLaunchPreservesSpawnBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX spawn lookup")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	for _, directory := range []string{first, second} {
		if err = os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Mkdir(filepath.Join(first, "provider"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(binary, filepath.Join(second, "provider")); err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", "dual"}
	options := CommandOptions{Cwd: root, Env: []string{"PATH=" + first + ":" + second}, Timeout: 5 * time.Second, MaxBuffer: 1024}
	if _, err = RunCommand("provider", args, options); err != nil {
		t.Fatal("spawn failed to continue after non-executable PATH entry", err)
	}
	options.Env = []string{"PATH=" + `"` + second + `"`}
	if _, err = RunCommand("provider", args, options); err == nil {
		t.Fatal("spawn stripped literal PATH quotes")
	}
	path := filepath.Join(root, "plain")
	if err = os.WriteFile(path, []byte("printf unintended > marker\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = RunCommand("./plain", nil, options); err == nil {
		t.Fatal("executable text gained implicit shell execution", err)
	}
	if _, err = os.Stat(filepath.Join(root, "marker")); !os.IsNotExist(err) {
		t.Fatal("unapproved shell interpretation occurred", err)
	}
}

// Interactive login must settle on observed credentials, release input on all
// exits, and distinguish cancellation/timeout from a successful sign-in.
func TestAccountCommandOwnsLoginCompletionAndCancellation(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	args := func(mode string) []string {
		return []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", mode}
	}
	credential := filepath.Join(root, "credential")
	cleared := false
	probes := 0
	output, err := RunAccountCommand(binary, append(args("account-login"), credential), AccountCommandOptions{
		Cwd: root, Env: []string{}, Timeout: 3 * time.Second, Interactive: true, ProbeInterval: 10 * time.Millisecond, ExitGrace: 50 * time.Millisecond,
		OnInput: func(write func(string)) {
			if write == nil {
				cleared = true
			} else {
				write("login-code\n")
			}
		},
		CompletionProbe: func() (bool, error) {
			probes++
			if probes == 1 {
				return false, errors.New("transient read failure")
			}
			_, err := os.Stat(credential)
			return err == nil, nil
		},
	})
	if err != nil || output != "signed in" || !cleared {
		t.Fatal("credential observation did not complete the interactive login", err)
	}
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		cleared = false
		_, err := RunAccountCommand(binary, args("timeout"), AccountCommandOptions{Context: ctx, Cwd: root, Env: []string{}, Timeout: 50 * time.Millisecond, Interactive: true, OnInput: func(write func(string)) {
			if write == nil {
				cleared = true
			}
		}})
		cancel()
		var loginErr *AccountLoginError
		expected := "timed_out"
		if cancelled {
			expected = "cancelled"
		}
		if !errors.As(err, &loginErr) || loginErr.Status != expected || !cleared {
			t.Fatal("login outcome or input cleanup lost", err)
		}
	}
	_, err = RunAccountCommand(binary, args("failure"), AccountCommandOptions{Cwd: root, Env: []string{}, Timeout: 3 * time.Second})
	if err == nil {
		t.Fatal("nonzero CLI exit was reported as success", err)
	}
}

// Authentication fallback must inspect unsuccessful CLI output; treating every
// nonzero result as a launch failure hides required login. Cancellation, unlike
// an exit status, must remain a failed probe.
func TestProbeCommandPreservesExitEvidenceAndCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows probe shim remains pending")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	options := ProbeCommandOptions{Cwd: root, Env: []string{}, Kind: "codex"}
	args := func(mode string) []string {
		return []string{"-test.run=^TestProviderCommandChild$", "--", "provider-command-child", mode}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := RunProbeCommandResult(ctx, binary, args("failure"), options)
	if err != nil || result.ExitCode != 7 || result.Stdout != "partial progress" || result.Stderr != "recoverable diagnostic" {
		t.Fatal("nonzero exit discarded structured authentication evidence", err)
	}
	_, err = RunProbeCommand(ctx, binary, args("failure"), options)
	var failure *ProbeCommandError
	if !errors.As(err, &failure) || failure.Code != "PROVIDER_PROBE_FAILED" || !failure.Recoverable || failure.Provider != "codex" {
		t.Fatal("unsuccessful version probe lost classification", err)
	}
	aborted, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	_, err = RunProbeCommandResult(aborted, binary, args("timeout"), options)
	if !errors.As(err, &failure) || failure.Code != "PROVIDER_NOT_INSTALLED" || failure.Recoverable {
		t.Fatal("aborted command became an exit result", err)
	}
	_, err = RunProbeCommandResult(ctx, filepath.Join(root, "missing-cli"), nil, options)
	if !errors.As(err, &failure) || failure.Code != "PROVIDER_NOT_INSTALLED" || failure.Recoverable {
		t.Fatal("missing executable was not a startup failure", err)
	}
}
