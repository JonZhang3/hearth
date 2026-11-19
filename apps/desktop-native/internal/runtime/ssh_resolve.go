package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// FindSystemSSH follows the original system-path-first search without a shell.
func FindSystemSSH() string {
	candidates := []string{"/usr/bin/ssh", "/usr/local/bin/ssh"}
	name := "ssh"
	if goruntime.GOOS == "windows" {
		root := os.Getenv("WINDIR")
		if root == "" {
			root = `C:\Windows`
		}
		candidates = []string{filepath.Join(root, "System32", "OpenSSH", "ssh.exe")}
		name = "ssh.exe"
	}
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if directory != "" {
			candidates = append(candidates, filepath.Join(directory, name))
		}
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && (goruntime.GOOS == "windows" || info.Mode().Perm()&0111 != 0) {
			return candidate
		}
	}
	return ""
}

type sshConfigOutput struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (output *sshConfigOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > 1024*1024 {
		output.cancel()
		return 0, errors.New("SSH config output exceeds limit")
	}
	return output.Buffer.Write(data)
}
func ResolveWithSSHG(ctx context.Context, host string) (*c.SSHResolvedConfig, error) {
	return resolveSSHArguments(ctx, []string{"-G", "--", host}, host)
}
func ResolveSSHTarget(ctx context.Context, target SSHExecutionTarget) (*c.SSHResolvedConfig, error) {
	if target.Target.Source == "ssh-config" && target.ManagedIdentityFile == "" {
		host := target.Target.Host
		if target.Target.ConfigHost != nil {
			host = *target.Target.ConfigHost
		}
		return ResolveWithSSHG(ctx, host)
	}
	return resolveSSHArguments(ctx, append([]string{"-G"}, BuildSystemSSHArgs(target)[1:]...), target.Target.Host)
}
func resolveSSHArguments(ctx context.Context, args []string, displayHost string) (*c.SSHResolvedConfig, error) {
	executable := FindSystemSSH()
	if executable == "" {
		return nil, sshPromptError("SSH_CLIENT_UNAVAILABLE", "System OpenSSH client is unavailable.")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, args...)
	configureSSHCommand(command)
	stdout, stderr := &sshConfigOutput{cancel: cancel}, &sshConfigOutput{cancel: cancel}
	command.Stdout = stdout
	command.Stderr = stderr
	command.WaitDelay = time.Second
	if err := command.Run(); err != nil {
		return nil, sshPromptError("SSH_CONFIG_RESOLUTION_FAILED", "Cannot resolve SSH target "+displayHost+".")
	}
	result, err := ParseSSHGOutput(strings.ToValidUTF8(stdout.String(), "�"))
	if err != nil {
		return nil, sshPromptError("SSH_CONFIG_RESOLUTION_FAILED", "Cannot resolve SSH target "+displayHost+".")
	}
	return result, nil
}
