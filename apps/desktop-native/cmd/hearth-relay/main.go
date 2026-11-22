// Command hearth-relay owns native host services and SSH stdio attachment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

var buildID = "development"

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func run() (err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root := flag.String("data-root", filepath.Join(home, ".hearth", "remote", "native"), "private native host state directory")
	attach := flag.Bool("attach", false, "attach stdin/stdout to the running host")
	flag.Parse()
	if !filepath.IsAbs(*root) {
		return errors.New("absolute remote data-root is required")
	}
	if *attach {
		channel, err := r.AttachNativeRemoteService(context.Background(), *root)
		if err != nil {
			return err
		}
		defer func() { _ = channel.Close() }()
		go func() {
			_, _ = io.Copy(channel, os.Stdin)
			if writer, ok := channel.(interface{ CloseWrite() error }); ok {
				_ = writer.CloseWrite()
			} else {
				_ = channel.Close()
			}
		}()
		_, err = io.Copy(os.Stdout, channel)
		return err
	}
	if err := os.MkdirAll(*root, 0700); err != nil {
		return err
	}
	storage, err := r.OpenSQLiteStorage(filepath.Join(*root, "hearth.sqlite"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, storage.Close()) }()
	receipts, err := r.OpenRemoteOperationStore(filepath.Join(*root, "operations.sqlite"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, receipts.Close()) }()
	snapshots, err := r.NewOwnedSessionSnapshotStore(storage, func(err error) { log.Print(err) })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, snapshots.Close()) }()
	projects := r.NewProjectAdder(storage, home, filepath.Join(*root, "worktrees"), nil)
	resources := r.NewWorkspaceResources()
	scripts := r.NewScriptService(storage)
	archiveEvents, err := r.NewRuntimeEventBus(uuid.NewString())
	if err != nil {
		return err
	}
	defer archiveEvents.Close()
	chats := r.NewChatService(storage, snapshots, archiveEvents, nil, resources)
	defer chats.Close()
	navigation, err := r.NewAgentNavigation(chats)
	if err != nil {
		return err
	}
	defer navigation.Close()
	environment := func() map[string]string {
		env := map[string]string{}
		for _, entry := range os.Environ() {
			if key, value, ok := strings.Cut(entry, "="); ok {
				env[key] = value
			}
		}
		return env
	}
	probeContext, stopProbes := context.WithCancel(context.Background())
	defer stopProbes()
	providers, err := r.OpenHostProviders(probeContext, storage, archiveEvents, home, environment)
	if err != nil {
		return err
	}
	defer providers.Maintenance.Close()
	defer providers.Registry.StopBackground()
	executions := r.NewProviderAccountExecutions(storage, filepath.Join(*root, "provider-accounts"), home, home, environment)
	chats.AttachAccounts(executions)
	accounts := r.NewNativeProviderAccountSnapshots(storage, executions)
	files := r.NewFileService(storage, resources)
	sourceControl := r.NewSourceControlService(files)
	defer files.Close()
	queue := &r.KeyedOperationQueue{}
	removal := r.NewProjectRemoval(storage, snapshots, resources, queue)
	platform := runtime.GOOS
	arch := runtime.GOARCH
	if platform == "windows" {
		platform = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	var server *r.RemoteRelayServer
	server, err = r.NewRemoteRelayServer(c.RemoteRelayHello{Kind: "relay.hello", ProtocolVersion: 1, BuildID: buildID, Incarnation: uuid.NewString(), Platform: platform, Arch: arch, HomePath: home, Capabilities: []string{"native-projects", "native-files", "native-source-control", "native-workspace-management", "native-chat-archive", "native-chat-history"}}, receipts, func(ctx context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "provider.list":
			if _, err := c.ParseProviderListRequest(request.Params); err != nil {
				return nil, err
			}
			return providers.ListOnDemand(ctx)
		case "provider.accounts.list":
			return accounts.Handle(request)
		case "chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk":
			return chats.Handle(ctx, request)
		case "workspaceSession.agentHistory":
			var input c.AgentHistoryRead
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return navigation.History(ctx, input)
		}
		if c.IsSourceControlMethod(request.Method) {
			return sourceControl.Handle(ctx, request)
		}
		if c.IsFileRelayMethod(request.Method) {
			value, err := files.Handle(ctx, request)
			if err == nil && request.Method == "files.preview.read" {
				if bytes, ok := value.([]byte); ok {
					return r.RemoteBytes(bytes), nil
				}
			}
			return value, err
		}
		switch request.Method {
		case "project.list":
			return storage.ListProjects()
		case "project.directory.resolve":
			path, err := c.ParseProjectDirectoryInput(request.Params)
			if err != nil {
				return nil, err
			}
			return projects.ResolveDirectory(path)
		case "project.create", "project.add", "project.clone":
			return projects.HandleLocalProjectMutation(ctx, request, func(event c.RuntimeEvent) {
				if _, err := server.Events.Publish(event); err != nil {
					panic(err)
				}
			})
		case "script.discover":
			return scripts.Handle(ctx, request)
		case "project.sync":
			id, err := c.ParseProjectIdentityInput(request.Params)
			if err != nil {
				return nil, err
			}
			return queue.Run(id, func() (any, error) {
				return projects.RefreshLocal(ctx, id)
			})
		case "workspace.createOptions", "workspace.references.search", "workspace.create":
			return projects.HandleWorkspaceCreation(ctx, request, queue)
		case "workspace.update":
			input, err := c.ParseWorkspaceUpdateInput(request.Params)
			if err != nil {
				return nil, err
			}
			w, err := storage.GetWorkspace(input.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if w == nil {
				return nil, &c.RuntimeError{Code: "WORKSPACE_NOT_FOUND", Message: "The Workspace does not exist."}
			}
			return queue.Run(w.ProjectID, func() (any, error) {
				if err := r.AssertLocalWorkspace(storage, input.WorkspaceID); err != nil {
					return nil, err
				}
				return storage.UpdateWorkspaceDisplayName(input.WorkspaceID, input.DisplayName)
			})
		case "workspace.detach.inspect":
			var input c.WorkspaceRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return projects.InspectWorkspaceDetach(ctx, input.WorkspaceID, snapshots, resources)
		case "workspace.remove.inspect":
			var input struct {
				WorkspaceID string `json:"workspaceId"`
			}
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return projects.InspectWorkspaceRemoval(ctx, input.WorkspaceID, snapshots, resources)
		case "project.remove.inspect":
			return removal.Handle(ctx, request)
		default:
			return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: fmt.Sprintf("Unported native host method: %s", request.Method)}
		}
	})
	if err != nil {
		return err
	}
	defer archiveEvents.On(func(event c.RuntimeEventEnvelope) {
		if event.Event.AgentNavigation != nil {
			_, _ = server.Events.Publish(event.Event)
		}
	})()
	files.AttachFileEvents(server.Events)
	service, err := r.StartNativeRemoteService(*root, server)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, service.Close()) }()
	signal.Ignore(os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return nil
}
