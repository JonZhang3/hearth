package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *ChatService) inspectChatSessionAccess(ctx context.Context, id string) (c.ChatSessionAccess, error) {
	result := c.ChatSessionAccess{Status: "available", CheckedAt: chatNow()}
	snapshot, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return result, err
	}
	native, err := s.storage.readChatNativeSession(id)
	if err != nil || native == nil || native.ResumeCursor == nil {
		return result, err
	}
	thread := snapshot.Thread
	if thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != native.ProviderInstanceID || !equalChatAccounts(thread.ProviderAccountID, native.ProviderAccountID) {
		result.Status = "unknown"
		return result, nil
	}
	binding, err := s.storage.ResolveWorkspaceBinding(thread.WorkspaceID)
	if err != nil || binding == nil || binding.Host.Kind != "local" {
		result.Status = "unknown"
		return result, err
	}
	workspace, err := s.storage.GetWorkspace(thread.WorkspaceID)
	if err != nil || workspace == nil || workspace.Path != native.CWD || workspace.Availability != "available" {
		result.Status = "unknown"
		return result, err
	}
	if s.registry == nil {
		result.Status = "unknown"
		return result, nil
	}
	config, err := s.registry.Config(native.ProviderInstanceID)
	if err != nil || config == nil || config.Kind != native.Provider {
		result.Status = "unknown"
		return result, err
	}
	var account *string
	_ = json.Unmarshal(native.ProviderAccountID, &account)
	env := environmentMap()
	var overrides map[string]*string
	if account != nil {
		path, err := s.managedSessionAccessPath(*config, *account)
		if err != nil {
			result.Status = "account_missing"
			return result, nil
		}
		switch config.Kind {
		case "codex":
			overrides = map[string]*string{"CODEX_HOME": &path}
		case "claude":
			overrides = map[string]*string{"CLAUDE_CONFIG_DIR": &path}
		}
	}
	if _, live := s.navigationLive.Load(id); live {
		return result, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		result.Status = "unknown"
		return result, nil
	}
	env, err = BuildProviderEnvironment(*config, env, overrides, home, native.CWD)
	if err != nil {
		result.Status = "unknown"
		return result, nil
	}
	result.Status = providerSessionAccess(ctx, *native, *config, env, home)
	return result, nil
}

// Validation reads the ownership marker without preparing or changing the
// managed CLI home. Actual execution prepares its environment separately.
func (s *ChatService) managedSessionAccessPath(config c.ProviderInstanceConfig, id string) (string, error) {
	if s.accounts == nil {
		return "", errors.New("Missing Provider account owner.")
	}
	s.accounts.mu.Lock()
	defer s.accounts.mu.Unlock()
	if s.accounts.removing[id] {
		return "", errors.New("Provider account is being removed.")
	}
	account, err := s.storage.GetProviderAccount(id)
	if err != nil || account == nil || account.Summary.ProviderInstanceID != config.InstanceID {
		return "", errors.New("Provider account is unavailable.")
	}
	return AssertOwnedProviderAccountPath(s.accounts.root, config, id, account.AuthPath)
}

func providerSessionAccess(parent context.Context, session chatNativeSession, config c.ProviderInstanceConfig, env map[string]string, home string) string {
	if session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" || session.ResumeCursor.Provider != config.Kind {
		return "unknown"
	}
	id := session.ResumeCursor.ThreadID
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	switch config.Kind {
	case "codex":
		if path := env["CODEX_HOME"]; filepath.IsAbs(path) {
			home = path
		} else {
			home = filepath.Join(home, ".codex")
		}
		rollout := findNativeCodexRollout(ctx, filepath.Join(home, "sessions"), id)
		if rollout == "" {
			return "unknown"
		}
		return inspectNativeCodexRollout(ctx, rollout)
	case "claude", "pi":
		if goruntime.GOOS != "darwin" && goruntime.GOOS != "linux" {
			return "unknown"
		}
		output, err := exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "pid=,comm=,args=").Output()
		if err != nil {
			return "unknown"
		}
		names := []string{config.Kind}
		if config.Kind == "pi" {
			names = append(names, "pi-coding-agent")
		}
		if providerSessionProcessMatch(string(output), names, id) {
			return "occupied"
		}
		if config.Kind == "pi" {
			if providerSessionProcessMatch(string(output), names, "") {
				return "unknown"
			}
			return "available"
		}
	case "opencode":
		if config.ServerURL == nil {
			return "unknown"
		}
		call, closeClient, err := openCodeWorkspace(ctx, config, session.CWD, env)
		if err != nil {
			return "unknown"
		}
		defer closeClient()
		var statuses map[string]struct{ Type string }
		if _, err = call(ctx, "GET", "/session/status", nil, &statuses); err != nil || statuses == nil {
			return "unknown"
		}
		if status := statuses[id].Type; status == "busy" || status == "retry" {
			return "occupied"
		}
		return "available"
	}
	return "unknown"
}

func providerSessionProcessMatch(output string, names []string, identity string) bool {
	for line := range strings.SplitSeq(output, "\n") {
		columns := strings.Fields(line)
		if len(columns) < 2 {
			continue
		}
		_, args, _ := strings.Cut(strings.TrimSpace(line), columns[0])
		_, args, _ = strings.Cut(strings.TrimSpace(args), columns[1])
		candidates := columns[1:min(4, len(columns))]
		provider := slices.ContainsFunc(candidates, func(executable string) bool {
			name := strings.ToLower(filepath.Base(executable))
			return slices.ContainsFunc(names, func(candidate string) bool {
				return name == candidate || strings.HasPrefix(name, candidate+"-")
			})
		})
		if !provider {
			continue
		}
		if identity == "" {
			return true
		}
		for _, arg := range strings.Fields(args) {
			value := strings.Trim(arg, "\"'")
			if value == identity || strings.HasSuffix(value, "="+identity) {
				return true
			}
		}
		if strings.ContainsAny(identity, "\t ") && (strings.Contains(args, " "+identity+" ") || strings.HasSuffix(args, " "+identity)) {
			return true
		}
	}
	return false
}

func piSessionOwnershipError() error {
	return sshPromptError("PROVIDER_SESSION_OCCUPIED", "Close other Pi processes before resuming this session. Hearth could not confirm it is safe to write.")
}

func findNativeCodexRollout(ctx context.Context, root, id string) string {
	if strings.ContainsAny(id, "/\\") || len(id) > 100 {
		return ""
	}
	found := ""
	var walk func(string, int)
	walk = func(path string, depth int) {
		if found != "" || ctx.Err() != nil {
			return
		}
		children, err := os.ReadDir(path)
		if err != nil {
			return
		}
		for i := len(children) - 1; i >= 0 && found == ""; i-- {
			entry := children[i]
			if depth == 3 {
				if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), "-"+id+".jsonl") {
					found = filepath.Join(path, entry.Name())
				}
			} else if entry.IsDir() {
				walk(filepath.Join(path, entry.Name()), depth+1)
			}
		}
	}
	walk(root, 0)
	return found
}

func inspectNativeCodexRollout(ctx context.Context, path string) string {
	command := "/usr/sbin/lsof"
	if goruntime.GOOS == "linux" {
		resolved, err := exec.LookPath("lsof")
		if err != nil {
			return "unknown"
		}
		command = resolved
	} else if goruntime.GOOS != "darwin" {
		return "unknown"
	}
	output, err := exec.CommandContext(ctx, command, "-n", "-Fpc", "--", path).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(output) == 0 {
			return "available"
		}
		return "unknown"
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.HasPrefix(line, "c") && strings.Contains(strings.ToLower(line[1:]), "codex") {
			return "occupied"
		}
	}
	return "available"
}
