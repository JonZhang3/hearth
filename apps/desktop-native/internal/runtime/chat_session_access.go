package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Providers can report an exclusive writer in an RPC error or a terminal event.
var activeWriterMessage = regexp.MustCompile(`(?i)\balready has an active writer\b`)

func chatWriterConflict(err error) bool {
	if err == nil {
		return false
	}
	var failure *c.RuntimeError
	return errors.As(err, &failure) && failure.Code == "PROVIDER_SESSION_OCCUPIED" || activeWriterMessage.MatchString(err.Error())
}

// Independent local Runtimes can resume the same Provider cursor from different
// data roots. Hold the OS lock through the turn, including Provider teardown.
func acquireChatWriter(session chatNativeSession, config c.ProviderInstanceConfig) (*ownership.Lock, error) {
	if session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" {
		return nil, nil
	}
	return acquireChatCursorWriter(session.ResumeCursor.ThreadID, config)
}

func acquireChatCursorWriter(cursor string, config c.ProviderInstanceConfig) (*ownership.Lock, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	endpoint := ""
	if config.Kind == "opencode" && config.ServerURL != nil {
		endpoint = strings.TrimRight(*config.ServerURL, "/")
	}
	key := sha256.Sum256([]byte(config.Kind + "\x00" + endpoint + "\x00" + cursor))
	path := filepath.Join(root, "Hearth", "chat-writers", fmt.Sprintf("%x", key))
	lease, err := ownership.Acquire(path)
	// Concurrent first opens on macOS can transiently observe a missing lock file.
	if errors.Is(err, os.ErrNotExist) {
		lease, err = ownership.Acquire(path)
	}
	if errors.Is(err, ownership.ErrInUse) {
		return nil, sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer.")
	}
	return lease, err
}

func (s *ChatService) retryChatWriter(ctx context.Context, id string) (*c.ChatThreadSnapshot, error) {
	snapshot, err := s.storage.ReadChatSnapshot(id, 25, nil)
	if err != nil {
		return nil, err
	}
	thread := snapshot.Thread
	if thread.ComposerBlock != "active-writer" || thread.Status == "running" || thread.ArchivedAt != nil {
		return nil, errors.New("Chat is not waiting for writer access")
	}
	access, err := s.checkChatSessionAccess(ctx, id, true)
	if err != nil {
		return nil, err
	}
	if access.Status == "occupied" {
		return snapshot, nil
	}
	native, err := s.storage.readChatNativeSession(id)
	if err != nil {
		return nil, err
	}
	if native == nil || native.ResumeCursor == nil || access.Status == "account_missing" {
		return nil, errors.New("Provider session unavailable")
	}
	if native.Provider == "codex" {
		lease, err := acquireChatWriter(*native, c.ProviderInstanceConfig{Kind: "codex"})
		if chatWriterConflict(err) {
			return snapshot, nil
		}
		if err != nil {
			return nil, err
		}
		if lease != nil {
			defer func() { _ = lease.Close() }()
		}
		client, resumed, err := s.composerCodexClient(ctx, thread, true, true)
		if chatWriterConflict(err) {
			return snapshot, nil
		}
		if err != nil {
			return nil, err
		}
		client.Close()
		if resumed != native.ResumeCursor.ThreadID {
			return nil, errors.New("Provider resumed a different Chat session")
		}
	} else if access.Status != "available" {
		return nil, errors.New("Provider writer access could not be confirmed")
	}

	// A late retry must not clear a subsequent turn's writer conflict.
	err = s.storage.mutateChat(id, func(current *c.ChatThread, _ *chatWrite) error {
		if current.ComposerBlock != "active-writer" || current.Status == "running" || current.ArchivedAt != nil ||
			!reflect.DeepEqual(current.LatestTurn, thread.LatestTurn) {
			return nil
		}
		current.ComposerBlock, current.Status = "", "idle"
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.publish(id)
}

func (s *ChatService) inspectChatSessionAccess(ctx context.Context, id string) (c.ChatSessionAccess, error) {
	return s.checkChatSessionAccess(ctx, id, false)
}

func (s *ChatService) checkChatSessionAccess(ctx context.Context, id string, retry bool) (c.ChatSessionAccess, error) {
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
	if isTemporarySideChat(thread) {
		// Its fork has no rollout to inspect; expiry is its own state.
		return result, nil
	}
	if thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != native.ProviderInstanceID || !equalChatAccounts(thread.ProviderAccountID, native.ProviderAccountID) {
		result.Status = "unknown"
		return result, nil
	}
	binding, err := s.storage.ResolveWorktreeBinding(thread.WorktreeID)
	if err != nil || binding == nil || binding.Host.Kind != "local" {
		result.Status = "unknown"
		return result, err
	}
	worktree, err := s.storage.GetWorktree(thread.WorktreeID)
	if err != nil || worktree == nil || worktree.Path != native.CWD || worktree.Availability != "available" {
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
	lease, err := acquireChatWriter(*native, *config)
	if chatWriterConflict(err) {
		result.Status = "occupied"
		return result, nil
	}
	if err != nil {
		result.Status = "unknown"
		return result, err
	}
	if lease != nil {
		defer func() { _ = lease.Close() }()
	}
	if retry && config.Kind == "opencode" && config.ServerURL == nil && native.ResumeCursor.Provider == config.Kind {
		// Only an explicit retry starts a temporary server. No prompt is sent.
		probe, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		call, closeServer, err := openCodeWorktree(probe, *config, native.CWD, env)
		if err != nil {
			return result, err
		}
		defer closeServer()
		result.Status, err = openCodeWriterAccess(probe, call, native.ResumeCursor.ThreadID, native.CWD)
		return result, err
	}
	result.Status = s.confirmSessionAccess(id, providerSessionAccess(ctx, *native, *config, env, home))
	return result, nil
}

// confirmSessionAccess keeps "missing" only for a Chat the Provider has replied
// to. Codex writes its transcript no later than its first reply, while a cursor
// whose first turn failed early may never have had one; calling that deleted
// would hide a conversation that was never removed.
func (s *ChatService) confirmSessionAccess(id, status string) string {
	if status != "missing" {
		return status
	}
	replied, err := s.storage.chatHasAssistantMessage(id)
	if err != nil || !replied {
		return "unknown"
	}
	return status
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
		rollout, status := locateCodexRollout(ctx, codexHome(env, home), id)
		if rollout == "" {
			return status
		}
		return inspectNativeCodexRollout(ctx, rollout)
	case "claude", "pi":
		return fileSessionAccess(ctx, config.Kind, id, 0)
	case "opencode":
		if config.ServerURL == nil {
			return "unknown"
		}
		call, closeClient, err := openCodeWorktree(ctx, config, session.CWD, env)
		if err != nil {
			return "unknown"
		}
		defer closeClient()
		status, _ := openCodeWriterAccess(ctx, call, id, "")
		return status
	}
	return "unknown"
}

// A newly launched local server has its own status map. Verify it can read
// the exact persisted session in this worktree before interpreting an idle status.
func openCodeWriterAccess(ctx context.Context, call openCodeRequest, id, verifyDirectory string) (string, error) {
	if verifyDirectory != "" {
		if id == "" || strings.ContainsAny(id, "/\\?#%") || id == "." || id == ".." {
			return "unknown", errors.New("Invalid OpenCode session identity")
		}
		var session struct{ ID, Directory string }
		if _, err := call(ctx, "GET", "/session/"+id, nil, &session); err != nil {
			return "unknown", err
		}
		if session.ID != id || !sameHistoryPath(session.Directory, verifyDirectory) {
			return "unknown", errors.New("OpenCode returned an unrelated session")
		}
	}
	var statuses map[string]struct{ Type string }
	if _, err := call(ctx, "GET", "/session/status", nil, &statuses); err != nil || statuses == nil {
		return "unknown", err
	}
	switch statuses[id].Type {
	case "busy", "retry":
		return "occupied", nil
	case "", "idle":
		return "available", nil
	default:
		return "unknown", nil
	}
}

// processRow is one running process: its PID, parent, executable and argv.
type processRow struct {
	pid, ppid int
	exe       string
	args      []string
}

// psProcessTable lists processes with ps where the kernel's tables are not
// read in process. ps does not keep argument boundaries; whitespace splits them.
func psProcessTable(ctx context.Context) ([]processRow, bool) {
	output, err := exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "ppid=,pid=,comm=,args=").Output()
	if err != nil {
		return nil, false
	}
	var rows []processRow
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		ppid, _ := strconv.Atoi(fields[0])
		pid, _ := strconv.Atoi(fields[1])
		rows = append(rows, processRow{pid: pid, ppid: ppid, exe: fields[2], args: fields[3:]})
	}
	return rows, true
}

func fileSessionAccess(ctx context.Context, kind, id string, ownedPID int) string {
	if goruntime.GOOS != "darwin" && goruntime.GOOS != "linux" {
		return "unknown"
	}
	rows, ok := processTable()
	if !ok {
		if rows, ok = psProcessTable(ctx); !ok {
			return "unknown"
		}
	}
	// Pi launchers may retain a shell or node wrapper. Exclude the RPC process
	// owned by this turn, the processes kept between turns, and their
	// descendants from the writer check.
	parents := make(map[int]int, len(rows))
	for _, row := range rows {
		parents[row.pid] = row.ppid
	}
	others := rows[:0:0]
	for _, row := range rows {
		owned := false
		for pid := row.pid; pid > 0 && !owned; pid = parents[pid] {
			owned = pid == ownedPID || ownProviderPID(pid)
			if parents[pid] == pid {
				break
			}
		}
		if !owned {
			others = append(others, row)
		}
	}
	names := []string{kind}
	if kind == "pi" {
		names = append(names, "pi-coding-agent")
	}
	if providerSessionProcessMatch(others, names, id) {
		return "occupied"
	}
	if kind == "pi" && providerSessionProcessMatch(others, names, "") {
		return "unknown"
	}
	return "available"
}

// providerSessionProcessMatch finds a process of the Provider, named by its
// executable or one of its first two arguments (a script launcher's), whose
// arguments carry identity; an empty identity matches any such process.
func providerSessionProcessMatch(rows []processRow, names []string, identity string) bool {
	for _, row := range rows {
		candidates := append([]string{row.exe}, row.args[:min(2, len(row.args))]...)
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
		for _, arg := range row.args {
			value := strings.Trim(arg, "\"'")
			if value == identity || strings.HasSuffix(value, "="+identity) {
				return true
			}
		}
		// ps splits an identity with whitespace across arguments.
		if joined := strings.Join(row.args, " "); strings.ContainsAny(identity, "\t ") && (strings.Contains(joined, " "+identity+" ") || strings.HasSuffix(joined, " "+identity)) {
			return true
		}
	}
	return false
}

func piSessionOwnershipError() error {
	return sshPromptError("PROVIDER_SESSION_OCCUPIED", "Close other Pi processes before resuming this session. Hearth could not confirm it is safe to write.")
}

// findNativeCodexRollout searches the sessions/YYYY/MM/DD tree newest first.
// complete is false when the scan was cut short or met a layout it does not
// read, so a missing result cannot prove that the rollout is gone.
func findNativeCodexRollout(ctx context.Context, root, id string) (found string, complete bool) {
	complete = true
	var walk func(string, int)
	walk = func(path string, depth int) {
		if ctx.Err() != nil {
			complete = false
			return
		}
		children, err := os.ReadDir(path)
		if err != nil {
			complete = false
			return
		}
		for i := len(children) - 1; i >= 0 && found == ""; i-- {
			entry := children[i]
			switch {
			case entry.Type().IsRegular():
				if codexRolloutName(entry.Name(), id) {
					found = filepath.Join(path, entry.Name())
				}
			case entry.IsDir() && depth < 3:
				walk(filepath.Join(path, entry.Name()), depth+1)
			default:
				complete = false
			}
		}
	}
	walk(root, 0)
	return found, complete
}

// Subagent rollouts are named "<parent>_<child>.jsonl"; the child ID owns the file.
func codexRolloutName(name, id string) bool {
	return strings.HasSuffix(name, "-"+id+".jsonl") || strings.HasSuffix(name, "_"+id+".jsonl")
}

func codexHome(env map[string]string, home string) string {
	if path := env["CODEX_HOME"]; filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(home, ".codex")
}

// locateCodexRollout returns the active rollout path of a Codex thread, or an
// empty path and its status. Another Codex client archives a thread by moving
// its rollout into the flat archived_sessions/ directory and deletes it by
// removing the file. "missing" is reported only after a complete scan.
func locateCodexRollout(ctx context.Context, home, id string) (string, string) {
	if strings.ContainsAny(id, "/\\") || len(id) > 100 {
		return "", "unknown"
	}
	rollout, complete := findNativeCodexRollout(ctx, filepath.Join(home, "sessions"), id)
	if rollout != "" {
		return rollout, ""
	}
	if entries, err := os.ReadDir(filepath.Join(home, "archived_sessions")); err == nil {
		for _, entry := range entries {
			if entry.Type().IsRegular() && codexRolloutName(entry.Name(), id) {
				return "", "archived"
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "unknown"
	}
	if !complete {
		return "", "unknown"
	}
	return "", "missing"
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
	args := []string{"-n", "-Fpc", "--", path}
	if candidates, ok := codexProcessCandidates(); ok {
		var others []string
		for _, pid := range candidates {
			if !ownProviderPID(pid) {
				others = append(others, strconv.Itoa(pid))
			}
		}
		// Only another Codex process can hold the rollout as a writer.
		if len(others) == 0 {
			return "available"
		}
		args = []string{"-n", "-a", "-p", strings.Join(others, ","), "-Fpc", "--", path}
	}
	output, err := exec.CommandContext(ctx, command, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(output) == 0 {
			return "available"
		}
		return "unknown"
	}
	// lsof prints each process as a p<pid> line followed by its c<command> line.
	own := false
	for line := range strings.SplitSeq(string(output), "\n") {
		if pid, ok := strings.CutPrefix(line, "p"); ok {
			id, _ := strconv.Atoi(pid)
			own = ownProviderPID(id)
			continue
		}
		if !own && strings.HasPrefix(line, "c") && strings.Contains(strings.ToLower(line[1:]), "codex") {
			return "occupied"
		}
	}
	return "available"
}
