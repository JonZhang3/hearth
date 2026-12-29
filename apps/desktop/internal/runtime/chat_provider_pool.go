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
	"os/exec"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// A Chat's Provider process can outlive a turn, or start before one while the
// user is still typing, so the next send skips launch and initialization.
// Writer access is still taken per turn; only the process is kept.
const (
	providerKeepTTL   = 3 * time.Minute  // after a turn completes
	providerWarmTTL   = time.Minute      // started for a send that has not come
	providerIdleLimit = 4                // idle processes across all Chats
	providerWarmWait  = 15 * time.Second // a send waits this long for its warm-up
)

// ownProviderPIDs lists the Provider processes this Runtime keeps between
// turns. An idle process may still hold its session open, which must not read
// as another client writing the session.
var ownProviderPIDs sync.Map

// ownProviderStarts makes a start and its entry in ownProviderPIDs one step for
// whoever lists the running processes.
var ownProviderStarts sync.RWMutex

func ownProviderPID(pid int) bool {
	_, ok := ownProviderPIDs.Load(pid)
	return ok
}

// startOwnProvider starts a process and enters it in ownProviderPIDs. Its entry
// may go only once the process has ended.
func startOwnProvider(start func() (pid int, err error)) error {
	ownProviderStarts.RLock()
	defer ownProviderStarts.RUnlock()
	pid, err := start()
	if err == nil {
		ownProviderPIDs.Store(pid, struct{}{})
	}
	return err
}

func startOwnCommand(cmd *exec.Cmd) error {
	return startOwnProvider(func() (int, error) {
		if err := startCommandTree(cmd); err != nil {
			return 0, err
		}
		return cmd.Process.Pid, nil
	})
}

// releaseOwnCommand gives up a command of startOwnCommand that has ended.
func releaseOwnCommand(cmd *exec.Cmd) {
	ownProviderPIDs.Delete(cmd.Process.Pid)
	releaseCommandTree(cmd)
}

// ownProvidersDuring runs list, which lists the running processes, and tells
// which of those are Hearth's, also when they end meanwhile.
func ownProvidersDuring(list func()) map[int]bool {
	ownProviderStarts.Lock()
	defer ownProviderStarts.Unlock()
	own := map[int]bool{}
	ownProviderPIDs.Range(func(pid, _ any) bool {
		own[pid.(int)] = true
		return true
	})
	list()
	return own
}

// providerProcess is a Provider process that can serve the next turn of one Chat.
type providerProcess interface {
	PID() int
	alive() bool
	// close stops the process and waits until it exits, so its session is
	// released before another client opens it.
	close()
	// idle consumes output while no turn owns the process, until stop closes.
	// activity reports output from the process itself. It returns true when the
	// process began a reply on its own, which then needs a turn to read it.
	idle(stop <-chan struct{}, activity func()) bool
	// working tells whether work the Chat started still runs in the process
	// after its turn ended, such as a build in the background, or will run in
	// it later, such as a task set for a time.
	working() bool
}

// sessionFileStamp identifies the session file content an idle process last saw.
type sessionFileStamp struct {
	size    int64
	modTime time.Time
}

func statSessionFile(path string) (sessionFileStamp, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return sessionFileStamp{}, false
	}
	return sessionFileStamp{size: info.Size(), modTime: info.ModTime()}, true
}

// pooledProcess is an idle process with the launch it was started for. When
// sessionFile is set, a change another client makes to it retires the process.
type pooledProcess struct {
	threadID    string
	worktreeID  string
	instanceID  string
	accountID   string
	fingerprint string
	sessionFile string
	process     providerProcess

	stamp     sessionFileStamp
	idleSince time.Time
	expires   time.Time
	timer     *time.Timer
	stopIdle  chan struct{}
	idled     chan struct{}
	replying  bool // The process began a reply on its own; read once idled closes.
}

type providerProcessPool struct {
	mu       sync.Mutex
	idle     map[string]*pooledProcess
	warming  map[string]chan struct{}
	closed   bool
	watching bool
	// pressure reports system memory pressure; idle processes yield to it.
	pressure func() bool
	// woke receives an idle process that began a reply on its own.
	woke func(*pooledProcess)
}

// working tells whether closing an idle process would end work the Chat
// started. Without a reader nothing can report that the work finished, so a
// process no one reads counts as resting.
func (p *pooledProcess) working() bool {
	select {
	case <-p.idled:
		return false
	default:
		return p.process.working()
	}
}

// worksFor tells whether work a Chat started still runs in its idle process.
func (pool *providerProcessPool) worksFor(threadID string) bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	p := pool.idle[threadID]
	return p != nil && p.working()
}

// restingLocked lists the idle processes that may be closed to make room.
func (pool *providerProcessPool) restingLocked() []*pooledProcess {
	return slices.DeleteFunc(slices.Collect(maps.Values(pool.idle)), (*pooledProcess).working)
}

// claim takes p out of the pool for a caller that already holds it.
func (pool *providerProcessPool) claim(p *pooledProcess) bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.idle[p.threadID] != p {
		return false
	}
	delete(pool.idle, p.threadID)
	p.timer.Stop()
	return true
}

// unread returns a Chat's idle process when it began a reply on its own that
// no turn has taken yet.
func (pool *providerProcessPool) unread(threadID string) *pooledProcess {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if p := pool.idle[threadID]; p != nil {
		select {
		case <-p.idled:
			if p.replying {
				return p
			}
		default:
		}
	}
	return nil
}

// touch keeps a Chat's idle process at least ttl longer, as a draft is still
// being written for it. It never shortens a longer retention.
func (pool *providerProcessPool) touch(threadID string, ttl time.Duration) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if p := pool.idle[threadID]; p != nil && time.Until(p.expires) < ttl && p.timer.Stop() {
		p.expires = time.Now().Add(ttl)
		p.timer.Reset(ttl)
	}
}

// canWarm tells whether a warm-up for a Chat could start now, so a request
// that would be refused skips the launch preparation before reserveWarm.
func (pool *providerProcessPool) canWarm(threadID string) bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return pool.canWarmLocked(threadID)
}

func (pool *providerProcessPool) canWarmLocked(threadID string) bool {
	return !pool.closed && pool.idle[threadID] == nil && pool.warming[threadID] == nil &&
		len(pool.restingLocked())+len(pool.warming) < providerIdleLimit && !pool.underPressure()
}

// reserveWarm claims the right to start a process for a Chat before its send.
// It refuses when one is idle or starting, the pool is full, or memory is
// under pressure. release must be called once the attempt ends.
func (pool *providerProcessPool) reserveWarm(threadID string) (release func(), ok bool) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if !pool.canWarmLocked(threadID) {
		return nil, false
	}
	if pool.warming == nil {
		pool.warming = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	pool.warming[threadID] = done
	return func() {
		pool.mu.Lock()
		if pool.warming[threadID] == done {
			delete(pool.warming, threadID)
		}
		pool.mu.Unlock()
		close(done)
	}, true
}

// checkout returns the idle process of a Chat when it can serve the next turn
// unchanged, waiting briefly for one still warming up unless ctx ends. A
// different launch, a dead process, or a session file another client changed
// retires it; the caller then launches a fresh one.
func (pool *providerProcessPool) checkout(ctx context.Context, threadID, fingerprint string) providerProcess {
	pool.mu.Lock()
	warming := pool.warming[threadID]
	pool.mu.Unlock()
	if warming != nil {
		select {
		case <-warming:
		case <-time.After(providerWarmWait):
		case <-ctx.Done():
			return nil
		}
	}
	pool.mu.Lock()
	p := pool.idle[threadID]
	if p != nil {
		delete(pool.idle, threadID)
		p.timer.Stop()
	}
	pool.mu.Unlock()
	if p == nil {
		return nil
	}
	close(p.stopIdle)
	<-p.idled
	reason := ""
	switch {
	case !p.process.alive():
		reason = "process exited"
	case p.fingerprint != fingerprint:
		reason = "launch changed"
	case p.sessionFile != "" && !p.replying:
		if stamp, ok := statSessionFile(p.sessionFile); !ok || stamp != p.stamp {
			reason = "session changed"
		}
	}
	if reason != "" {
		log.Printf("Provider process for Chat %s not reused: %s", threadID, reason)
		p.process.close()
		return nil
	}
	return p.process
}

// checkin keeps a process until ttl passes without a turn taking it, or longer
// while work the Chat started still runs in it.
func (pool *providerProcessPool) checkin(p *pooledProcess, ttl time.Duration) {
	stamp, stamped := statSessionFile(p.sessionFile)
	alive := p.process.alive()
	pool.mu.Lock()
	if pool.closed || p.sessionFile != "" && !stamped || !alive || pool.underPressure() && !p.process.working() {
		pool.mu.Unlock()
		p.process.close()
		return
	}
	if pool.idle == nil {
		pool.idle = map[string]*pooledProcess{}
	}
	var evicted []*pooledProcess
	if previous := pool.idle[p.threadID]; previous != nil {
		delete(pool.idle, p.threadID)
		previous.timer.Stop()
		evicted = append(evicted, previous)
	}
	p.stamp, p.idleSince, p.expires = stamp, time.Now(), time.Now().Add(ttl)
	p.stopIdle, p.idled = make(chan struct{}), make(chan struct{})
	p.timer = time.AfterFunc(ttl, func() { pool.expire(p) })
	pool.idle[p.threadID] = p
	for resting := pool.restingLocked(); len(resting) > providerIdleLimit; resting = pool.restingLocked() {
		oldest := slices.MinFunc(resting, func(a, b *pooledProcess) int { return a.idleSince.Compare(b.idleSince) })
		delete(pool.idle, oldest.threadID)
		oldest.timer.Stop()
		evicted = append(evicted, oldest)
	}
	watch := !pool.watching && pool.pressure != nil
	pool.watching = pool.watching || watch
	pool.mu.Unlock()
	go pool.runIdle(p)
	if watch {
		go pool.watchPressure()
	}
	for _, e := range evicted {
		go e.process.close()
	}
}

// runIdle keeps the process's output flowing; output from the process itself
// may write its session file, so it refreshes the stamp rather than reading
// as another client's change.
func (pool *providerProcessPool) runIdle(p *pooledProcess) {
	p.replying = p.process.idle(p.stopIdle, func() {
		if p.sessionFile == "" {
			return
		}
		if stamp, ok := statSessionFile(p.sessionFile); ok {
			pool.mu.Lock()
			if pool.idle[p.threadID] == p {
				p.stamp = stamp
			}
			pool.mu.Unlock()
		}
	})
	close(p.idled)
	if p.replying && pool.woke != nil {
		pool.woke(p)
	}
}

// expire closes a process no turn took in time, unless it is still working.
func (pool *providerProcessPool) expire(p *pooledProcess) {
	pool.mu.Lock()
	if pool.idle[p.threadID] != p {
		pool.mu.Unlock()
		return
	}
	if p.working() {
		p.expires = time.Now().Add(providerKeepTTL)
		p.timer.Reset(providerKeepTTL)
		pool.mu.Unlock()
		return
	}
	delete(pool.idle, p.threadID)
	pool.mu.Unlock()
	p.process.close()
}

func (pool *providerProcessPool) underPressure() bool {
	return pool.pressure != nil && pool.pressure()
}

// watchPressure releases every resting process while the system is short of
// memory. It runs only while something is idle.
func (pool *providerProcessPool) watchPressure() {
	for {
		time.Sleep(5 * time.Second)
		pool.mu.Lock()
		if len(pool.idle) == 0 || pool.closed {
			pool.watching = false
			pool.mu.Unlock()
			return
		}
		pool.mu.Unlock()
		if pool.underPressure() {
			log.Printf("Releasing idle Provider processes under memory pressure")
			pool.discard(func(p *pooledProcess) bool { return !p.working() })
		}
	}
}

// discard closes the idle processes that match, waiting until they exit.
func (pool *providerProcessPool) discard(match func(*pooledProcess) bool) {
	pool.mu.Lock()
	var matched []*pooledProcess
	for id, p := range pool.idle {
		if match(p) {
			delete(pool.idle, id)
			p.timer.Stop()
			matched = append(matched, p)
		}
	}
	pool.mu.Unlock()
	var wait sync.WaitGroup
	for _, p := range matched {
		wait.Go(p.process.close)
	}
	wait.Wait()
}

func (pool *providerProcessPool) closeAll() {
	pool.mu.Lock()
	pool.closed = true
	pool.mu.Unlock()
	pool.discard(func(*pooledProcess) bool { return true })
}

// releaseIdleProvider closes a Chat's idle process before another client works
// on its native session, so that work never races a loaded copy of it.
func (service *ChatService) releaseIdleProvider(threadID string) {
	service.providerProcesses.discard(func(p *pooledProcess) bool { return p.threadID == threadID })
}

// prewarmChat starts a Chat's Provider before its send, so the turn that
// follows skips launch and, for a resumed session, its cold load. It does
// nothing when the Chat is busy, cannot run locally, or the pool has no room.
func (service *ChatService) prewarmChat(threadID string) {
	service.mu.Lock()
	_, live := service.live[threadID]
	closed := service.closed
	service.mu.Unlock()
	if live || closed {
		return
	}
	// A draft still being written keeps its process warm.
	service.providerProcesses.touch(threadID, providerWarmTTL)

	snapshot, err := service.storage.ReadChatSnapshot(threadID, 1, nil)
	if err != nil {
		return
	}
	thread := snapshot.Thread
	// The first message moves this Chat to a folder of its own, which a
	// process started in the home directory could not serve.
	if thread.WorktreeID == c.HomeWorktreeID || thread.Status == "running" || thread.ArchivedAt != nil || thread.ComposerBlock != "" {
		return
	}
	if service.accounts != nil && thread.ProviderInstanceID != nil && thread.MessageCount == 0 && !thread.ConfigurationLocked && len(thread.ProviderAccountID) == 0 {
		// Its first message binds this account, unless it changes until then.
		if err := service.storage.previewDefaultChatAccount(&thread); err != nil {
			return
		}
	}
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		return
	}
	if target.config.Kind != "opencode" && !service.providerProcesses.canWarm(threadID) {
		return
	}
	switch target.config.Kind {
	case "codex":
		service.prewarmCodex(thread, target)
	case "claude":
		service.prewarmClaude(thread, target)
	case "opencode":
		service.prewarmOpenCode(target)
	case "pi":
		service.prewarmPi(thread, target)
	case "antigravity":
		service.prewarmAntigravity(thread, target)
	case "grok":
		service.prewarmGrok(thread, target)
	}
}

// prewarmProvider starts a Chat's process with start and keeps it for the
// send that follows. start returns the session file the process loaded, if
// any, so another client's change to it retires the process.
func (service *ChatService) prewarmProvider(thread c.ChatThread, target *chatLaunchTarget, fingerprint string, start func(context.Context) (providerProcess, string, error)) {
	release, ok := service.providerProcesses.reserveWarm(thread.ID)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	process, sessionFile, err := start(ctx)
	if err != nil {
		log.Printf("%s warm-up for Chat %s: %v", target.config.Kind, thread.ID, err)
		return
	}
	service.providerProcesses.checkin(&pooledProcess{threadID: thread.ID, worktreeID: thread.WorktreeID, instanceID: target.config.InstanceID, accountID: target.accountID, fingerprint: fingerprint, sessionFile: sessionFile, process: process}, providerWarmTTL)
}

// providerLaunchFingerprint captures every input a fresh Provider process
// reads at launch: its configuration, Worktree, environment, managed MCP
// servers, the other folders of the Project, and the settings and credential files at paths, so a new sign-in
// in the Provider's own tools retires a kept process. A process is reused only while
// all of them are unchanged. Model and permission mode are not inputs; a
// turn applies them to the process it gets.
func (service *ChatService) providerLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, paths ...string) string {
	var mcp []string
	if service.mcp != nil {
		mcp = service.mcp.launchRevisions(config.InstanceID)
	}
	var settings []string
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			settings = append(settings, fmt.Sprintf("%s:%d/%d", path, info.ModTime().UnixNano(), info.Size()))
		}
	}
	// A failed read shows when the process starts.
	folders, _ := service.writableFolders(cwd)
	raw, _ := json.Marshal(struct {
		Config   c.ProviderInstanceConfig
		CWD      string
		Env      []string
		MCP      []string
		Settings []string
		Folders  []string
	}{config, cwd, probeEnvironmentEntries(env), mcp, settings, folders})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// startProviderWake gives a reply the Provider began on its own a turn of its own, as
// no message of the user's waits for it.
func (s *ChatService) startProviderWake(p *pooledProcess) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startProviderWakeLocked(p)
}

func (s *ChatService) startProviderWakeLocked(p *pooledProcess) {
	notice, direct := map[string]string{"kind": "background-work"}, &chatDirectProcess{}
	switch process := p.process.(type) {
	case *claudeProcess:
		direct.claude = process
		if process.finished != "" {
			notice["summary"] = process.finished
		}
	case *piProcess:
		direct.pi = process
	case *grokProcess:
		direct.grok = process
	default:
		return
	}
	id := p.threadID
	// A live turn takes the process and reads the reply. If it ends without
	// doing so, releaseExecution comes back here.
	if s.closed || s.live[id] != nil || !s.providerProcesses.claim(p) {
		return
	}
	content, err := c.FormatChatSystemMessage(notice)
	input := c.ChatSendInput{ThreadID: id, CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: content, CreatedAt: chatNow(), Source: "agent-notification"}
	turn := uuid.NewString()
	if err == nil {
		err = startUnheld(func() error {
			return s.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
				if thread.ArchivedAt != nil || thread.ProviderInstanceID == nil {
					return errors.New("the Chat is unavailable")
				}
				if agent, waiting := thread.AgentTurnState(); waiting && agent.Phase == c.ChatAgentTurnWaiting {
					// The reply belongs to the Turn kept open for the Chat's Agents.
					turn = agent.LogicalTurnID
					setChatAgentTurn(thread, turn, c.ChatAgentTurnContinuing)
				} else if thread.Status == "running" {
					return errors.New("the Chat has another turn")
				} else {
					thread.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "running", RequestedAt: input.CreatedAt}
				}
				beginDirectTurnConfiguration(thread, true)
				thread.Status, thread.ActiveTurnID = "running", &turn
				write.Messages = append(write.Messages, c.ChatMessage{ID: input.MessageID, ThreadID: id, Ordinal: thread.NextOrdinal, LogicalTurnID: turn, Role: "user", Source: input.Source, Stream: "assistant", Content: content, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: input.CreatedAt, UpdatedAt: input.CreatedAt})
				thread.NextOrdinal++
				thread.MessageCount++
				return nil
			})
		})
	}
	var snapshot *c.ChatThreadSnapshot
	if err == nil {
		snapshot, err = s.publish(id)
	}
	if err != nil {
		log.Printf("The reply a Provider began on its own has no turn in Chat %s: %v", id, err)
		direct.close()
		return
	}
	thread := directAdoptedThread(snapshot.Thread)
	ctx, cancel := context.WithCancel(context.Background())
	e := &chatExecution{directProcess: direct, input: input, managedChild: thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: turn, worktreeID: thread.WorktreeID, providerInstanceID: *thread.ProviderInstanceID, timing: newChatTurnTiming(id)}
	_ = json.Unmarshal(thread.ProviderAccountID, &e.providerAccountID)
	s.launchChatExecutionLocked(ctx, e, thread)
}
