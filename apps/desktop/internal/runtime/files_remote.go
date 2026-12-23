package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type remoteFilePreview struct {
	owner, worktree, profile string
	client                   *RemoteRPCClient
}
type remoteFileWatch struct {
	worktree, profile, method string
	references                int
	client                    *RemoteRPCClient
	// incarnation is the host service that watches, and registered how many of
	// the references it knows.
	incarnation string
	registered  int
}

// FileHostRouter keeps resource capabilities bound to their authenticated host.
// An unavailable SSH owner never falls through to the desktop filesystem.
type FileHostRouter struct {
	mu       sync.Mutex
	local    *FileService
	storage  *SQLiteStorage
	relay    func(context.Context, string) (*RemoteRPCClient, error)
	previews map[string]remoteFilePreview
	watches  map[string]*remoteFileWatch
	watching map[string]chan struct{} // Each host's, full while its watches change.
	closed   bool
}

func NewFileHostRouter(storage *SQLiteStorage, local *FileService, relay func(context.Context, string) (*RemoteRPCClient, error)) *FileHostRouter {
	return &FileHostRouter{local: local, storage: storage, relay: relay, previews: map[string]remoteFilePreview{}, watches: map[string]*remoteFileWatch{}, watching: map[string]chan struct{}{}}
}
func (r *FileHostRouter) Handle(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseFileRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	if request.Method == "files.preview.closeOwner" {
		return nil, r.closeOwner(ctx, input.OwnerID)
	}
	profile := ""
	var previous remoteFilePreview
	var retained bool
	if request.Method == "files.preview.read" || request.Method == "files.preview.close" {
		r.mu.Lock()
		previous, retained = r.previews[input.ResourceID]
		r.mu.Unlock()
		if retained {
			if previous.owner != input.OwnerID {
				return nil, errors.New("Preview resource is unavailable")
			}
			profile = previous.profile
		}
	}
	if input.WorktreeID != "" {
		binding, err := r.storage.ResolveWorktreeBinding(input.WorktreeID)
		if err != nil {
			return nil, err
		}
		if len(request.Host) > 0 {
			var requested c.ExecutionHost
			if json.Unmarshal(request.Host, &requested) != nil || executionHostKey(requested) != executionHostKey(binding.Host) {
				return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The requested host differs from the Worktree owner")
			}
		}
		if binding.Host.Kind == "ssh" {
			profile = *binding.Host.ConnectionProfileID
			if !c.IsFileRelayMethod(request.Method) {
				return nil, sshPromptError("REMOTE_METHOD_UNAVAILABLE", "This operation is unavailable on an SSH Worktree")
			}
		}
	}
	if profile == "" {
		// This computer has a Trash, so nothing here is deleted for good.
		if request.Method == "files.deleteEntry" {
			return nil, errors.New("Local entries move to the Trash")
		}
		return r.local.Handle(ctx, request)
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil, errors.New("File host routing is closed")
	}
	client, err := r.relay(ctx, profile)
	if err != nil {
		return nil, err
	}
	switch request.Method {
	case "files.watch", "git.watch", "files.unwatch", "git.unwatch":
		done, err := r.changeWatches(ctx, profile)
		if err != nil {
			return nil, err
		}
		defer done()
		key := strings.Replace(request.Method, "unwatch", "watch", 1) + ":" + input.WorktreeID
		r.mu.Lock()
		watch := r.watches[key]
		r.mu.Unlock()
		if watch != nil && !client.IsClosed() {
			if err := r.carryWatch(ctx, watch, client); err != nil {
				return nil, err
			}
		}
	}
	timeout := 120 * time.Second
	value, err := client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{ID: &request.ID, Timeout: &timeout, PluginPolicy: request.PluginPolicy})
	if err != nil {
		return nil, err
	}
	if input.WorktreeID != "" {
		current, resolveErr := r.storage.ResolveWorktreeBinding(input.WorktreeID)
		if resolveErr != nil || current.Host.Kind != "ssh" || current.Host.ConnectionProfileID == nil || *current.Host.ConnectionProfileID != profile {
			// Dispose newly accepted capabilities on their original host; never
			// publish them into a Worktree whose binding changed during IO.
			if request.Method == c.FilePreviewOpenMethod {
				if resource, ok := value.(*c.FilePreviewResource); ok {
					closeRemotePreview(client, input.OwnerID, resource.ResourceID)
				}
			}
			if request.Method == "files.watch" || request.Method == "git.watch" {
				method := "files.unwatch"
				if request.Method == "git.watch" {
					method = "git.unwatch"
				}
				_, _ = client.Request(ctx, method, request.Params, RemoteRPCOptions{})
			}
			return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The Worktree host changed during this operation")
		}
	}
	switch request.Method {
	case c.FilePreviewOpenMethod:
		resource, ok := value.(*c.FilePreviewResource)
		if !ok {
			return nil, errors.New("Invalid remote preview resource")
		}
		if err := ctx.Err(); err != nil {
			closeRemotePreview(client, input.OwnerID, resource.ResourceID)
			return nil, err
		}
		grant := remoteFilePreview{owner: input.OwnerID, worktree: input.WorktreeID, profile: profile, client: client}
		r.mu.Lock()
		closed := r.closed
		_, collision := r.previews[resource.ResourceID]
		if !closed && !collision {
			r.previews[resource.ResourceID] = grant
		}
		if collision {
			r.mu.Unlock()
			closeRemotePreview(client, input.OwnerID, resource.ResourceID)
			return nil, errors.New("Duplicate remote preview identity")
		}
		r.mu.Unlock()
		if closed {
			closeRemotePreview(client, input.OwnerID, resource.ResourceID)
			return nil, errors.New("File host routing is closed")
		}
		if r.local.resources != nil {
			r.local.resources.RegisterFile(input.WorktreeID, "remote-preview:"+resource.ResourceID, func(ctx context.Context) error { return r.releasePreview(ctx, resource.ResourceID, grant) })
		}
	case "files.preview.close":
		if retained {
			r.forgetPreview(input.ResourceID, previous)
		}
	case "files.watch", "git.watch":
		key := request.Method + ":" + input.WorktreeID
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			method := "files.unwatch"
			if request.Method == "git.watch" {
				method = "git.unwatch"
			}
			_, _ = client.Request(context.Background(), method, request.Params, RemoteRPCOptions{})
			return nil, errors.New("File host routing is closed")
		}
		watch := r.watches[key]
		if watch == nil {
			watch = &remoteFileWatch{worktree: input.WorktreeID, profile: profile, method: request.Method, client: client, incarnation: client.Hello().Incarnation}
			r.watches[key] = watch
		}
		watch.references++
		watch.registered++
		first := watch.references == 1
		r.mu.Unlock()
		if first && r.local.resources != nil {
			r.local.resources.RegisterFile(input.WorktreeID, "remote-"+key, func(ctx context.Context) error { return r.releaseWatch(ctx, key, watch) })
		}
	case "files.unwatch", "git.unwatch":
		method := "files.watch"
		if request.Method == "git.unwatch" {
			method = "git.watch"
		}
		key := method + ":" + input.WorktreeID
		r.mu.Lock()
		watch := r.watches[key]
		if watch != nil {
			watch.references--
			watch.registered--
			if watch.references <= 0 {
				delete(r.watches, key)
			}
		}
		finished := watch != nil && watch.references <= 0
		r.mu.Unlock()
		if finished && r.local.resources != nil {
			r.local.resources.ReleaseFile(input.WorktreeID, "remote-"+key)
		}
	}
	return value, nil
}

// changeWatches admits one change at a time to what a host watches, and returns
// what ends it.
func (r *FileHostRouter) changeWatches(ctx context.Context, profile string) (func(), error) {
	r.mu.Lock()
	turn := r.watching[profile]
	if turn == nil {
		turn = make(chan struct{}, 1)
		r.watching[profile] = turn
	}
	r.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Restore carries a host's watches over to the connection now attached.
func (r *FileHostRouter) Restore(ctx context.Context, profile string, client *RemoteRPCClient) {
	done, err := r.changeWatches(ctx, profile)
	if err != nil {
		return
	}
	defer done()
	watches := []*remoteFileWatch{}
	r.mu.Lock()
	for _, watch := range r.watches {
		if watch.profile == profile {
			watches = append(watches, watch)
		}
	}
	r.mu.Unlock()
	for _, watch := range watches {
		// An outdated service refuses until it is replaced, which attaches again.
		_ = r.carryWatch(ctx, watch, client)
	}
}

// carryWatch has the host service behind client know every reference to a
// watch. A new service knows none of them, so it is asked again, and what
// changed while nothing watched is announced as unknown. The caller holds the
// host's changeWatches.
func (r *FileHostRouter) carryWatch(ctx context.Context, watch *remoteFileWatch, client *RemoteRPCClient) error {
	hello := client.Hello()
	if hello == nil {
		return nil
	}
	r.mu.Lock()
	watch.client = client
	if watch.incarnation != hello.Incarnation {
		watch.incarnation, watch.registered = hello.Incarnation, 0
	}
	missing := watch.references - watch.registered
	r.mu.Unlock()
	if missing <= 0 {
		return nil
	}
	params, err := json.Marshal(c.FileRequest{WorktreeID: watch.worktree})
	if err != nil {
		return err
	}
	for range missing {
		if _, err := client.Request(ctx, watch.method, params, RemoteRPCOptions{}); err != nil {
			return err
		}
		r.mu.Lock()
		watch.registered++
		r.mu.Unlock()
	}
	now, origin := time.Now().UTC().Format(time.RFC3339Nano), "watch"
	event := c.RuntimeEvent{Type: "files.changed", FilesChanged: &c.FileChangedEvent{Type: "files.changed", EventID: uuid.NewString(), CreatedAt: now, WorktreeID: watch.worktree, Origin: &origin, Overflow: true, Changes: []c.FileChange{}}}
	if watch.method == "git.watch" {
		event = c.RuntimeEvent{Type: "git.changed", GitChanged: &c.GitChangedEvent{Type: "git.changed", EventID: uuid.NewString(), CreatedAt: now, WorktreeID: watch.worktree, Origin: origin}}
	}
	if r.local.fileEvents != nil {
		_, _ = r.local.fileEvents.Publish(event)
	}
	return nil
}

func closeRemotePreview(client *RemoteRPCClient, owner, resource string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	params, _ := json.Marshal(c.FileRequest{OwnerID: owner, ResourceID: resource})
	_, _ = client.Request(ctx, "files.preview.close", params, RemoteRPCOptions{})
}
func (r *FileHostRouter) forgetPreview(id string, grant remoteFilePreview) {
	r.mu.Lock()
	delete(r.previews, id)
	r.mu.Unlock()
	if r.local.resources != nil {
		r.local.resources.ReleaseFile(grant.worktree, "remote-preview:"+id)
	}
}
func (r *FileHostRouter) releasePreview(ctx context.Context, id string, grant remoteFilePreview) error {
	if !grant.client.IsClosed() {
		params, _ := json.Marshal(c.FileRequest{OwnerID: grant.owner, ResourceID: id})
		if _, err := grant.client.Request(ctx, "files.preview.close", params, RemoteRPCOptions{}); err != nil {
			return err
		}
	}
	r.forgetPreview(id, grant)
	return nil
}
func (r *FileHostRouter) closeOwner(ctx context.Context, owner string) error {
	r.local.ClosePreviewOwner(owner)
	r.mu.Lock()
	grants := map[string]remoteFilePreview{}
	for id, p := range r.previews {
		if p.owner == owner {
			grants[id] = p
		}
	}
	r.mu.Unlock()
	var failure error
	for id, p := range grants {
		failure = errors.Join(failure, r.releasePreview(ctx, id, p))
	}
	return failure
}
func (r *FileHostRouter) releaseWatch(ctx context.Context, key string, watch *remoteFileWatch) error {
	done, err := r.changeWatches(ctx, watch.profile)
	if err != nil {
		return err
	}
	defer done()
	r.mu.Lock()
	if r.watches[key] != watch {
		r.mu.Unlock()
		return nil
	}
	delete(r.watches, key)
	count := watch.registered
	r.mu.Unlock()
	if !watch.client.IsClosed() {
		method := "files.unwatch"
		if watch.method == "git.watch" {
			method = "git.unwatch"
		}
		params, _ := json.Marshal(c.FileRequest{WorktreeID: watch.worktree})
		for i := 0; i < count; i++ {
			if _, err := watch.client.Request(ctx, method, params, RemoteRPCOptions{}); err != nil {
				return err
			}
		}
	}
	if r.local.resources != nil {
		r.local.resources.ReleaseFile(watch.worktree, "remote-"+key)
	}
	return nil
}
func (r *FileHostRouter) Close() {
	r.mu.Lock()
	r.closed = true
	previews := map[string]remoteFilePreview{}
	for id, p := range r.previews {
		previews[id] = p
	}
	watches := map[string]*remoteFileWatch{}
	for key, w := range r.watches {
		watches[key] = w
	}
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for id, p := range previews {
		_ = r.releasePreview(ctx, id, p)
	}
	for key, w := range watches {
		_ = r.releaseWatch(ctx, key, w)
	}
}
