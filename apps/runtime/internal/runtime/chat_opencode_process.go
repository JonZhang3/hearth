package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeHostKey identifies a shared server. Which Skills it denies is fixed
// at launch and can differ between Worktrees, so a different list needs a
// server of its own. Turns on the previous one finish there undisturbed.
// A role with Skills of its own has its own servers too.
type openCodeHostKey struct{ instance, storage, credentials, skills, hearthmate string }
type openCodeHosts struct {
	mu     sync.Mutex
	hosts  map[openCodeHostKey]*openCodeHost
	closed bool
	// Remember project-owned names across host replacements to avoid alias churn between Worktrees.
	reserved map[openCodeHostKey]mcpEntries
}
type openCodeHost struct {
	cancel      context.CancelFunc
	ready, done chan struct{}
	fingerprint string
	skills      string // The launchRevision it started under.
	projects    map[string]*openCodeProject
	users       int
	wasRevoked  bool
	retiring    bool
	idle        *time.Timer
	connect     func(string) openCodeConnection
	binary      string // The installation it started from.
	stage       atomic.Pointer[string]
	launch      mcpLaunch
	err         error
}

// A project lease covers every operation that could observe its configuration.
type openCodeProject struct {
	directory  string
	aliases    bool
	stamp      string
	users      int
	drained    chan struct{}
	refreshing chan struct{}
	verified   bool
}

// An OAuth refresh changes token bytes without changing the signed-in identity.
// Unknown credential formats retain their full content in the digest.
func openCodeAuthIdentity(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var auth map[string]json.RawMessage
	if json.Unmarshal(raw, &auth) == nil {
		for k, entry := range auth {
			var a struct{ Type, AccountID string }
			if json.Unmarshal(entry, &a) == nil && a.Type == "oauth" && a.AccountID != "" {
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(entry, &fields)
				for _, name := range []string{"access", "refresh", "expires"} {
					delete(fields, name)
				}
				auth[k], _ = json.Marshal(fields)
			}
		}
		raw, _ = json.Marshal(auth)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// OpenCode creates a schema-only user config on first use. That write does
// not change any launch settings and must not retire a busy server.
func openCodeSettingsStamp(path string) string {
	if path == "" {
		return ""
	}
	doc, err := readMcpDocument(path, "mcp", true)
	if err != nil {
		return fileStamp(path)
	}
	var fields map[string]json.RawMessage
	if len(doc.raw) == 0 {
		return ""
	}
	if json.Unmarshal(maskMcpJSONC(doc.raw), &fields) == nil {
		delete(fields, "$schema")
		if len(fields) == 0 {
			return ""
		}
		raw, _ := json.Marshal(fields)
		return fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return fileStamp(path)
}

func openCodeProjectStamp(cwd string) string {
	var stamps []string
	// OpenCode discovers project configuration from parent directories as well.
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		for _, name := range []string{"opencode.json", "opencode.jsonc", ".opencode", ".opencode/opencode.json", ".opencode/opencode.jsonc"} {
			stamps = append(stamps, fileStamp(filepath.Join(dir, name)))
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			break
		}
	}
	return strings.Join(stamps, "/")
}

// A prewarm or history query can arrive with settings resolved just before
// removal. Check the registry under the pool admission lock before starting it.
func (state *ProviderRegistryState) permitsOpenCodeHost(cfg c.ProviderInstanceConfig) bool {
	if state == nil {
		return true
	}
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	current, ok := state.configs[cfg.InstanceID]
	slot := state.probes.slots[cfg.InstanceID]
	return ok && current.Enabled && current.Kind == "opencode" && current.ServerURL == nil &&
		current.BinaryPath == cfg.BinaryPath && slices.Equal(current.LaunchArgs, cfg.LaunchArgs) &&
		slices.Equal(current.EnvironmentVariables, cfg.EnvironmentVariables) &&
		(slot == nil || slot.adapterGeneration == 0 || slot.authority != nil)
}

func (s *ChatService) openCodeWorktree(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) (openCodeConnection, func(), error) {
	return s.acquireOpenCodeWorktree(ctx, cfg, cwd, env, nil)
}

// A turn retains the original host lifetime so a broken connection cannot
// transfer an in-flight session to another process.
func (s *ChatService) acquireOpenCodeWorktree(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, hostDone *<-chan struct{}) (openCodeConnection, func(), error) {
	if cfg.ServerURL != nil || s == nil {
		return openCodeWorktree(ctx, cfg, cwd, env)
	}
	home := env["HOME"]
	if home == "" {
		home = env["USERPROFILE"]
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return openCodeConnection{}, nil, err
		}
	}
	// Preserve relative launch inputs while starting the shared child from home.
	original := cfg
	if !filepath.IsAbs(cfg.BinaryPath) && strings.ContainsAny(cfg.BinaryPath, `/\`) {
		cfg.BinaryPath = filepath.Join(cwd, cfg.BinaryPath)
	}
	env = maps.Clone(env)
	for _, name := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR"} {
		if path := env[name]; path != "" && !filepath.IsAbs(path) {
			env[name] = ExpandProviderHome(path, home, cwd)
		}
	}
	if path, ok := env["PATH"]; ok {
		entries := filepath.SplitList(path)
		for i, entry := range entries {
			if !filepath.IsAbs(entry) {
				entries[i] = filepath.Join(cwd, entry)
			}
		}
		env["PATH"] = strings.Join(entries, string(os.PathListSeparator))
	}
	if s.hooks != nil {
		// Commands of a shared server learn their Chat's session from the
		// plugin, which reports no activity without a Terminal's token.
		// Chats work without the plugin: a server that cannot have it, as
		// its version is unknown or its file cannot be written, starts
		// without it rather than not at all.
		v2, err := openCodeVersion2Known(ctx, cfg, home, env)
		if err == nil {
			err = s.hooks.attachOpenCode(env, v2)
		}
		if err != nil {
			log.Printf("OpenCode session plugin skipped: %v", err)
		}
	}
	data := env["XDG_DATA_HOME"]
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	// A credential is identified by where it comes from, configured or
	// inherited, not by its value: a new value drains the old process.
	configured := map[string]bool{}
	for _, variable := range cfg.EnvironmentVariables {
		configured[variable.Name] = true
	}
	credentials := map[string]bool{}
	for name := range env {
		if strings.HasSuffix(name, "_API_KEY") || strings.HasSuffix(name, "_ACCESS_TOKEN") || name == "OPENCODE_AUTH_CONTENT" {
			credentials[name] = configured[name]
		}
	}
	sources, _ := json.Marshal(credentials)
	key := openCodeHostKey{instance: cfg.InstanceID, storage: canonicalProjectPath(filepath.Join(data, "opencode")), credentials: fmt.Sprintf("%x", sha256.Sum256(sources))}
	dir := hookTarget("opencode", env, home, home).Directory
	defaultDir := filepath.Join(home, ".config", "opencode")
	if xdg := env["XDG_CONFIG_HOME"]; filepath.IsAbs(xdg) {
		defaultDir = filepath.Join(xdg, "opencode")
	}
	configFiles := []string{env["OPENCODE_CONFIG"]}
	for _, directory := range slices.Compact([]string{defaultDir, dir}) {
		for _, file := range []string{"config.json", "opencode.json", "opencode.jsonc"} {
			configFiles = append(configFiles, filepath.Join(directory, file))
		}
	}
	launch := c.ProviderInstanceConfig{InstanceID: cfg.InstanceID, Kind: cfg.Kind, BinaryPath: cfg.BinaryPath, LaunchArgs: cfg.LaunchArgs}
	identityEnv := env
	if auth, ok := env["OPENCODE_AUTH_CONTENT"]; ok {
		identityEnv = maps.Clone(env)
		identityEnv["OPENCODE_AUTH_CONTENT"] = openCodeAuthIdentity([]byte(auth))
	}
	pool := &s.openCodeHosts
	for {
		binary := openCodeBinaryStamp(cfg.BinaryPath, home, env)
		revision := s.skills.launchRevision(cfg.Hearthmate)
		denied, err := s.skills.openCodeDenied(ctx, cfg, cwd, env)
		if err != nil {
			return openCodeConnection{}, nil, err
		}
		key.skills, key.hearthmate = denied.key(), denied.hearthmate
		servers := s.mcp.hearthmateRevision(cfg.Hearthmate)
		if servers != "" {
			key.hearthmate = cfg.Hearthmate
		}
		auth, err := os.ReadFile(filepath.Join(key.storage, "auth.json"))
		if err != nil && !os.IsNotExist(err) {
			return openCodeConnection{}, nil, err
		}
		fp := s.providerLaunchFingerprint(launch, home, identityEnv) + ":" + openCodeAuthIdentity(auth) + ":" + servers
		for _, path := range configFiles {
			fp += ":" + openCodeSettingsStamp(path)
		}
		pool.mu.Lock()
		if pool.closed || ctx.Err() != nil {
			pool.mu.Unlock()
			if ctx.Err() != nil {
				return openCodeConnection{}, nil, ctx.Err()
			}
			return openCodeConnection{}, nil, errors.New("Runtime is shutting down")
		}
		if !s.registry.permitsOpenCodeHost(original) {
			pool.mu.Unlock()
			return openCodeConnection{}, nil, errors.New("OpenCode configuration is no longer active")
		}
		h := pool.hosts[key]
		if h == nil {
			hostCtx, cancel := context.WithCancel(context.Background())
			h = &openCodeHost{cancel: cancel, ready: make(chan struct{}), done: make(chan struct{}), fingerprint: fp, binary: binary, projects: map[string]*openCodeProject{}}
			if pool.hosts == nil {
				pool.hosts = map[openCodeHostKey]*openCodeHost{}
			}
			h.skills = revision
			pool.retireOldSkills(key, revision)
			pool.hosts[key] = h
			go s.runOpenCodeHost(hostCtx, key, h, cfg, home, env, denied, maps.Clone(pool.reserved[key]))
		}
		// A replaced installation waits for the turns on the server it left.
		if h.fingerprint != fp || h.binary != binary && h.users == 0 {
			h.retiring = true
		}
		// The first start of OpenCode can take too long to add plugins. The next
		// turn tries again, unless another one still uses the server.
		if hostDone != nil && h.users == 0 && h.lacksPlugins() {
			h.retiring = true
		}
		if h.retiring {
			if h.users == 0 {
				h.cancel()
			}
			pool.mu.Unlock()
			select {
			case <-ctx.Done():
				return openCodeConnection{}, nil, ctx.Err()
			case <-h.done:
			}
			if h.wasRevoked {
				return openCodeConnection{}, nil, errors.New("OpenCode instance was revoked")
			}
			continue
		}

		pool.retain(h)
		pool.mu.Unlock()
		release := sync.OnceFunc(func() { pool.release(h) })
		select {
		case <-h.ready:
		default:
			reportChatTurnStage(ctx, c.ChatTurnStageLaunching)
		}
		if err := h.waitReady(ctx); err != nil {
			release()
			return openCodeConnection{}, nil, err
		}
		reportChatTurnStage(ctx, "")
		if h.err != nil {
			release()
			return openCodeConnection{}, nil, h.err
		}
		if ctx.Err() != nil {
			release()
			return openCodeConnection{}, nil, ctx.Err()
		}
		conn := h.connect(cwd)
		conn.withoutPlugins = h.launch.withoutPlugins && s.mcp.hasPlugins()
		drop, err := pool.projectLease(ctx, key, h, cfg, cwd, env, conn)
		if err != nil {
			release()
			if errors.Is(err, errOpenCodeReload) {
				continue
			}
			return openCodeConnection{}, nil, err
		}
		reportChatTurnStage(ctx, "")
		if hostDone != nil {
			*hostDone = h.done
		}
		return conn, sync.OnceFunc(func() { drop(); release() }), nil
	}
}

// openCodeBinaryStamp changes when another version is installed.
func openCodeBinaryStamp(binary, cwd string, env map[string]string) string {
	found, err := providers.ResolveExecutable(binary, cwd, probeEnvironmentEntries(env))
	if err != nil {
		return ""
	}
	return found.RealPath + ":" + fileStamp(found.RealPath)
}

// waitReady waits for the server to take requests and shows what it is at.
func (h *openCodeHost) waitReady(ctx context.Context) error {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		if stage := h.stage.Load(); stage != nil {
			reportChatTurnStage(ctx, *stage)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.ready:
			return nil
		case <-tick.C:
		}
	}
}

var errOpenCodeReload = errors.New("OpenCode project requires a new server")

func (pool *openCodeHosts) projectLease(ctx context.Context, hostKey openCodeHostKey, h *openCodeHost, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, conn openCodeConnection) (func(), error) {
	key := canonicalProjectPath(cwd)
	for {
		stamp := openCodeProjectStamp(cwd)
		pool.mu.Lock()
		if h.wasRevoked {
			pool.mu.Unlock()
			return nil, errors.New("OpenCode instance was revoked")
		}
		project := h.projects[key]
		if project == nil {
			project = &openCodeProject{stamp: stamp, directory: cwd}
			h.projects[key] = project
		} else if project.directory != cwd {
			project.aliases = true
		}
		refresh := project.stamp != stamp
		waiting := project.refreshing
		loading := waiting != nil // by another caller, such as the prewarm
		if waiting == nil && refresh && project.users > 0 {
			waiting = project.drained
		}
		if waiting != nil {
			pool.mu.Unlock()
			if loading {
				reportChatTurnStage(ctx, c.ChatTurnStageLoading)
			}
			select {
			case <-waiting:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-h.done:
				return nil, errors.New("OpenCode server stopped")
			}
		}
		if refresh || !project.verified {
			// OpenCode may cache two spellings of one directory separately.
			// A host restart invalidates both without changing the caller's directory.
			if refresh && project.aliases && !conn.v2 {
				h.retiring = true
				pool.mu.Unlock()
				return nil, errOpenCodeReload
			}
			project.refreshing = make(chan struct{})
			pool.mu.Unlock()
			var err error
			// 2.x follows its configuration files by itself.
			if refresh && !conn.v2 {
				var disposed bool
				_, err = conn.request(ctx, "POST", "/instance/dispose", nil, &disposed)
				if err != nil || !disposed {
					err = errOpenCodeReload
				}
			}
			var names mcpEntries
			if err == nil {
				reportChatTurnStage(ctx, c.ChatTurnStageLoading)
				if err = conn.loadProject(ctx); err == nil {
					names, err = h.verifyProject(ctx, cfg, cwd, env, conn)
				}
			}
			pool.mu.Lock()
			if len(names) > 0 && !h.wasRevoked {
				if pool.reserved == nil {
					pool.reserved = make(map[openCodeHostKey]mcpEntries)
				}
				if pool.reserved[hostKey] == nil {
					pool.reserved[hostKey] = make(mcpEntries)
				}
				maps.Copy(pool.reserved[hostKey], names)
			}
			close(project.refreshing)
			project.refreshing = nil
			if err != nil {
				if errors.Is(err, errOpenCodeReload) {
					h.retiring = true
				}
				pool.mu.Unlock()
				return nil, err
			}
			project.stamp = stamp
			project.verified = true
		}
		if h.wasRevoked {
			pool.mu.Unlock()
			return nil, errors.New("OpenCode instance was revoked")
		}
		if project.users == 0 {
			project.drained = make(chan struct{})
		}
		project.users++
		pool.mu.Unlock()
		return func() {
			pool.mu.Lock()
			defer pool.mu.Unlock()
			project.users--
			if project.users == 0 {
				close(project.drained)
			}
		}, nil
	}
}

func (h *openCodeHost) verifyProject(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, conn openCodeConnection) (mcpEntries, error) {
	if len(h.launch.expected) == 0 {
		return nil, nil
	}
	var names mcpEntries
	var err error
	if conn.v2 {
		names = openCode2Servers(mcpFirst(env["HOME"], cwd), cwd, env)
		// A server the launch did not know is still on. Only a new launch can
		// replace it with the managed one.
		for _, name := range h.launch.managed {
			if _, known := h.launch.expected[name]; names[name] != nil && !known {
				return names, errOpenCodeReload
			}
		}
	} else if names, err = mcpLaunchServers(ctx, cfg, cwd, env, cfg.LaunchArgs); err != nil {
		return nil, err
	}
	// A project can have its own server for the service of a plugin.
	for _, service := range h.launch.services {
		for _, name := range ownServiceServers(names, service) {
			if _, known := h.launch.expected[name]; !known {
				return names, errOpenCodeReload
			}
		}
	}
	for alias, endpoint := range h.launch.expected {
		if endpoint.address != "" && names[alias] != nil {
			return names, errOpenCodeReload
		}
	}
	if conn.v2 {
		servers, err := conn.configuredServers(ctx)
		if err != nil {
			return nil, err
		}
		return names, h.launch.verifyEndpoints(servers)
	}
	var effective struct{ MCP mcpEntries }
	if _, err = conn.request(ctx, "GET", "/config", nil, &effective); err != nil {
		return nil, err
	}
	return names, h.launch.verifyEndpoints(effective.MCP)
}

// retireOldSkills ends the unused servers that key's replaces since Skills were
// turned on or off. It runs under the pool lock.
func (pool *openCodeHosts) retireOldSkills(key openCodeHostKey, revision string) {
	for other, h := range pool.hosts {
		other.skills = key.skills
		if other == key && h.skills != revision && h.users == 0 && !h.retiring {
			h.retiring = true
			h.cancel()
		}
	}
}

// lacksPlugins reports whether the server runs without the tools of plugins.
func (h *openCodeHost) lacksPlugins() bool {
	select {
	case <-h.ready:
		return h.launch.withoutPlugins
	default:
		return false // The launch is still being prepared.
	}
}

// retain runs under the pool lock, including when an idle callback is already queued.
func (pool *openCodeHosts) retain(h *openCodeHost) {
	h.users++
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
}

func (pool *openCodeHosts) release(h *openCodeHost) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	h.users--
	if h.users != 0 {
		return
	}
	if h.retiring {
		h.cancel()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(codexHostIdleTTL, func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		if h.users == 0 && h.idle == timer && !h.retiring {
			h.retiring = true
			h.cancel()
		}
	})
	h.idle = timer
}

// Keep ownership until the child is reaped and the proxy bindings are gone.
func (s *ChatService) runOpenCodeHost(ctx context.Context, key openCodeHostKey, h *openCodeHost, cfg c.ProviderInstanceConfig, home string, env map[string]string, denied openCodeSkillRules, reserved mcpEntries) {
	pool := &s.openCodeHosts
	defer func() {
		pool.mu.Lock()
		h.retiring = true
		if h.idle != nil {
			h.idle.Stop()
		}
		delete(pool.hosts, key)
		close(h.done)
		pool.mu.Unlock()
		h.cancel()
	}()
	env = maps.Clone(env)
	if env == nil {
		env = map[string]string{}
	}
	h.launch, h.err = s.mcp.prepareLaunchScoped(ctx, cfg, home, env, cfg.LaunchArgs, reserved, mcpLaunchScope{sharedProvider: true}, nil)
	var closeServer func()
	var exited <-chan struct{}
	if h.err == nil {
		defer h.launch.cleanup()
		h.err = applyOpenCodeSkills(denied, env, h.launch.openCode2)
	}
	if h.err == nil {
		cfg.LaunchArgs = h.launch.arguments
		h.connect, closeServer, h.err = startOpenCodeWorktree(ctx, cfg, home, env, func(pid int, end <-chan struct{}) func() {
			exited = end
			ownProviderPIDs.Store(pid, struct{}{})
			recordKeptServer(pid)
			release := s.resources.observeProcess("", "chat", cfg.DisplayName, func() int { return pid })
			return func() {
				release()
				ownProviderPIDs.Delete(pid)
				forgetKeptServer(pid)
			}
		}, func(stage string) { h.stage.Store(&stage) })
	}
	close(h.ready)
	if h.err != nil {
		return
	}
	defer closeServer()
	select {
	case <-ctx.Done():
	case <-exited:
	}
}

func (pool *openCodeHosts) stop(instance string) {
	pool.mu.Lock()
	if instance == "" {
		pool.closed = true
	}
	for key := range pool.reserved {
		if instance == "" || key.instance == instance {
			delete(pool.reserved, key)
		}
	}
	var waiting []<-chan struct{}
	for key, h := range pool.hosts {
		if instance == "" || key.instance == instance {
			h.retiring = true
			h.wasRevoked = true
			h.cancel()
			waiting = append(waiting, h.done)
		}
	}
	pool.mu.Unlock()
	for _, done := range waiting {
		<-done
	}
}

func (s *ChatService) prewarmOpenCode(t *chatLaunchTarget) {
	if t.config.ServerURL != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, release, err := s.openCodeWorktree(ctx, t.config, t.worktree.Path, t.env)
	if err == nil {
		release()
	}
}
