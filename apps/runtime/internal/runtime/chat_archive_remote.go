package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteChatArchive routes archive and history operations and resolves which
// SSH host owns a Chat the desktop does not hold. Relay results are accepted
// only for Worktrees that the local project bindings assign to that host.
type RemoteChatArchive struct {
	local *ChatService
	relay func(context.Context, string) (*RemoteRPCClient, error)
	// connected is relay for reads nobody asked for, which must never connect
	// a host or ask for a sign-in.
	connected func(context.Context, string) (*RemoteRPCClient, error)
	mu        sync.RWMutex
	owners    map[string]archiveOwner
}

// remember records the host owning a Chat; replies are still checked against
// the current binding with confirmOwner.
func (a *RemoteChatArchive) remember(thread string, owner archiveOwner) {
	a.mu.Lock()
	a.owners[thread] = owner
	a.mu.Unlock()
}

// rememberSideChats records the host of the side chats a host-run Chat lists,
// which the desktop can open and manage by their identity alone.
func (a *RemoteChatArchive) rememberSideChats(snapshot *c.ChatThreadSnapshot, owner archiveOwner) {
	for _, side := range snapshot.SideChats {
		a.remember(side.ThreadID, owner)
	}
}

// threadOwner finds the SSH host of a Chat the desktop does not hold. Without
// a Worktree, the desktop's Tab placement names it. A cached owner is not
// re-resolved; callers confirm it with confirmOwner before acting on it.
func (a *RemoteChatArchive) threadOwner(thread, worktree string) (archiveOwner, error) {
	a.mu.RLock()
	known, exists := a.owners[thread]
	a.mu.RUnlock()
	if exists {
		if worktree != "" && worktree != known.worktree {
			return archiveOwner{}, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected host no longer owns this Chat.")
		}
		return known, nil
	}
	if worktree == "" {
		sessions, err := a.local.sessions.ListWorktrees()
		if err != nil {
			return archiveOwner{}, err
		}
		for _, session := range sessions {
			if chatTabForThread(session, thread) != nil || slices.ContainsFunc(session.Tabs, func(item c.ViewTab) bool {
				side, ok := item.(*c.SideChatTab)
				return ok && side.ThreadID == thread
			}) {
				worktree = session.WorktreeID
				break
			}
		}
	}
	owner, err := a.historyOwner(worktree)
	if err == nil && owner.host != "" {
		a.remember(thread, owner)
	}
	return owner, err
}

type archiveOwner struct{ host, worktree string }

func NewRemoteChatArchive(local *ChatService, relay, connected func(context.Context, string) (*RemoteRPCClient, error)) *RemoteChatArchive {
	return &RemoteChatArchive{local: local, relay: relay, connected: connected, owners: map[string]archiveOwner{}}
}

// request asks the host, connecting it if need be.
func (a *RemoteChatArchive) request(ctx context.Context, host, method string, input any) (any, error) {
	client, err := a.relay(ctx, host)
	if err != nil {
		return nil, err
	}
	return requestArchive(ctx, client, method, input)
}

func requestArchive(ctx context.Context, client *RemoteRPCClient, method string, input any) (any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	timeout := 90 * time.Second
	return client.Request(ctx, method, raw, RemoteRPCOptions{Timeout: &timeout})
}

// list merges the archived Chats of this computer and of every SSH host. A host
// that cannot answer is a failure beside the others.
func (a *RemoteChatArchive) list(ctx context.Context, input c.ArchivedChatListInput) (c.ArchivedChatListResult, error) {
	result, err := a.local.Archived(ctx)
	if err != nil {
		return result, err
	}
	projects, err := a.local.storage.ListProjects()
	if err != nil {
		return result, err
	}
	type projection struct{ project, name, worktree string }
	hosts := map[string]map[string]projection{}
	var order []string
	for _, p := range projects {
		if p.HostBindings == nil {
			continue
		}
		for _, binding := range *p.HostBindings {
			if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
				continue
			}
			host := *binding.Host.ConnectionProfileID
			if hosts[host] == nil {
				hosts[host] = map[string]projection{}
				order = append(order, host)
			}
			for _, w := range p.Worktrees {
				if w.BindingID != nil && *w.BindingID == binding.ID {
					name := w.Path
					if w.Branch != nil {
						name = *w.Branch
					}
					if w.DisplayName != nil && *w.DisplayName != nil {
						name = **w.DisplayName
					}
					hosts[host][w.ID] = projection{p.Project.ID, p.Project.Name, name}
				}
			}
		}
	}
	type hostResult struct {
		value any
		err   error
	}
	relay := a.relay
	if input.ConnectedOnly {
		relay = a.connected
	}
	pending := make([]chan hostResult, len(order))
	for i, host := range order {
		ch := make(chan hostResult, 1)
		pending[i] = ch
		go func() {
			client, err := relay(ctx, host)
			if err != nil {
				ch <- hostResult{err: err}
				return
			}
			value, err := requestArchive(ctx, client, "chat.archived.list", struct{}{})
			ch <- hostResult{value, err}
		}()
	}
	seen := map[string]bool{}
	for _, item := range result.Items {
		seen[item.Thread.ID] = true
	}
	for i, host := range order {
		reply := <-pending[i]
		if reply.err != nil {
			code, message := "REMOTE_REQUEST_FAILED", reply.err.Error()
			var failure *c.RuntimeError
			if errors.As(reply.err, &failure) {
				code, message = failure.Code, failure.Message
			}
			result.Failures = append(result.Failures, c.ArchivedChatHostFailure{ConnectionProfileID: host, Code: code, Message: message})
			continue
		}
		a.mu.Lock()
		for _, row := range reply.value.(*c.ArchivedChatListResult).Items {
			p, ok := hosts[host][row.Thread.WorktreeID]
			if !ok || seen[row.Thread.ID] || row.Thread.ID == "" || row.Thread.ArchivedAt == nil {
				continue
			}
			seen[row.Thread.ID] = true
			row.ProjectID, row.ProjectName, row.WorktreeName = p.project, p.name, p.worktree
			a.owners[row.Thread.ID] = archiveOwner{host, row.Thread.WorktreeID}
			result.Items = append(result.Items, row)
		}
		a.mu.Unlock()
	}
	return result, nil
}

func (a *RemoteChatArchive) host(id string) (archiveOwner, error) {
	a.mu.RLock()
	owner, exists := a.owners[id]
	a.mu.RUnlock()
	a.local.storage.mu.Lock()
	thread, err := a.local.storage.chatThreadLocked(id)
	a.local.storage.mu.Unlock()
	var missing *c.RuntimeError
	if err != nil && (!errors.As(err, &missing) || missing.Code != "CHAT_THREAD_NOT_FOUND") {
		return archiveOwner{}, err
	}
	if thread != nil {
		if thread.WorktreeID == "standalone" {
			return archiveOwner{}, nil
		}
		binding, err := a.local.storage.ResolveWorktreeBinding(thread.WorktreeID)
		if err != nil {
			return archiveOwner{}, err
		}
		if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
			return archiveOwner{}, nil
		}
		owner = archiveOwner{*binding.Host.ConnectionProfileID, thread.WorktreeID}
		exists = true
	}
	if !exists {
		return archiveOwner{}, nil
	}
	binding, err := a.local.storage.ResolveWorktreeBinding(owner.worktree)
	if err != nil {
		return archiveOwner{}, err
	}
	if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil || *binding.Host.ConnectionProfileID != owner.host {
		return archiveOwner{}, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected host no longer owns this Chat.")
	}
	return owner, nil
}

// Handle returns handled=false for locally owned or unrelated Chat requests.
func (a *RemoteChatArchive) Handle(ctx context.Context, request c.Request) (any, bool, error) {
	switch request.Method {
	case "chat.thread.get", "chat.tab.open":
		return a.handleHistoryChat(ctx, request)
	case "chat.attachments.readImage":
		return a.handleHistoryImage(ctx, request)
	case "chat.archived.list":
		var input c.ArchivedChatListInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, true, err
		}
		result, err := a.list(ctx, input)
		return result, true, err
	case "chat.manage":
		input, err := c.ParseArchivedChatRestoreInput(request.Params)
		if err != nil {
			return nil, false, nil
		}
		owner, err := a.host(input.ThreadID)
		if err != nil {
			return nil, true, err
		}
		if owner.host == "" {
			return nil, false, nil
		}
		out, err := a.request(ctx, owner.host, request.Method, input)
		if err != nil {
			return nil, true, err
		}
		result := out.(*c.ChatManageResult)
		if result.Thread.ID != input.ThreadID || result.Thread.WorktreeID != owner.worktree || result.Thread.ArchivedAt != nil {
			return nil, true, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Chat.")
		}
		// Only the remote Runtime owns the Worktree session.
		result.ChatView = nil
		if err := a.syncMirror(owner, result.Thread, false); err != nil {
			return nil, true, err
		}
		return result, true, nil
	case "chat.archived.delete":
		input, err := c.ParseArchivedChatDeleteInput(request.Params)
		if err != nil {
			return nil, true, err
		}
		return a.delete(ctx, input), true, nil
	}
	return nil, false, nil
}

func (a *RemoteChatArchive) delete(ctx context.Context, input c.ArchivedChatDeleteInput) c.ArchivedChatDeleteResult {
	result := c.ArchivedChatDeleteResult{Deleted: []string{}, Failures: []c.ArchivedChatDeleteFailure{}}
	fail := map[string]string{}
	deleted := map[string]bool{}
	type batch struct {
		ids    []string
		owners map[string]archiveOwner
	}
	batches := map[string]*batch{}
	var unique []string
	seen := map[string]bool{}
	for _, id := range input.ThreadIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
		owner, err := a.host(id)
		if err != nil {
			fail[id] = err.Error()
			continue
		}
		group := batches[owner.host]
		if group == nil {
			group = &batch{owners: map[string]archiveOwner{}}
			batches[owner.host] = group
		}
		group.ids = append(group.ids, id)
		group.owners[id] = owner
	}
	// Dispatch one batch per host, then assemble results in input order.
	type batchResult struct {
		host  string
		value c.ArchivedChatDeleteResult
		err   error
	}
	replies := make(chan batchResult, len(batches))
	for host, group := range batches {
		go func() {
			input := c.ArchivedChatDeleteInput{ThreadIDs: group.ids}
			if host == "" {
				replies <- batchResult{host: host, value: a.local.DeleteArchived(ctx, input)}
				return
			}
			out, err := a.request(ctx, host, "chat.archived.delete", input)
			if err != nil {
				replies <- batchResult{host: host, err: err}
				return
			}
			replies <- batchResult{host: host, value: *out.(*c.ArchivedChatDeleteResult)}
		}()
	}
	for range batches {
		reply := <-replies
		group := batches[reply.host]
		for _, item := range reply.value.Failures {
			fail[item.ThreadID] = item.Message
		}
		for _, id := range group.ids {
			switch {
			case reply.err != nil:
				fail[id] = reply.err.Error()
			case slices.Contains(reply.value.Deleted, id):
				if reply.host != "" {
					owner := group.owners[id]
					if err := a.syncMirror(owner, c.ChatThread{ID: id, WorktreeID: owner.worktree}, true); err != nil {
						fail[id] = err.Error()
						continue
					}
				}
				deleted[id] = true
			case fail[id] == "":
				fail[id] = "The SSH host did not confirm deletion."
			}
		}
	}
	for _, id := range unique {
		if deleted[id] {
			result.Deleted = append(result.Deleted, id)
		} else {
			result.Failures = append(result.Failures, c.ArchivedChatDeleteFailure{ThreadID: id, Message: fail[id]})
		}
	}
	return result
}

// Mirror updates are conditional on current binding ownership, even after a
// remote operation was in flight during a project unbind or Worktree move.
func (a *RemoteChatArchive) syncMirror(owner archiveOwner, thread c.ChatThread, remove bool) error {
	s := a.local.storage
	s.mu.Lock()
	var removed []string
	err := s.transaction(func() error {
		where := `chat_id IN (SELECT chat.id FROM chats chat JOIN worktrees w ON w.id=chat.worktree_id JOIN project_host_bindings b ON b.id=w.binding_id WHERE chat.worktree_id=? AND b.ssh_target_id=?)`
		root := thread.ID
		if mirror, err := s.chatThreadLocked(thread.ID); err == nil && mirror.WorktreeID == owner.worktree {
			var branch struct {
				Root string `json:"rootThreadId"`
			}
			if json.Unmarshal(mirror.Branch, &branch) == nil && branch.Root != "" {
				root = branch.Root
			}
		}
		condition := `(thread_id=? OR json_extract(snapshot_json,'$.branch.rootThreadId')=?) AND ` + where
		if !remove {
			_, err := s.conn.ExecContext(context.Background(), `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.archivedAt',NULL,'$.archiveOperation',NULL) WHERE `+condition, root, root, owner.worktree, owner.host)
			return err
		}
		rows, err := s.conn.QueryContext(context.Background(), `DELETE FROM chat_threads WHERE `+condition+` RETURNING thread_id`, root, root, owner.worktree, owner.host)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			removed = append(removed, id)
		}
		return rows.Err()
	})
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if remove {
		for _, id := range removed {
			if a.local.navigationRemove != nil {
				a.local.navigationRemove(owner.worktree, id)
			}
		}
	} else {
		_, _ = a.local.publish(thread.ID)
	}
	return nil
}
