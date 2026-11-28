package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexHostIdleTTL ends an app-server no Chat has used for this long. Its
// threads load again in the next one.
const codexHostIdleTTL = 15 * time.Minute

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

	mu sync.Mutex
	// loaded maps each thread this app-server has loaded to the release of
	// the resources its MCP servers use, such as Hearth proxy endpoints.
	loaded  map[string]func()
	users   int  // Turns and other operations holding the app-server.
	stale   bool // Its launch settings changed; it ends once unused.
	drained chan struct{}
	idle    *time.Timer
}

// codexHosts holds the app-servers this Runtime runs, one per account.
type codexHosts struct {
	mu     sync.Mutex
	hosts  map[codexHostKey]*codexHost
	closed bool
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
			started, err := service.startCodexHost(ctx, key, fingerprint, launch)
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
	err := providers.LaunchProviderProcess(launch.config.BinaryPath, launch.home, entries, func(binary string) error {
		var err error
		client, err = codex.Start(binary, launch.home, entries, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	pid := client.PID()
	ownProviderPIDs.Store(pid, struct{}{})
	start, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stop := context.AfterFunc(start, client.Close)
	err = client.Initialize(start)
	stop()
	if err != nil {
		client.Close()
		ownProviderPIDs.Delete(pid)
		return nil, err
	}
	h := &codexHost{key: key, host: codex.NewHost(client), fingerprint: fingerprint, loaded: map[string]func(){}, drained: make(chan struct{})}
	release := service.resources.observeProcess("", "chat", "Codex", client.PID)
	go func() {
		// Account-wide events, such as rate limits, have no thread.
		for message := range h.host.Global() {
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
		h.host.Close()
		return
	}
	if h.idle == nil {
		h.idle = time.AfterFunc(codexHostIdleTTL, h.closeIfIdle)
	} else {
		h.idle.Reset(codexHostIdleTTL)
	}
}

func (h *codexHost) closeIfIdle() {
	h.mu.Lock()
	idle := h.users == 0
	h.mu.Unlock()
	if idle {
		h.host.Close()
	}
}

// openCodexThread loads a Chat's thread into host, starting a new one when
// options.ResumeID is empty, with the Chat's own MCP servers and agent tools.
// A thread already loaded there is used as it is.
func (service *ChatService) openCodexThread(ctx context.Context, h *codexHost, launch codexHostLaunch, options codex.ThreadOptions) (codex.ThreadResult, error) {
	var result codex.ThreadResult
	if options.ResumeID != "" && h.isLoaded(options.ResumeID) {
		result.Thread.ID = options.ResumeID
		return result, nil
	}
	mcp, err := service.prepareCodexThreadMCP(ctx, launch, options.CWD)
	if err != nil {
		return result, err
	}
	options.Config = mcp.codexConfig
	if options.ResumeID == "" {
		// Codex keeps a thread's tools with it, so only a new one needs them.
		options.Tools = codexAgentTools()
	}
	client := h.host.Client()
	result, err = client.OpenThread(ctx, options)
	if err == nil {
		err = mcp.verifyCodexThread(ctx, client, result.Thread.ID)
		if err != nil {
			h.unload(result.Thread.ID)
		}
	}
	if err != nil {
		mcp.cleanup()
		return codex.ThreadResult{}, err
	}
	h.markLoaded(result.Thread.ID, mcp.cleanup)
	return result, nil
}

// prepareCodexThreadMCP binds the managed MCP servers one thread uses.
func (service *ChatService) prepareCodexThreadMCP(ctx context.Context, launch codexHostLaunch, cwd string) (mcpLaunch, error) {
	if service.mcp == nil {
		return mcpLaunch{cleanup: func() {}}, nil
	}
	return service.mcp.prepareLaunch(ctx, launch.config, cwd, maps.Clone(launch.env), nil)
}

func (h *codexHost) isLoaded(thread string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.loaded[thread]
	return ok
}

func (h *codexHost) markLoaded(thread string, cleanup func()) {
	h.mu.Lock()
	previous := h.loaded[thread]
	h.loaded[thread] = cleanup
	h.mu.Unlock()
	if previous != nil {
		previous()
	}
}

// forget records that thread is no longer loaded, as after an archive, and
// releases its MCP resources.
func (h *codexHost) forget(thread string) {
	h.mu.Lock()
	cleanup := h.loaded[thread]
	delete(h.loaded, thread)
	h.mu.Unlock()
	if cleanup != nil {
		cleanup()
	}
}

// unload asks the app-server to drop a thread whose setup failed, so the
// next open loads it again with fresh settings.
func (h *codexHost) unload(thread string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.host.Client().Request(ctx, "thread/unsubscribe", map[string]string{"threadId": thread}, nil)
	h.forget(thread)
}

func (h *codexHost) unloadAll() {
	h.mu.Lock()
	loaded := h.loaded
	h.loaded = map[string]func(){}
	h.mu.Unlock()
	for _, cleanup := range loaded {
		if cleanup != nil {
			cleanup()
		}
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
	for _, h := range closing {
		h.host.Close()
	}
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
	h.users++
	if h.idle != nil {
		h.idle.Stop()
	}
	h.mu.Unlock()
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
