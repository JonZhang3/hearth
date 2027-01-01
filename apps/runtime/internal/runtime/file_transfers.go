package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// FileTransfers moves files and folders between this computer and Worktrees on
// SSH hosts. Each transfer has an SSH channel of its own, so it does not hold up
// what the host's Relay carries.
type FileTransfers struct {
	storage   *SQLiteStorage
	relay     func(context.Context, string) (*RemoteRPCClient, error)
	transport func(host string) (SSHTransport, error)
	mu        sync.Mutex
	active    map[string]*fileTransfer
}

type fileTransfer struct{ copied, total atomic.Int64 }

func (t *fileTransfer) progress() c.FileTransferProgress {
	return c.FileTransferProgress{Copied: min(t.copied.Load(), t.total.Load()), Total: t.total.Load()}
}

func NewFileTransfers(storage *SQLiteStorage, relay func(context.Context, string) (*RemoteRPCClient, error), transport func(string) (SSHTransport, error)) *FileTransfers {
	return &FileTransfers{storage: storage, relay: relay, transport: transport, active: map[string]*fileTransfer{}}
}

func (f *FileTransfers) Handle(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseFileTransferRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	current := f.active[input.ID]
	if request.Method == "fileTransfer.progress" {
		f.mu.Unlock()
		if current == nil {
			return c.FileTransferProgress{}, nil
		}
		return current.progress(), nil
	}
	if current != nil {
		f.mu.Unlock()
		return nil, errors.New("The transfer is already running")
	}
	transfer := &fileTransfer{}
	f.active[input.ID] = transfer
	f.mu.Unlock()
	defer func() { f.mu.Lock(); delete(f.active, input.ID); f.mu.Unlock() }()
	switch request.Method {
	case c.FileTransferDownloadMethod:
		err = f.download(ctx, input, transfer)
	case c.FileTransferUploadMethod:
		err = f.upload(ctx, input, transfer)
	default:
		return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: "Unsupported file transfer method."}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return transfer.progress(), err
}

// open starts the host's part of a transfer: to send, or to receive files of
// size bytes together.
func (f *FileTransfers) open(ctx context.Context, input c.FileTransferRequest, send bool, size int64) (SSHChannel, error) {
	binding, err := f.storage.ResolveWorktreeBinding(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if binding.Host.Kind != "ssh" {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The Worktree is not on an SSH host.")
	}
	worktree, err := f.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	client, err := f.relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, err
	}
	hello, err := client.Ready(ctx)
	if err != nil {
		return nil, err
	}
	transport, err := f.transport(*binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, err
	}
	job := fileArchiveJob{Root: worktree.Path, Path: input.RelativePath, Send: send, Bytes: size}
	if computer, ok := transport.(*computerTransport); ok {
		return computer.archive(job)
	}
	channel, err := transport.Exec(fileArchiveCommand(client.installed, hello.Platform, job))
	if err != nil {
		return nil, err
	}
	return &relayStream{SSHChannel: channel}, nil
}

// fileArchiveCommand runs the build that this desktop has put on the host,
// whichever one serves it.
func fileArchiveCommand(build, platform string, job fileArchiveJob) string {
	if platform == "win32" {
		return powershellCommand(windowsRelayPrelude(build) + `[Console]::Out.Write('` + relayStreamStart + `');[Console]::Out.Flush();& $bin ` + FileArchiveMode + ` ` + job.argument() + `;exit $LASTEXITCODE`)
	}
	return "/bin/sh -c " + posixQuote(posixRelayPrelude(build)+`umask "$mask"; printf '`+relayStreamStart+`'; exec "$bin" `+FileArchiveMode+` `+job.argument())
}

func readArchiveReply(from *bufio.Reader) (fileArchiveReply, error) {
	var reply fileArchiveReply
	line, err := from.ReadSlice('\n')
	if err == nil {
		err = json.Unmarshal(line, &reply)
	}
	if err != nil {
		return reply, sshPromptError("SSH_DISCONNECTED", "The SSH host ended the transfer.")
	}
	if reply.MaxBytes > 0 {
		return reply, remoteFileTooLarge(reply.MaxBytes)
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

// download copies the folder to a new one here, which appears once it is whole.
func (f *FileTransfers) download(ctx context.Context, input c.FileTransferRequest, transfer *fileTransfer) error {
	folder, err := os.OpenRoot(filepath.Dir(input.Destination))
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	channel, err := f.open(ctx, input, true, 0)
	if err != nil {
		return err
	}
	defer func() { _ = channel.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	stream := bufio.NewReaderSize(channel, 64<<10)
	reply, err := readArchiveReply(stream)
	if err != nil {
		return err
	}
	transfer.total.Store(reply.Bytes)
	name := filepath.Base(input.Destination)
	return readArchive(ctx, countedReader{stream, &transfer.copied}, folder, &name)
}

// upload copies the files and folders into a folder of the Worktree. None of
// them appears there before all have arrived.
func (f *FileTransfers) upload(ctx context.Context, input c.FileTransferRequest, transfer *fileTransfer) error {
	entries, done, err := localArchiveEntries(input.Paths)
	defer done()
	if err != nil {
		return err
	}
	size, err := archiveSize(ctx, entries)
	if err != nil {
		return err
	}
	channel, err := f.open(ctx, input, false, size)
	if err != nil {
		return err
	}
	defer func() { _ = channel.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	transfer.total.Store(size)
	written := make(chan error, 1)
	go func() {
		err := writeArchive(ctx, countedWriter{channel, &transfer.copied}, entries)
		written <- errors.Join(err, channel.CloseWrite())
	}()
	// The host answers once it has the files, or as soon as it refuses them.
	_, err = readArchiveReply(bufio.NewReader(channel))
	_ = channel.Close()
	sent := <-written
	if err == nil {
		// It has them all, whatever became of the end of the stream.
		return nil
	}
	// What stopped the reading here explains more than the host's view of it.
	// Writing fails whenever the host stops first.
	var local *os.PathError
	if errors.As(sent, &local) && local.Op != "write" {
		return sent
	}
	return err
}

// localArchiveEntries opens what the person chose to upload, each under a name
// of its own.
func localArchiveEntries(paths []string) (entries []archiveEntry, done func(), err error) {
	done = func() {
		for _, entry := range entries {
			_ = entry.root.Close()
		}
	}
	taken := map[string]bool{}
	for _, chosen := range paths {
		chosen = filepath.Clean(chosen)
		// A link that was chosen itself stands for what it leads to.
		target, err := filepath.EvalSymlinks(chosen)
		if err != nil {
			return entries, done, err
		}
		root, err := os.OpenRoot(filepath.Dir(target))
		if err != nil {
			return entries, done, err
		}
		base, name := filepath.Base(chosen), ""
		for number := 0; name == "" || taken[strings.ToLower(name)]; number++ {
			name = copiedFileName(base, number)
		}
		taken[strings.ToLower(name)] = true
		entries = append(entries, archiveEntry{root, path.Clean(filepath.ToSlash(filepath.Base(target))), name})
	}
	return entries, done, nil
}

type countedReader struct {
	io.Reader
	count *atomic.Int64
}

func (r countedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.count.Add(int64(n))
	return n, err
}

type countedWriter struct {
	io.Writer
	count *atomic.Int64
}

func (w countedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.count.Add(int64(n))
	return n, err
}
