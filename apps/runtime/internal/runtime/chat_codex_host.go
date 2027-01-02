package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexHostIdleTTL ends an app-server no Chat has used for this long. Its
// threads load again in the next one.
const codexHostIdleTTL = time.Hour

// codexThreadIdleTTL unloads a Chat's thread from its app-server after this
// long without use, so an app-server serving many Chats holds only the
// recent ones. The next Turn loads it again.
const codexThreadIdleTTL = 10 * time.Minute

// codexLoadedThread is a thread an app-server holds for a Chat.
type codexLoadedThread struct {
	browser browserToolSource
	cleanup func() // Releases the resources its MCP servers use.
	used    time.Time
	idle    *time.Timer
	// rollout is the thread's transcript, and written its size and time when
	// this app-server last finished with it. A different stamp later means
	// another Codex client continued the conversation meanwhile.
	rollout, written string
	// settings stamps config.toml as the thread loaded it. Codex reads its
	// settings when it loads a thread, so a change needs a reload.
	settings string
	// launched is the hearthmateRevision the thread loaded with, for the role hearthmate.
	launched, hearthmate string
	// standardTier is the service tier of the thread's turns without Fast.
	standardTier string
}

// codexHostKey is the account an app-server signs in with. Chats of one
// account share it; each Chat's thread carries its own Worktree and settings.
type codexHostKey struct{ instance, account string }

// codexHost is one shared Codex app-server and the threads it has loaded.
// A loaded thread has exactly one writer, so every operation on a Chat's
// thread must go through the app-server that loaded it.
type codexHost struct {
	key         codexHostKey
	host        *codex.Host
	fingerprint string

	mu        sync.Mutex
	loaded    map[string]*codexLoadedThread
	unloading map[string]chan struct{} // Threads being unloaded now.
	loading   map[string]chan struct{} // Threads being loaded now.
	threadTTL time.Duration
	users     int  // Turns and other operations holding the app-server.
	stale     bool // Its launch settings changed; it ends once unused.
	closing   bool // It is ending; no new operation may use it.
	drained   chan struct{}
	idle      *time.Timer
	hosts     *codexHosts
	home      string // CODEX_HOME, which holds config.toml and the rollouts.
	skills    *SkillCatalog
	mcp       *McpSettings

	// skillRoots are the folders with the Skills of plugins that the app-server
	// knows. skillsMu is held while that changes.
	skillsMu   sync.Mutex
	skillRoots []string
}

// shareSkills tells the app-server which Skills plugins bring, before a thread
// loads. A Codex that does not know the request still finds them in its home,
// as they were when it started.
func (h *codexHost) shareSkills(ctx context.Context) {
	if h.skills == nil || h.skills.services == nil {
		return
	}
	h.skillsMu.Lock()
	defer h.skillsMu.Unlock()
	roots := h.skills.services.codexSkillRoots(ctx)
	if slices.Equal(roots, h.skillRoots) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := h.host.Client().Request(ctx, "skills/extraRoots/set", map[string]any{"extraRoots": roots}, nil); err != nil {
		log.Printf("Give Codex the Skills of plugins: %v", codexRequestError("skills/extraRoots/set", err))
		if ctx.Err() != nil {
			return // Try again with the next thread.
		}
	}
	h.skillRoots = roots
}

// codexHosts holds the app-servers this Runtime runs, one per account.
type codexHosts struct {
	mu       sync.Mutex
	hosts    map[codexHostKey]*codexHost
	starting map[codexHostKey]chan struct{} // Accounts whose app-server is starting.
	closed   bool
}

// working returns the app-server where sub-agents of a Chat's thread work.
func (hosts *codexHosts) working(thread string) *codex.Host {
	hosts.mu.Lock()
	defer hosts.mu.Unlock()
	for _, host := range hosts.hosts {
		if host.host.Working(thread) {
			return host.host
		}
	}
	return nil
}

// codexHostLaunch is what an app-server for an account reads at launch.
type codexHostLaunch struct {
	config       c.ProviderInstanceConfig
	usageConfig  c.ProviderInstanceConfig
	usageAccount *string
	env          map[string]string
	home         string
}

// acquireCodexHost returns the account's app-server for one operation, which
// must call release when done. Changed launch settings retire the current
// app-server: new operations wait until its running ones finish, so no Turn
// is cut off and no thread is loaded by two app-servers at once.
func (service *ChatService) acquireCodexHost(ctx context.Context, launch codexHostLaunch) (*codexHost, error) {
	var account string
	if launch.usageAccount != nil {
		account = *launch.usageAccount
	}
	key := codexHostKey{launch.config.InstanceID, account}
	fingerprint := service.codexLaunchFingerprint(launch.config, launch.home, launch.env, launch.home)
	hosts := &service.codexHosts
	for {
		hosts.mu.Lock()
		if hosts.closed {
			hosts.mu.Unlock()
			return nil, errors.New("Runtime is shutting down")
		}
		if hosts.hosts == nil {
			hosts.hosts = map[codexHostKey]*codexHost{}
		}
		current := hosts.hosts[key]
		if current != nil {
			select {
			case <-current.host.Done():
				delete(hosts.hosts, key)
				current = nil
			default:
			}
		}
		if current != nil && current.fingerprint != fingerprint {
			current.mu.Lock()
			current.stale = true
			drained, busy := current.drained, current.users > 0
			current.mu.Unlock()
			if busy {
				hosts.mu.Unlock()
				// The changed settings start the service again once it drains.
				reportChatTurnStage(ctx, c.ChatTurnStageLaunching)
				select {
				case <-drained:
					continue
				case <-current.host.Done():
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			delete(hosts.hosts, key)
			current.host.Close()
			current = nil
		}
		if current == nil {
			// Start it without holding every account's operations: others
			// wanting this account wait for the start, the rest carry on.
			if starting := hosts.starting[key]; starting != nil {
				hosts.mu.Unlock()
				reportChatTurnStage(ctx, c.ChatTurnStageLaunching)
				select {
				case <-starting:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if hosts.starting == nil {
				hosts.starting = map[codexHostKey]chan struct{}{}
			}
			starting := make(chan struct{})
			hosts.starting[key] = starting
			hosts.mu.Unlock()
			reportChatTurnStage(ctx, c.ChatTurnStageLaunching)
			started, err := service.startCodexHost(ctx, key, fingerprint, launch)
			hosts.mu.Lock()
			delete(hosts.starting, key)
			close(starting)
			if err == nil && hosts.closed {
				started.host.Close()
				err = errors.New("Runtime is shutting down")
			}
			if err != nil {
				hosts.mu.Unlock()
				return nil, err
			}
			hosts.hosts[key] = started
			current = started
		}
		current.mu.Lock()
		current.users++
		if current.idle != nil {
			current.idle.Stop()
		}
		current.mu.Unlock()
		hosts.mu.Unlock()
		return current, nil
	}
}

func (service *ChatService) startCodexHost(ctx context.Context, key codexHostKey, fingerprint string, launch codexHostLaunch) (*codexHost, error) {
	entries := probeEnvironmentEntries(launch.env)
	var client *codex.Client
	err := providers.LaunchProviderProcess(launch.config.BinaryPath, launch.home, entries, func(binary providers.Launch) error {
		return startOwnProvider(func() (pid int, err error) {
			if client, err = codex.Start(binary, launch.home, entries, nil); err == nil {
				pid = client.PID()
			}
			return pid, err
		})
	})
	if err != nil {
		return nil, err
	}
	pid := client.PID()
	start, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stop := context.AfterFunc(start, client.Close)
	err = client.Initialize(start)
	stop()
	if err != nil {
		client.Close()
		ownProviderPIDs.Delete(pid)
		if ctx.Err() != nil {
			return nil, err
		}
		<-client.Done()
		return nil, providerStartFailure(fmt.Errorf("Codex did not start: %w", err), client.Diagnostics())
	}
	h := &codexHost{key: key, host: codex.NewHost(client), fingerprint: fingerprint, loaded: map[string]*codexLoadedThread{}, unloading: map[string]chan struct{}{}, loading: map[string]chan struct{}{}, threadTTL: codexThreadIdleTTL, drained: make(chan struct{}), hosts: &service.codexHosts, home: codexHome(launch.env, launch.home), skills: service.skills, mcp: service.mcp}
	// Chats of several Worktrees share it, so it counts toward Hearth itself.
	label := launch.config.DisplayName
	if label == "" {
		label = "Codex"
	}
	release := service.resources.observeProcess("", "chat", label, client.PID)
	go func() {
		// Account-wide events, such as rate limits, have no thread.
		for message := range h.host.Global() {
			if len(message.ID) > 0 && message.Method != "" {
				replyCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = client.Respond(replyCtx, message.ID, nil, &codex.RPCError{Code: -32601, Message: "Unsupported Hearth global request: " + message.Method})
				cancel()
				continue
			}
			if message.Method == "account/rateLimits/updated" && service.usage != nil {
				service.usage.ingestCodexLimits(launch.usageConfig, launch.usageAccount, message.Params)
			}
		}
	}()
	go func() {
		<-h.host.Done()
		h.unloadAll()
		release()
		ownProviderPIDs.Delete(pid)
		hosts := &service.codexHosts
		hosts.mu.Lock()
		if hosts.hosts[key] == h {
			delete(hosts.hosts, key)
		}
		hosts.mu.Unlock()
	}()
	return h, nil
}

// release ends one operation's use. An unused retired app-server ends now;
// an unused current one ends after codexHostIdleTTL.
func (h *codexHost) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.users--
	if h.users > 0 {
		return
	}
	if h.stale {
		select {
		case <-h.drained:
		default:
			close(h.drained)
		}
		h.closing = true
		h.host.Close()
		return
	}
	if h.idle == nil {
		h.idle = time.AfterFunc(codexHostIdleTTL, h.closeIfIdle)
	} else {
		h.idle.Reset(codexHostIdleTTL)
	}
}

// closeIfIdle ends an app-server no operation has used for codexHostIdleTTL.
// It decides under the same locks acquire takes, so an operation either
// gets the app-server before it is retired or starts a new one.
func (h *codexHost) closeIfIdle() {
	h.hosts.mu.Lock()
	h.mu.Lock()
	idle := h.users == 0 && !h.closing
	if idle {
		h.closing = true
		if h.hosts.hosts[h.key] == h {
			delete(h.hosts.hosts, h.key)
		}
	}
	h.mu.Unlock()
	h.hosts.mu.Unlock()
	if idle {
		h.host.Close()
	}
}

// openCodexThread loads a Chat's thread into host, starting a new one when
// options.ResumeID is empty, with the Chat's own MCP servers and agent tools.
// A thread already loaded there is used as it is, and one another operation is
// loading, such as a prewarm, is used once that finishes.
func (service *ChatService) openCodexThread(ctx context.Context, h *codexHost, launch codexHostLaunch, owner c.ChatThread, options codex.ThreadOptions) (codex.ThreadResult, error) {
	var result codex.ThreadResult
	if options.ResumeID != "" {
		finish, err := h.beginLoad(ctx, options.ResumeID)
		if err != nil {
			return result, err
		}
		if finish == nil {
			result.Thread.ID = options.ResumeID
			return result, nil
		}
		defer finish()
		reportChatTurnStage(ctx, c.ChatTurnStageResuming)
		if err := service.evictCodexThread(ctx, h, options.ResumeID); err != nil {
			return result, err
		}
	} else {
		reportChatTurnStage(ctx, c.ChatTurnStageOpening)
	}
	if options.Ephemeral {
		owner = c.ChatThread{}
	}
	settings := h.readThreadSettings(ctx, options.CWD)
	launched := hearthmateRevision(h.skills, h.mcp, launch.config.Hearthmate)
	mcp, err := service.prepareCodexThreadMCP(ctx, launch, options.CWD, owner, settings)
	if err != nil {
		return result, err
	}
	options.Config = codexThreadConfig(mcp, settings)
	options.DeveloperInstructions = mcp.instructions()
	options.StandardTier = settings.standardTier()
	if options.ResumeID == "" {
		// Codex keeps a thread's tools with it, so only a new one needs them.
		options.Tools = codexAgentTools()
		options.SkillsFolder = service.skills.hearthmateSkillsFolder(launch.config.Hearthmate)
	}
	h.shareSkills(ctx)
	client := h.host.Client()
	result, err = client.OpenThread(ctx, options)
	if err == nil {
		err = mcp.verifyCodexThread(ctx, client, result.Thread.ID, false)
		if err != nil && options.ResumeID == "" {
			// No Chat records a thread or fork it just created, so it
			// would stay behind as an empty Codex conversation.
			h.discard(result.Thread.ID)
		} else if err != nil {
			h.unload(result.Thread.ID)
		}
	}
	if err != nil {
		mcp.cleanup()
		return codex.ThreadResult{}, err
	}
	h.markLoaded(result.Thread.ID, mcp.cleanup, result.Thread.Path, mcp.browserSource, launched, launch.config.Hearthmate, options.StandardTier)
	return result, nil
}

// codexThreadConfig is a thread's own settings in a shared app-server.
func codexThreadConfig(mcp mcpLaunch, settings codexThreadSettings) map[string]any {
	config := maps.Clone(mcp.codexConfig)
	if config == nil {
		config = map[string]any{}
	}
	// Hearth decides when an idle thread unloads. Once it lets go, Codex
	// unloads at once, so the thread never outlives its MCP bindings.
	config["thread_unload_delay_secs"] = 0
	if settings.err == nil && settings.summary == "" {
		// Without summaries a long stretch of reasoning shows nothing at all.
		config["model_reasoning_summary"] = "auto"
	}
	return config
}

// codexThreadSettings is what Hearth needs to know of the user's own Codex
// settings to add its own to a thread without replacing them.
type codexThreadSettings struct {
	servers mcpEntries // MCP servers the settings define.
	summary string     // The reasoning summary they ask for, if any.
	tier    string     // The service tier they ask for, if any.
	err     error
}

// standardTier is the service tier of a Chat without Fast. A tier of the
// user's own, such as a cheaper one, stays in effect, also when it is unknown.
func (settings codexThreadSettings) standardTier() string {
	if settings.err != nil {
		return ""
	}
	switch settings.tier {
	case "", "fast", "priority":
		return "default"
	}
	return settings.tier
}

// readThreadSettings asks the running app-server for the settings in effect in
// cwd. Listing MCP servers with the Codex CLI instead starts a process that
// takes seconds, which every Chat would wait for as its thread loads.
func (h *codexHost) readThreadSettings(ctx context.Context, cwd string) codexThreadSettings {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var reply struct {
		Config *struct {
			Servers mcpEntries `json:"mcp_servers"`
			Summary string     `json:"model_reasoning_summary"`
			Tier    string     `json:"service_tier"`
		} `json:"config"`
	}
	if err := h.host.Client().Request(ctx, "config/read", map[string]any{"cwd": cwd, "includeLayers": false}, &reply); err != nil {
		err = codexRequestError("config/read", err)
		log.Printf("Codex settings are unavailable: %v", err)
		return codexThreadSettings{err: err}
	}
	if reply.Config == nil {
		return codexThreadSettings{err: errors.New("Codex returned no settings")}
	}
	settings := codexThreadSettings{servers: mcpEntries{}, summary: reply.Config.Summary, tier: reply.Config.Tier}
	maps.Copy(settings.servers, reply.Config.Servers)
	return settings
}

// prepareCodexThreadMCP binds the managed MCP servers one thread uses.
func (service *ChatService) prepareCodexThreadMCP(ctx context.Context, launch codexHostLaunch, cwd string, owner c.ChatThread, settings codexThreadSettings) (mcpLaunch, error) {
	names := func() (mcpNativeNames, error) {
		if settings.err != nil {
			return mcpNativeNames{}, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		return mcpNativeNames{configured: settings.servers, plugins: codexPluginServers(codexHome(launch.env, launch.home))}, nil
	}
	if owner.ID != "" {
		return service.prepareNamedAgentLaunch(ctx, launch.config, cwd, maps.Clone(launch.env), nil, owner, names)
	}
	if service.mcp == nil {
		return mcpLaunch{cleanup: func() {}}, nil
	}
	return service.mcp.prepareLaunchScoped(ctx, launch.config, cwd, maps.Clone(launch.env), nil, nil, mcpLaunchScope{}, names)
}

// holds reports whether thread is loaded here, without counting as a use.
func (h *codexHost) holds(thread string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loaded[thread] != nil
}

// evict unloads thread if this app-server holds it, and waits until it has
// let go.
func (h *codexHost) evict(ctx context.Context, thread string) error {
	for {
		h.mu.Lock()
		waiting := h.unloading[thread]
		if waiting == nil {
			waiting = h.loading[thread]
		}
		loaded := h.loaded[thread] != nil
		h.mu.Unlock()
		switch {
		case waiting != nil:
			select {
			case <-waiting:
			case <-h.host.Done():
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		case loaded:
			h.unload(thread)
		default:
			return nil
		}
	}
}

// evictCodexThread takes thread from the instance's other app-servers before
// h loads it: a Chat that moved to another account left it with the previous
// one, and a thread has one writer.
func (service *ChatService) evictCodexThread(ctx context.Context, h *codexHost, thread string) error {
	hosts := &service.codexHosts
	hosts.mu.Lock()
	var others []*codexHost
	for key, other := range hosts.hosts {
		if key.instance == h.key.instance && other != h {
			others = append(others, other)
		}
	}
	hosts.mu.Unlock()
	for _, other := range others {
		if other.host.Owned(thread) {
			return errors.New("This conversation is running on another account.")
		}
		if err := other.evict(ctx, thread); err != nil {
			return err
		}
	}
	return nil
}

// use records a use of thread and reports whether it is still loaded. It
// waits for an unload in progress, after which the thread must load again.
func (h *codexHost) use(ctx context.Context, thread string) (bool, error) {
	for {
		h.mu.Lock()
		if unloading := h.unloading[thread]; unloading != nil {
			h.mu.Unlock()
			select {
			case <-unloading:
				continue
			case <-ctx.Done():
				return false, ctx.Err()
			}
		}
		entry := h.loaded[thread]
		if entry != nil && !h.host.Owned(thread) && h.changedLocked(entry) {
			// Load it again, so its next Turn continues from what is on disk.
			h.mu.Unlock()
			h.unload(thread)
			continue
		}
		if entry != nil {
			h.touchLocked(thread, entry)
		}
		h.mu.Unlock()
		return entry != nil, nil
	}
}

// beginLoad gives one operation at a time the loading of thread. It returns
// nil when the thread is loaded, or else a function to call once the caller
// has loaded it or failed to. Loading a thread twice would leave it with the
// first load's MCP servers, whose endpoints the second load's record releases.
func (h *codexHost) beginLoad(ctx context.Context, thread string) (func(), error) {
	for {
		loaded, err := h.use(ctx, thread)
		if err != nil || loaded {
			return nil, err
		}
		h.mu.Lock()
		if h.loaded[thread] != nil || h.unloading[thread] != nil {
			h.mu.Unlock()
			continue
		}
		loading := h.loading[thread]
		if loading == nil {
			done := make(chan struct{})
			h.loading[thread] = done
			h.mu.Unlock()
			return sync.OnceFunc(func() {
				h.mu.Lock()
				delete(h.loading, thread)
				h.mu.Unlock()
				close(done)
			}), nil
		}
		h.mu.Unlock()
		reportChatTurnStage(ctx, c.ChatTurnStageResuming)
		select {
		case <-loading:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// changedLocked reports whether entry's transcript or settings changed since
// this app-server last had the thread to itself.
func (h *codexHost) changedLocked(entry *codexLoadedThread) bool {
	if entry.settings != codexSettingsStamp(filepath.Join(h.home, "config.toml")) || entry.launched != hearthmateRevision(h.skills, h.mcp, entry.hearthmate) {
		return true
	}
	return entry.rollout != "" && entry.written != fileStamp(entry.rollout)
}

// settle records the thread's transcript as this app-server leaves it, as
// at the end of a Turn, and starts its idle time.
func (h *codexHost) settle(thread string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.loaded[thread]
	if entry == nil {
		return
	}
	if entry.rollout != "" {
		entry.written = fileStamp(entry.rollout)
	}
	h.touchLocked(thread, entry)
	if entry.rollout == "" {
		return
	}
	// Codex may still record things for the Turn just after it ends, such
	// as the thread's name. Take those as this app-server's own unless the
	// thread was used again meanwhile.
	used := entry.used
	time.AfterFunc(codexRolloutSettleDelay, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.loaded[thread] == entry && entry.used.Equal(used) && !h.host.Owned(thread) {
			entry.written = fileStamp(entry.rollout)
		}
	})
}

// codexRolloutSettleDelay is how long after a Turn Codex may still write
// the thread's transcript on its own.
const codexRolloutSettleDelay = 3 * time.Second

// codexSettingsStamp digests config.toml without the [projects] tables, which
// only record trusted folders. Codex adds one whenever a Chat starts in a new
// Worktree, and that must not make every other loaded Chat reload.
func codexSettingsStamp(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var kept []string
	skipping := false
	for line := range strings.SplitSeq(string(raw), "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "[") {
			skipping = strings.HasPrefix(trimmed, "[projects.") || strings.HasPrefix(trimmed, "[projects]")
		}
		if !skipping && strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(kept, "\n")))
	return hex.EncodeToString(sum[:])
}

// fileStamp is a file's modification time and size, or empty if it is gone.
func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", info.ModTime().UnixNano(), info.Size())
}

func (h *codexHost) touchLocked(thread string, entry *codexLoadedThread) {
	entry.used = time.Now()
	if entry.idle == nil {
		entry.idle = time.AfterFunc(h.threadTTL, func() { h.unloadIfIdle(thread) })
	} else {
		entry.idle.Reset(h.threadTTL)
	}
}

// unloadIfIdle unloads thread unless a Turn holds it or it was used since.
func (h *codexHost) unloadIfIdle(thread string) {
	h.mu.Lock()
	entry := h.loaded[thread]
	if entry == nil {
		h.mu.Unlock()
		return
	}
	if wait := h.threadTTL - time.Since(entry.used); wait > 0 || h.host.Owned(thread) {
		entry.idle.Reset(max(wait, h.threadTTL))
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.unload(thread)
}

// markLoaded records thread as loaded here, with the release of its MCP
// resources, its transcript's path as Codex reported it, and the
// hearthmateRevision from before it loaded.
func (h *codexHost) markLoaded(thread string, cleanup func(), rollout string, browser browserToolSource, launched, hearthmate, standardTier string) {
	entry := &codexLoadedThread{browser: browser, cleanup: cleanup, settings: codexSettingsStamp(filepath.Join(h.home, "config.toml")), rollout: rollout, launched: launched, hearthmate: hearthmate, standardTier: standardTier}
	if rollout != "" {
		// A new thread's transcript appears with its first Turn.
		entry.written = fileStamp(rollout)
	}
	h.mu.Lock()
	previous := h.loaded[thread]
	h.loaded[thread] = entry
	h.touchLocked(thread, entry)
	h.mu.Unlock()
	if previous != nil {
		previous.release()
	}
}

func (h *codexHost) browserSource(thread string) browserToolSource {
	h.mu.Lock()
	defer h.mu.Unlock()
	if loaded := h.loaded[thread]; loaded != nil {
		return loaded.browser
	}
	return browserToolSource{}
}

// standardTier is the service tier of thread's turns without Fast.
func (h *codexHost) standardTier(thread string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if loaded := h.loaded[thread]; loaded != nil {
		return loaded.standardTier
	}
	return ""
}

func (entry *codexLoadedThread) release() {
	if entry.idle != nil {
		entry.idle.Stop()
	}
	if entry.cleanup != nil {
		entry.cleanup()
	}
}

// forget records that thread is no longer loaded, as after an archive, and
// releases its MCP resources.
func (h *codexHost) forget(thread string) {
	h.mu.Lock()
	entry := h.loaded[thread]
	delete(h.loaded, thread)
	h.mu.Unlock()
	if entry != nil {
		entry.release()
	}
}

// unload drops a thread from the app-server, as when it has been idle or its
// setup failed, so the next open loads it again with fresh settings. Opens
// of the thread wait until it is gone.
func (h *codexHost) unload(thread string) {
	h.mu.Lock()
	if h.unloading[thread] != nil {
		h.mu.Unlock()
		return
	}
	done := make(chan struct{})
	h.unloading[thread] = done
	entry := h.loaded[thread]
	delete(h.loaded, thread)
	h.mu.Unlock()
	// Codex shuts the thread down after answering. Wait until it has, so a
	// resume right after gets a freshly loaded thread, not the closing one.
	closed, stop := h.host.AwaitClosed(thread)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var reply struct {
		Status string `json:"status"`
	}
	err := h.host.Client().Request(ctx, "thread/unsubscribe", map[string]string{"threadId": thread}, &reply)
	cancel()
	if err == nil && reply.Status == "unsubscribed" {
		select {
		case <-closed:
		case <-h.host.Done():
		case <-time.After(10 * time.Second):
		}
	}
	stop()
	if entry != nil {
		entry.release()
	}
	h.mu.Lock()
	delete(h.unloading, thread)
	h.mu.Unlock()
	close(done)
}

// discard deletes a thread this app-server created for an operation that
// failed before any Chat recorded it.
func (h *codexHost) discard(thread string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.host.Client().Request(ctx, "thread/delete", map[string]string{"threadId": thread}, nil)
	h.forget(thread)
}

func (h *codexHost) unloadAll() {
	h.mu.Lock()
	loaded := h.loaded
	h.loaded = map[string]*codexLoadedThread{}
	h.mu.Unlock()
	for _, entry := range loaded {
		entry.release()
	}
}

// closeCodexHosts ends the app-servers matching match, with their Turns.
func (service *ChatService) closeCodexHosts(match func(codexHostKey) bool) {
	hosts := &service.codexHosts
	hosts.mu.Lock()
	var closing []*codexHost
	for key, h := range hosts.hosts {
		if match(key) {
			delete(hosts.hosts, key)
			closing = append(closing, h)
		}
	}
	hosts.mu.Unlock()
	var wait sync.WaitGroup
	for _, h := range closing {
		wait.Go(h.host.Close)
	}
	wait.Wait()
}

// shutdownCodexHosts ends every app-server and refuses new ones.
func (service *ChatService) shutdownCodexHosts() {
	hosts := &service.codexHosts
	hosts.mu.Lock()
	hosts.closed = true
	hosts.mu.Unlock()
	service.closeCodexHosts(func(codexHostKey) bool { return true })
}

// chatAccount is the account a Chat is frozen to, if any.
func chatAccount(thread c.ChatThread) *string {
	var account *string
	_ = json.Unmarshal(thread.ProviderAccountID, &account)
	return account
}

// runningCodexHost returns the account's app-server for one operation if one
// is running, without starting one or retiring it for changed settings.
// The caller must release it.
func (service *ChatService) runningCodexHost(instance string, account *string) *codexHost {
	key := codexHostKey{instance: instance}
	if account != nil {
		key.account = *account
	}
	hosts := &service.codexHosts
	hosts.mu.Lock()
	defer hosts.mu.Unlock()
	h := hosts.hosts[key]
	if h == nil {
		return nil
	}
	select {
	case <-h.host.Done():
		return nil
	default:
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// A closing app-server is past use. A retired one still running Turns
	// may hold the thread, so a request on it still goes there.
	if h.closing {
		return nil
	}
	h.users++
	if h.idle != nil {
		h.idle.Stop()
	}
	return h
}

// codexThreadCall runs one request on a Chat's thread, such as an archive.
// A running app-server may have the thread loaded and is its only writer,
// so the request goes through it; otherwise a short-lived process suffices.
// Archiving or deleting a thread unloads it.
func (service *ChatService) codexThreadCall(ctx context.Context, cfg c.ProviderInstanceConfig, native *chatNativeSession, env map[string]string, method string) error {
	thread := native.ResumeCursor.ThreadID
	var account *string
	_ = json.Unmarshal(native.ProviderAccountID, &account)
	h := service.runningCodexHost(cfg.InstanceID, account)
	if h == nil {
		return codexThreadRequest(ctx, cfg, native.CWD, env, method, thread)
	}
	defer h.release()
	err := h.host.Client().Request(ctx, method, map[string]string{"threadId": thread}, nil)
	if err == nil && method != "thread/unarchive" {
		h.forget(thread)
	}
	return err
}

// codexLaunchFingerprint covers what a running Codex app-server keeps from
// its launch. It leaves out config.toml, which the app-server reads again for
// each thread it loads and itself writes, as when it trusts a new Worktree.
// Disabled Skills are likewise given to each thread as it loads.
// Of auth.json it covers only who is signed in, since the app-server also
// rewrites the file when it refreshes its tokens.
func (service *ChatService) codexLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	launch := service.providerLaunchFingerprint(config, cwd, env)
	return launch + ":" + codexAuthIdentity(filepath.Join(codexHome(env, home), "auth.json"))
}

// codexAuthIdentity digests the sign-in that auth.json holds, without the
// tokens that change when they are refreshed.
func codexAuthIdentity(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "none"
	}
	var auth struct {
		Mode   string  `json:"auth_mode"`
		APIKey *string `json:"OPENAI_API_KEY"`
		Tokens *struct {
			AccountID string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &auth) != nil {
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:])
	}
	identity := []string{auth.Mode}
	if auth.APIKey != nil {
		identity = append(identity, *auth.APIKey)
	}
	if auth.Tokens != nil {
		identity = append(identity, auth.Tokens.AccountID)
	}
	sum := sha256.Sum256([]byte(strings.Join(identity, "\x00")))
	return hex.EncodeToString(sum[:])
}

// prewarmCodex starts the account's app-server and loads the Chat's thread
// into it, so the next Turn starts without either wait.
func (service *ChatService) prewarmCodex(thread c.ChatThread, target *chatLaunchTarget) {
	native := target.native
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
		host, err := service.acquireCodexHost(ctx, launch)
		if err != nil {
			return
		}
		defer host.release()
		if native == nil || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" {
			return
		}
		_, _ = service.openCodexThread(ctx, host, launch, thread, codex.ThreadOptions{CWD: target.worktree.Path, ResumeID: native.ResumeCursor.ThreadID, RuntimeMode: thread.RuntimeMode, Selection: target.selection})
	}()
}
