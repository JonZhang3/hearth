package runtime

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
)

type claudeStateFileSignature struct {
	exists         bool
	size, modified int64
}
type claudeStateSignature struct{ shared, managed claudeStateFileSignature }

// ClaudeAccountConfig prepares a managed Claude account's configuration
// directory: it links the shared configuration and copies the shared choices
// from Claude's state file into the account's own. Identity files and
// credentials stay owned by each managed account. The account service resolves
// shared paths and verifies managed ownership before calling it.
type ClaudeAccountConfig struct {
	mu         sync.Mutex
	signatures map[string]claudeStateSignature
}

func NewClaudeAccountConfig() *ClaudeAccountConfig {
	return &ClaudeAccountConfig{signatures: map[string]claudeStateSignature{}}
}

// claudeConversationDirectories hold one entry per conversation, so every
// account resumes the conversations the others started.
var claudeConversationDirectories = []string{"projects", "session-env", "file-history", "shell-snapshots", "todos", "paste-cache", "tasks", "plans", "transcripts"}

// claudeRuntimeEntries belong to the configuration directory that wrote them:
// sign-ins, backups of the state file, the registry of running sessions and
// their daemons, caches and telemetry. Shared, an account would restore
// another one's identity or see its running processes.
var claudeRuntimeEntries = map[string]bool{}

func init() {
	for _, name := range []string{
		".credentials.json", ".claude.json", ".claude.json.backup", ".config.json", ".session_ingress_token", "hfi-auth.json",
		"active-time.json", "antproto.json", "api-dumps", "backups", "bridge-spawn", "cache", "ccr", "ccr-home-seed.json", "chrome",
		"computer-use.lock", "daemon", "debug", "downloads", "dump-prompts", "feedback", "feedback-bundles", "file-transfers",
		"gh-pr-status-cache.json", "ide", "image-cache", "jobs", "local", "local-settings", "logs", "loop.md", "mcp-discovery-cache",
		"mcp-needs-auth-cache.json", "mcp-skill-archives", "policy-limits.json", "project-settings", "remote", "remote-control",
		"remote-settings.json", "scratch", "seed-admin", "server-sessions.json", "server.lock", "sessions", "shares", "startup-perf",
		"state", "stats-cache.json", "statsig", "storage-v2", "systemd", "teams", "telemetry", "traces", "uploads", "usage-data",
	} {
		claudeRuntimeEntries[name] = true
	}
}

// claudeSavedCopy matches backups and interrupted writes, which can hold an
// earlier sign-in.
var claudeSavedCopy = regexp.MustCompile(`\.(bak|backup|orig|old)\d*([-_ ~][^.]*)?(\.[\d\-_:tz]+)*$|\.tmp$|~$|\.tmp\.([0-9a-f]{8}|\d+\.[0-9a-f]{12})$|\.json\.(bak|backup|orig|old)\d*(\.[^.]+)*$`)

// claudeAccountHome keeps a Claude account's sign-in, state file and runtime
// entries in the account's directory and links the rest: settings, memory,
// skills, plugins and conversations.
var claudeAccountHome = accountHome{
	provider: "Claude",
	signIn:   ".credentials.json",
	private: func(name string) bool {
		lower := strings.ToLower(name)
		return strings.HasPrefix(lower, ".") || strings.HasPrefix(lower, "daemon") || strings.HasPrefix(lower, "agent-memory") || claudeRuntimeEntries[lower] || claudeSavedCopy.MatchString(lower)
	},
	created: claudeConversationDirectories,
	merged:  claudeConversationDirectories,
}

func (s *ClaudeAccountConfig) Prepare(sharedConfig, sharedState, managedConfig string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := claudeAccountHome.materialize(sharedConfig, managedConfig); err != nil {
		return err
	}
	managedState := filepath.Join(managedConfig, ".claude.json")
	signature, err := claudeAccountSignature(sharedState, managedState)
	if err != nil {
		return err
	}
	if previous, ok := s.signatures[managedState]; ok && previous == signature {
		return nil
	}
	if err := writeClaudeAccountSharedState(sharedState, managedState); err != nil {
		return err
	}
	signature, err = claudeAccountSignature(sharedState, managedState)
	if err != nil {
		return err
	}
	s.signatures[managedState] = signature
	return nil
}
func claudeAccountSignature(shared, managed string) (claudeStateSignature, error) {
	var signature claudeStateSignature
	for i, path := range []string{shared, managed} {
		info, err := accountOptionalStat(path, false)
		if err != nil {
			return signature, err
		}
		var value claudeStateFileSignature
		if info != nil {
			value = claudeStateFileSignature{true, info.Size(), info.ModTime().UnixNano()}
		}
		if i == 0 {
			signature.shared = value
		} else {
			signature.managed = value
		}
	}
	return signature, nil
}
func readClaudeStateObject(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

// claudeSharedPreferences are the person's own choices in Claude's state file.
// An account starts with them and keeps the ones it changes. Everything else in it belongs to the account.
var claudeSharedPreferences = []string{
	"installMethod", "autoUpdates", "autoUpdatesProtectedForNative", "theme", "verbose", "preferredNotifChannel",
	"shiftEnterKeyBindingInstalled", "editorMode", "hasUsedBackslashReturn", "autoCompactEnabled", "autoScrollEnabled",
	"showTurnDuration", "externalEditorContext", "showMessageTimestamps", "diffTool", "todoFeatureEnabled", "showExpandedTodos",
	"briefTranscript", "diffSidebarOpen", "messageIdleNotifThresholdMs", "autoConnectIde", "autoInstallIdeExtension",
	"fileCheckpointingEnabled", "terminalProgressBarEnabled", "showStatusInTerminalTab", "taskCompleteNotifEnabled",
	"inputNeededNotifEnabled", "agentPushNotifEnabled", "respectGitignore", "claudeInChromeDefaultEnabled",
	"hasCompletedClaudeInChromeOnboarding", "lspRecommendationDisabled", "lspRecommendationNeverPlugins", "copyFullResponse",
	"copyOnSelect", "leftArrowOpensAgents", "defaultToAgentsView", "prStatusFooterEnabled", "favoritePlugins",
	"preferTmuxOverIterm2", "bypassPermissionsModeAccepted",
}

func writeClaudeAccountSharedState(sharedPath, managedPath string) error {
	shared, current := readClaudeStateObject(sharedPath), readClaudeStateObject(managedPath)
	if shared == nil && current == nil {
		return nil
	}
	next := map[string]any{}
	for key, value := range current {
		next[key] = value
	}
	for _, key := range claudeSharedPreferences {
		// One the account already has may be its own choice.
		if _, own := current[key]; own {
			continue
		}
		if value, ok := shared[key]; ok {
			next[key] = value
		}
	}
	// Without it Claude greets the account with its first-run setup. An
	// account that ran its own keeps its answer.
	if _, own := current["hasCompletedOnboarding"]; !own && shared["hasCompletedOnboarding"] == true {
		next["hasCompletedOnboarding"] = true
	}
	if value, ok := shared["mcpServers"]; ok {
		next["mcpServers"] = value
	} else {
		delete(next, "mcpServers")
	}
	if sharedProjects, ok := shared["projects"].(map[string]any); ok {
		projects := map[string]any{}
		if currentProjects, ok := next["projects"].(map[string]any); ok {
			for key, value := range currentProjects {
				projects[key] = value
			}
		}
		for path, value := range sharedProjects {
			sharedProject, ok := value.(map[string]any)
			if !ok {
				continue
			}
			project := map[string]any{}
			if currentProject, ok := projects[path].(map[string]any); ok {
				for key, value := range currentProject {
					project[key] = value
				}
			}
			trusted := project["hasTrustDialogAccepted"] == true
			for _, key := range []string{"allowedTools", "mcpServers", "enabledMcpjsonServers", "disabledMcpjsonServers", "mcpContextUris", "hasClaudeMdExternalIncludesApproved", "hasTrustDialogAccepted"} {
				if value, ok := sharedProject[key]; ok {
					project[key] = value
				}
			}
			if trusted {
				// A folder the account trusted stays trusted.
				project["hasTrustDialogAccepted"] = true
			}
			projects[path] = project
		}
		next["projects"] = projects
	}
	if current != nil && reflect.DeepEqual(current, next) {
		return nil
	}
	var content bytes.Buffer
	encoder := json.NewEncoder(&content)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(next); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(managedPath), filepath.Base(managedPath)+".*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	data := bytes.TrimSuffix(content.Bytes(), []byte("\n"))
	_, writeErr := temporary.Write(data)
	closeErr := temporary.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temporaryPath, managedPath)
}
