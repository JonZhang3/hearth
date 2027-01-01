package runtime

import (
	"archive/tar"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// FileArchiveMode runs the Relay as one end of a file transfer. The other end
// is the desktop's Runtime, over an SSH channel of the transfer's own.
const FileArchiveMode = "--file-archive"

// fileArchiveJob is the host's part: to send the entry at Path, or to put what
// it receives into the folder at Path.
type fileArchiveJob struct {
	Root string `json:"root"`
	Path string `json:"path"`
	Send bool   `json:"send"`
	// Bytes is the size of what the host receives, so that it can refuse too much
	// before any of it is sent.
	Bytes int64 `json:"bytes,omitempty"`
}

// fileArchiveReply is the line the host answers with: before the archive it
// sends, or after the one it received.
type fileArchiveReply struct {
	Error string `json:"error,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
	// MaxBytes tells that the files are larger than this limit of the connection.
	MaxBytes int64 `json:"maxBytes,omitempty"`
}

func (j fileArchiveJob) argument() string {
	raw, _ := json.Marshal(j)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// RunFileArchive does the host's part of one transfer.
func RunFileArchive(argument string, in io.Reader, out io.Writer) error {
	// A transfer that is given up closes the streams. The files staged for it
	// must still be removed.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	return serveFileArchive(argument, in, out)
}

func serveFileArchive(argument string, in io.Reader, out io.Writer) error {
	raw, err := base64.RawURLEncoding.DecodeString(argument)
	if err != nil {
		return err
	}
	var job fileArchiveJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	return job.serve(in, out, 0)
}

// serve does the host's part. Files of more than maxBytes together are refused,
// unless that is zero.
func (job fileArchiveJob) serve(in io.Reader, out io.Writer, maxBytes int64) error {
	reply := json.NewEncoder(out)
	job.Path = normalizedFilePath(job.Path)
	if !filepath.IsAbs(job.Root) || !safeFileRelative(job.Path) {
		return reply.Encode(fileArchiveReply{Error: "Invalid transfer path"})
	}
	root, err := os.OpenRoot(job.Root)
	if err != nil {
		return reply.Encode(fileArchiveReply{Error: err.Error()})
	}
	defer func() { _ = root.Close() }()
	ctx := context.Background()
	if job.Send {
		entries := []archiveEntry{{root, job.Path, path.Base(job.Path)}}
		size, err := archiveSize(ctx, entries)
		if err != nil {
			return reply.Encode(fileArchiveReply{Error: err.Error()})
		}
		if maxBytes > 0 && size > maxBytes {
			return reply.Encode(fileArchiveReply{MaxBytes: maxBytes})
		}
		if err := reply.Encode(fileArchiveReply{Bytes: size}); err != nil {
			return err
		}
		return writeArchive(ctx, out, entries)
	}
	if maxBytes > 0 && job.Bytes > maxBytes {
		return reply.Encode(fileArchiveReply{MaxBytes: maxBytes})
	}
	// What the other side said is not relied on.
	limited := &archiveLimit{Reader: in, left: maxBytes + maxBytes/16 + 1<<20}
	if maxBytes > 0 {
		in = limited
	}
	folder, err := root.OpenRoot(filepath.FromSlash(path.Join(".", job.Path)))
	if err == nil {
		err = readArchive(ctx, in, folder, nil)
		_ = folder.Close()
	}
	if limited.exceeded {
		return reply.Encode(fileArchiveReply{MaxBytes: maxBytes})
	}
	if err != nil {
		return reply.Encode(fileArchiveReply{Error: err.Error()})
	}
	return reply.Encode(fileArchiveReply{})
}

// archiveLimit ends an archive that is larger than allowed. It leaves some room
// for the names of the files.
type archiveLimit struct {
	io.Reader
	left     int64
	exceeded bool
}

func (l *archiveLimit) Read(p []byte) (int, error) {
	if l.left <= 0 {
		l.exceeded = true
		return 0, errors.New("the transfer is too large")
	}
	n, err := l.Reader.Read(p[:min(int64(len(p)), l.left)])
	l.left -= int64(n)
	return n, err
}

// archiveEntry is a file or folder to archive under a name of its own.
type archiveEntry struct {
	root       *os.Root
	path, name string
}

// walkArchive visits an entry and what is below it, folders first. Links are
// kept as links, and what is neither file, folder nor link is left out.
func walkArchive(ctx context.Context, e archiveEntry, visit func(archiveEntry, fs.FileInfo) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := e.root.Lstat(e.path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 {
			return visit(e, info)
		}
		return nil
	}
	if err := visit(e, info); err != nil {
		return err
	}
	dir, err := e.root.Open(e.path)
	if err != nil {
		return err
	}
	children, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := walkArchive(ctx, archiveEntry{e.root, path.Join(e.path, child.Name()), path.Join(e.name, child.Name())}, visit); err != nil {
			return err
		}
	}
	return nil
}

func archiveSize(ctx context.Context, entries []archiveEntry) (size int64, err error) {
	for _, entry := range entries {
		if err := walkArchive(ctx, entry, func(_ archiveEntry, info fs.FileInfo) error {
			if info.Mode().IsRegular() {
				size += info.Size()
			}
			return nil
		}); err != nil {
			return 0, err
		}
	}
	return size, nil
}

// writeArchive ends the archive with why it is incomplete, if it is: the other
// side knows nothing else about what went wrong here.
func writeArchive(ctx context.Context, out io.Writer, entries []archiveEntry) error {
	archive := tar.NewWriter(out)
	end := &tar.Header{Name: "end", Typeflag: archiveEnd, Format: tar.FormatPAX}
	failure := writeArchiveEntries(ctx, archive, entries)
	if failure != nil {
		if ctx.Err() != nil {
			return failure
		}
		end.PAXRecords = map[string]string{archiveFailure: failure.Error()}
	}
	err := archive.WriteHeader(end)
	if err == nil {
		err = archive.Close()
	}
	if failure != nil {
		return failure
	}
	return err
}

func writeArchiveEntries(ctx context.Context, archive *tar.Writer, entries []archiveEntry) error {
	for _, entry := range entries {
		if err := walkArchive(ctx, entry, func(e archiveEntry, info fs.FileInfo) error {
			header := &tar.Header{Name: e.name, Mode: int64(info.Mode().Perm()), Format: tar.FormatPAX}
			switch {
			case info.IsDir():
				header.Typeflag = tar.TypeDir
			case info.Mode()&fs.ModeSymlink != 0:
				target, err := e.root.Readlink(e.path)
				if err != nil {
					return err
				}
				header.Typeflag, header.Linkname = tar.TypeSymlink, filepath.ToSlash(target)
			default:
				header.Typeflag, header.Size = tar.TypeReg, info.Size()
			}
			if header.Typeflag != tar.TypeReg {
				return archive.WriteHeader(header)
			}
			file, err := e.root.OpenFile(e.path, fileReadFlags(), 0)
			if err != nil {
				return err
			}
			defer func() { _ = file.Close() }()
			if err := archive.WriteHeader(header); err != nil {
				return err
			}
			copied, err := io.CopyN(archive, contextReader{ctx, file}, header.Size)
			if err != nil && ctx.Err() == nil {
				// The entry has to be full before the archive can say what failed.
				_, _ = io.CopyN(archive, zeroReader{}, header.Size-copied)
			}
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("%s changed while it was read", e.name)
			}
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// archiveEnd marks the end of an archive. tar takes a stream that was cut off
// between two entries for a complete one. archiveFailure on it says why the
// archive is not whole.
const (
	archiveEnd     = tar.TypeFifo
	archiveFailure = "HEARTH.failure"
)

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// readArchive puts an archive's entries into folder. They appear under their
// names only once all have arrived, and never replace what is there: a name
// that is taken gets another, as a copy does. exact refuses that other name.
func readArchive(ctx context.Context, in io.Reader, folder *os.Root, exact *string) (err error) {
	type stagedEntry struct{ staged, name string }
	var staged []stagedEntry
	defer func() {
		for _, entry := range staged {
			_ = folder.RemoveAll(entry.staged)
		}
	}()
	prefix := ".hearth-transfer-" + uuid.NewString()
	archive := tar.NewReader(contextReader{ctx, in})
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
		if header.Typeflag == archiveEnd {
			if failure := header.PAXRecords[archiveFailure]; failure != "" {
				return errors.New(failure)
			}
			break
		}
		name := path.Clean(header.Name)
		if name == "." || name == ".." || path.IsAbs(name) || strings.HasPrefix(name, "../") {
			return fmt.Errorf("invalid name in the transfer: %q", header.Name)
		}
		if !storableName(name) {
			return archiveNameError(c.FileNameUnsupported, "This computer cannot store the name", name)
		}
		top, rest, _ := strings.Cut(name, "/")
		if len(staged) == 0 || staged[len(staged)-1].name != top {
			staged = append(staged, stagedEntry{fmt.Sprintf("%s-%d", prefix, len(staged)), top})
		}
		target := filepath.FromSlash(path.Join(staged[len(staged)-1].staged, rest))
		mode := fs.FileMode(header.Mode).Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			// The folder must take its own files, whatever its mode.
			err = folder.Mkdir(target, mode|0o700)
		case tar.TypeSymlink:
			err = folder.Symlink(filepath.FromSlash(header.Linkname), target)
			if err != nil && goruntime.GOOS == "windows" {
				// Windows lets only some users make links.
				err = nil
			}
		case tar.TypeReg:
			err = writeArchiveFile(folder, target, mode, archive)
		default:
			err = fmt.Errorf("unsupported entry in the transfer: %s", header.Name)
		}
		if errors.Is(err, os.ErrExist) {
			// The staged entry is new, so only the archive itself can have used the
			// name, perhaps in a spelling that is the same one here.
			return archiveNameError(c.FileNameTaken, "Another item takes the same name on this computer", name)
		}
		if err != nil {
			return err
		}
	}
	for _, entry := range staged {
		name := entry.name
		if exact != nil {
			name = *exact
		}
		for number := 1; ; number++ {
			err := renameFileExclusive(folder, entry.staged, name)
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrExist) || exact != nil || number == 10000 {
				return err
			}
			name = copiedFileName(entry.name, number)
		}
	}
	return nil
}

// storableName reports whether every part of a relative path can be a name on
// this computer. Windows takes some of these characters for something else than
// a part of the name, and drops a dot or space at its end, so writing the file
// would not always fail.
func storableName(name string) bool {
	if !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	if goruntime.GOOS != "windows" {
		return true
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsFunc(part, func(r rune) bool {
			return r < ' ' || strings.ContainsRune(`<>:"\|?*`, r)
		}) {
			return false
		}
	}
	return true
}

func archiveNameError(code, message, name string) error {
	return &c.RuntimeError{Code: code, Message: message + ": " + name, Details: map[string]any{"name": name}}
}

func writeArchiveFile(folder *os.Root, target string, mode fs.FileMode, contents io.Reader) error {
	file, err := folder.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, contents)
	return errors.Join(err, file.Close())
}

// copiedFileName names a copy of a file whose own name is taken.
func copiedFileName(name string, number int) string {
	if number == 0 {
		return name
	}
	ext := path.Ext(name)
	suffix := " copy"
	if number > 1 {
		suffix = fmt.Sprintf(" copy %d", number)
	}
	return strings.TrimSuffix(name, ext) + suffix + ext
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
