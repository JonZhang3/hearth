package runtime

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func archiveFixture(t *testing.T) (root string, archive []byte) {
	t.Helper()
	root = t.TempDir()
	for name, contents := range map[string]string{"site/index.html": "home", "site/empty/.keep": "", "site/run.sh": "#!/bin/sh"} {
		path := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(contents), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := serveFileArchive(fileArchiveJob{Root: root, Path: "site", Send: true}.argument(), nil, &out); err != nil {
		t.Fatal(err)
	}
	stream := bufio.NewReader(&out)
	if reply, err := readArchiveReply(stream); err != nil || reply.Bytes != int64(len("home#!/bin/sh")) {
		t.Fatal(reply, err)
	}
	archive, err := io.ReadAll(stream)
	if err != nil {
		t.Fatal(err)
	}
	return root, archive
}

// A transfer that breaks off must never look finished, wherever it breaks: the
// person would delete the original, or build from half a folder.
func TestFileTransferCutOffLeavesNothing(t *testing.T) {
	t.Parallel()
	_, archive := archiveFixture(t)
	for cut := 0; cut < len(archive)-1024; cut += 512 {
		folder := t.TempDir()
		var out bytes.Buffer
		if err := serveFileArchive(fileArchiveJob{Root: folder}.argument(), bytes.NewReader(archive[:cut]), &out); err != nil {
			t.Fatal(err)
		}
		if _, err := readArchiveReply(bufio.NewReader(&out)); err == nil {
			t.Fatalf("a transfer cut off after %d of %d bytes was reported complete", cut, len(archive))
		}
		if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
			t.Fatalf("a transfer cut off after %d bytes left %v, %v", cut, left, err)
		}
	}
}

// A file that cannot be copied fails the whole transfer. The person learns which
// one it is, or no attempt could ever succeed.
func TestFileTransferNamesTheFileThatFailed(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("every file is readable")
	}
	root, _ := archiveFixture(t)
	if err := os.Chmod(filepath.Join(root, "site/index.html"), 0); err != nil {
		t.Fatal(err)
	}
	unreadable, shrinking := &bytes.Buffer{}, &bytes.Buffer{}
	_ = serveFileArchive(fileArchiveJob{Root: root, Path: "site", Send: true}.argument(), nil, unreadable)

	// The file loses its end after its size was announced.
	path := filepath.Join(root, "log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	folder, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = folder.Close() }()
	shrinking.WriteString("{}\n")
	_ = writeArchive(t.Context(), writerFunc(func(p []byte) (int, error) {
		_ = os.Truncate(path, 1000)
		return shrinking.Write(p)
	}), []archiveEntry{{folder, "log", "log"}})

	for name, sent := range map[string]*bytes.Buffer{"index.html": unreadable, "log": shrinking} {
		stream := bufio.NewReader(sent)
		if _, err := readArchiveReply(stream); err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		into, err := os.OpenRoot(target)
		if err != nil {
			t.Fatal(err)
		}
		err = readArchive(t.Context(), stream, into, nil)
		_ = into.Close()
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a transfer that failed at %s reported %v", name, err)
		}
		if left, err := os.ReadDir(target); err != nil || len(left) != 0 {
			t.Errorf("a failed transfer left %v, %v", left, err)
		}
	}
}

// A host can hold names that this computer cannot. Nothing of such a download may
// appear, least of all one file's contents under the name of another, and the
// person learns which name it is.
func TestFileDownloadRefusesNamesThisComputerCannotKeep(t *testing.T) {
	t.Parallel()
	type refusal struct{ code, name string }
	scenarios := map[string]refusal{"site/a.txt|site/a.txt": {c.FileNameTaken, "site/a.txt"}}
	if runtime.GOOS == "windows" {
		scenarios["site/a.txt|site/A.txt"] = refusal{c.FileNameTaken, "site/A.txt"}
		for _, name := range []string{"site/a:b", "site/what?", `site/sub\file`, "site/con", "C:/file", "site/end.", "site/end ", "site/end./file"} {
			scenarios["site/sub/|"+name] = refusal{c.FileNameUnsupported, name}
		}
	}
	for names, want := range scenarios {
		var archive bytes.Buffer
		writer := tar.NewWriter(&archive)
		headers := []tar.Header{{Name: "site", Typeflag: tar.TypeDir, Mode: 0o755}}
		for _, name := range strings.Split(names, "|") {
			kind := byte(tar.TypeReg)
			if strings.HasSuffix(name, "/") {
				kind = tar.TypeDir
			}
			headers = append(headers, tar.Header{Name: name, Typeflag: kind, Mode: 0o755})
		}
		for _, header := range append(headers, tar.Header{Name: "end", Typeflag: archiveEnd}) {
			if err := writer.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		into, err := os.OpenRoot(target)
		if err != nil {
			t.Fatal(err)
		}
		err = readArchive(t.Context(), &archive, into, nil)
		_ = into.Close()
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != want.code || failure.Details["name"] != want.name {
			t.Errorf("%s: reported %v, want %v", names, err, want)
		}
		if left, err := os.ReadDir(target); err != nil || len(left) != 0 {
			t.Errorf("%s: a refused download left %v, %v", names, left, err)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// An upload must not replace what is in the Worktree.
func TestFileUploadKeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	root, archive := archiveFixture(t)
	if err := os.WriteFile(filepath.Join(root, "site/index.html"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := serveFileArchive(fileArchiveJob{Root: root}.argument(), bytes.NewReader(archive), &out); err != nil {
		t.Fatal(err)
	}
	if _, err := readArchiveReply(bufio.NewReader(&out)); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"site/index.html": "mine", "site copy/index.html": "home", "site copy/empty/.keep": ""} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Fatalf("%s holds %q, %v", name, got, err)
		}
	}
}

// A host is not trusted with this computer's files: a download may write only
// into its own new folder.
func TestFileDownloadStaysInItsFolder(t *testing.T) {
	t.Parallel()
	for name, headers := range map[string][]tar.Header{
		"a parent path":    {{Name: "site/../../stolen", Typeflag: tar.TypeReg}},
		"an absolute path": {{Name: "/stolen", Typeflag: tar.TypeReg}},
		"a link out":       {{Name: "site", Typeflag: tar.TypeDir, Mode: 0o755}, {Name: "site/out", Typeflag: tar.TypeSymlink, Linkname: "../.."}, {Name: "site/out/stolen", Typeflag: tar.TypeReg}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			outside := t.TempDir()
			target := filepath.Join(outside, "downloads")
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			var archive bytes.Buffer
			writer := tar.NewWriter(&archive)
			for _, header := range append(headers, tar.Header{Name: "end", Typeflag: archiveEnd}) {
				if err := writer.WriteHeader(&header); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			folder, err := os.OpenRoot(target)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = folder.Close() }()
			local := "site"
			if err := readArchive(t.Context(), &archive, folder, &local); err == nil {
				t.Fatal("the archive was accepted")
			}
			if _, err := os.Lstat(filepath.Join(outside, "stolen")); !os.IsNotExist(err) {
				t.Fatal("the host wrote outside the download", err)
			}
		})
	}
}
