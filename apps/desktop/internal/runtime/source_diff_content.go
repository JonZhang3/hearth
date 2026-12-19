package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/gogs/chardet"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"
)

// sourceSnapshot is one version of a path: a file's bytes, a symbolic link's
// target, or the commit a submodule stands at.
type sourceSnapshot struct {
	data             string
	exists, tooLarge bool
	symlink          bool
	size             int64
	object, version  string
	commit           string
	dirty            bool
	lfs, lfsMissing  bool
}

// same is whether both versions are known to hold the same content.
func (s *sourceSnapshot) same(other *sourceSnapshot) bool {
	if !s.exists || !other.exists || s.symlink != other.symlink || s.commit != other.commit || s.dirty || other.dirty {
		return false
	}
	if s.version == other.version {
		return true
	}
	return s.commit == "" && !s.lfsMissing && !other.lfsMissing && !s.tooLarge && !other.tooLarge && s.data == other.data
}

// sourceEntry is what Git records for a path: its mode and object.
type sourceEntry struct{ mode, object string }

func (e sourceEntry) exists() bool { return e.object != "" }

const (
	sourceLinkMode      = "120000"
	sourceSubmoduleMode = "160000"
)

// sourceAbsent is whether Git ran and reported that it has no such thing, as
// for a path in a repository without a commit.
func sourceAbsent(ctx context.Context, err error) bool {
	var exit *exec.ExitError
	return ctx.Err() == nil && errors.As(err, &exit)
}

func sourceRevisionEntry(ctx context.Context, dir, revision, path string) (sourceEntry, error) {
	out, err := sourceGit(ctx, dir, "ls-tree", "-z", "--full-tree", revision, "--", path)
	if err != nil {
		return sourceEntry{}, err
	}
	info, name, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\t")
	fields := strings.Fields(info)
	if name != path || len(fields) != 3 || fields[1] == "tree" {
		return sourceEntry{}, nil
	}
	return sourceEntry{mode: fields[0], object: fields[2]}, nil
}

func sourceRevisionFile(ctx context.Context, dir, revision, path string) (sourceSnapshot, error) {
	entry, err := sourceRevisionEntry(ctx, dir, revision, path)
	if err != nil {
		if sourceAbsent(ctx, err) {
			return sourceSnapshot{}, nil
		}
		return sourceSnapshot{}, err
	}
	return readSourceEntry(ctx, dir, entry)
}

func sourceIndexEntry(ctx context.Context, dir, stage, path string) (sourceEntry, error) {
	out, err := sourceGit(ctx, dir, "ls-files", "-s", "-z", "--", path)
	if err != nil {
		return sourceEntry{}, err
	}
	for row := range strings.SplitSeq(out, "\x00") {
		info, name, _ := strings.Cut(row, "\t")
		if fields := strings.Fields(info); name == path && len(fields) == 3 && fields[2] == stage {
			return sourceEntry{mode: fields[0], object: fields[1]}, nil
		}
	}
	return sourceEntry{}, nil
}

func sourceIndexFile(ctx context.Context, dir, stage, path string) (sourceSnapshot, error) {
	entry, err := sourceIndexEntry(ctx, dir, stage, path)
	if err != nil {
		return sourceSnapshot{}, err
	}
	return readSourceEntry(ctx, dir, entry)
}

func readSourceEntry(ctx context.Context, dir string, entry sourceEntry) (sourceSnapshot, error) {
	if !entry.exists() {
		return sourceSnapshot{}, nil
	}
	snapshot := sourceSnapshot{exists: true, object: entry.object, version: entry.object, symlink: entry.mode == sourceLinkMode}
	if entry.mode == sourceSubmoduleMode {
		// The commit belongs to the submodule's repository, not to this one.
		snapshot.object, snapshot.commit = "", entry.object
		return snapshot, nil
	}
	size, err := sourceObjectSize(ctx, dir, entry.object)
	if err != nil {
		return sourceSnapshot{}, err
	}
	snapshot.size = size
	if size > sourceDiffLimit {
		snapshot.tooLarge = true
		return snapshot, nil
	}
	snapshot.data, err = sourceGit(ctx, dir, "cat-file", "blob", entry.object)
	return snapshot, err
}

func sourceObjectSize(ctx context.Context, dir, object string) (int64, error) {
	out, err := sourceGit(ctx, dir, "cat-file", "-s", object)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
}

func sourceWorkingVersion(info os.FileInfo) string {
	return fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size())
}

// sourceWorkingFile reads the Worktree's version, where a submodule is a folder.
func sourceWorkingFile(ctx context.Context, root *os.Root, path string) (sourceSnapshot, error) {
	info, err := root.Lstat(path)
	if err != nil || !info.IsDir() {
		return sourceWorking(root, path)
	}
	if _, err := root.Lstat(path + "/.git"); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return sourceSnapshot{}, err
		}
		// A submodule not checked out here stands where the index says. Any
		// other folder means that the file is gone.
		entry, err := sourceIndexEntry(ctx, root.Name(), "0", path)
		if err != nil || entry.mode != sourceSubmoduleMode {
			return sourceSnapshot{}, err
		}
		return readSourceEntry(ctx, root.Name(), entry)
	}
	dir := filepath.Join(root.Name(), filepath.FromSlash(path))
	head, err := sourceGit(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil && !sourceAbsent(ctx, err) {
		return sourceSnapshot{}, err
	}
	status, err := sourceGit(ctx, dir, "status", "--porcelain", "-z")
	if err != nil {
		return sourceSnapshot{}, err
	}
	snapshot := sourceSnapshot{exists: true, commit: strings.TrimSpace(head), dirty: status != ""}
	snapshot.version = fmt.Sprint(snapshot.commit, snapshot.dirty)
	return snapshot, nil
}

// describeSourceDiff decides how the two versions can be compared, and records
// what the desktop needs to open either of them.
func describeSourceDiff(ctx context.Context, dir, path, previous string, left, right *sourceSnapshot, result *c.SourceControlDiff) error {
	submodule, preview, tooLarge, unreadable := false, false, false, false
	for _, side := range []struct {
		snapshot *sourceSnapshot
		path     string
		out      **c.SourceControlDiffSide
	}{{left, previous, &result.Old}, {right, path, &result.New}} {
		s := side.snapshot
		if !s.exists {
			continue
		}
		if err := resolveSourceLFS(ctx, dir, s); err != nil {
			return err
		}
		mimeType := ""
		if !s.symlink && s.commit == "" {
			mimeType = fileMimeType(side.path)
		}
		*side.out = &c.SourceControlDiffSide{Size: s.size, MimeType: mimeType, Object: s.object, Version: s.version, LFSMissing: s.lfsMissing, Commit: s.commit, Dirty: s.dirty}
		submodule = submodule || s.commit != ""
		tooLarge = tooLarge || s.tooLarge
		unreadable = unreadable || s.lfsMissing
		// An SVG is also text, which is read first unless it is too long.
		preview = preview || sourcePreviewType(mimeType) && (s.tooLarge || mimeType != "image/svg+xml")
	}
	result.Unchanged = left.same(right)
	if left.lfs || right.lfs {
		// Git counted the lines of the pointers.
		result.Additions, result.Deletions = nil, nil
	}
	switch {
	case submodule:
		result.State = "submodule"
	case preview || unreadable:
		result.State = "binary"
	case tooLarge:
		result.State = "too-large"
	default:
		texts, encodings, ok := sourceTexts(left.data, right.data)
		switch {
		case !ok:
			result.State = "binary"
		case len(left.data)+len(right.data) > sourceDiffLimit || len(texts[0])+len(texts[1]) > 2*sourceDiffLimit:
			result.State = "too-large"
		default:
			left.data, right.data = texts[0], texts[1]
			result.State, result.Original, result.Modified = "text", left.data, right.data
			for i, side := range []*c.SourceControlDiffSide{result.Old, result.New} {
				if side != nil {
					side.Encoding = encodings[i]
				}
			}
		}
	}
	return nil
}

// sourcePreviewType is whether the desktop shows this type rather than its
// text. A PDF may look like text, though no one reads it so.
func sourcePreviewType(mimeType string) bool {
	return mimeType == "application/pdf" || strings.HasPrefix(mimeType, "image/") || strings.HasPrefix(mimeType, "audio/") || strings.HasPrefix(mimeType, "video/")
}

// sourceEncodings orders the encodings that fit a text equally well.
var sourceEncodings = []string{"GB18030", "Big5", "Shift_JIS", "EUC-KR", "EUC-JP", "ISO-8859-1", "windows-1252"}

// sourceTexts converts both versions to UTF-8, or reports that one is not text.
func sourceTexts(left, right string) (texts, encodings [2]string, ok bool) {
	texts = [2]string{left, right}
	var legacy []int
	var sample []byte
	for i, data := range texts {
		if strings.HasPrefix(data, "\xff\xfe") || strings.HasPrefix(data, "\xfe\xff") {
			text, err := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().String(data)
			if err != nil || !plainSourceText(text) {
				return texts, encodings, false
			}
			texts[i], encodings[i] = text, "UTF-16"
			continue
		}
		if strings.ContainsRune(data, 0) {
			return texts, encodings, false
		}
		if utf8.ValidString(data) {
			continue
		}
		if !plainSourceText(data) {
			return texts, encodings, false
		}
		legacy = append(legacy, i)
		// Only the lines with other characters tell the encodings apart.
		for line := range strings.Lines(data) {
			if len(sample) > 1<<20 {
				break
			}
			if strings.IndexFunc(line, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
				sample = append(sample, line...)
			}
		}
	}
	if len(legacy) == 0 {
		return texts, encodings, true
	}
	// Both versions of one file are read as the same encoding, so that the
	// shorter one is not mistaken for another.
	candidates, err := chardet.NewTextDetector().DetectAll(sample)
	if err != nil {
		return texts, encodings, false
	}
	// A few characters often fit several encodings equally well, and the
	// detector lists those in no fixed order.
	rank := func(name string) int {
		if i := slices.Index(sourceEncodings, name); i >= 0 {
			return i
		}
		return len(sourceEncodings)
	}
	slices.SortStableFunc(candidates, func(a, b chardet.Result) int {
		return cmp.Or(b.Confidence-a.Confidence, rank(a.Charset)-rank(b.Charset), strings.Compare(a.Charset, b.Charset))
	})
	for _, candidate := range candidates {
		// Below this the detector only says that the bytes could be decoded.
		if candidate.Confidence < 10 {
			continue
		}
		codec, _ := charset.Lookup(candidate.Charset)
		if codec == nil {
			continue
		}
		if decodeSourceTexts(&texts, legacy, codec) {
			for _, i := range legacy {
				encodings[i] = candidate.Charset
			}
			return texts, encodings, true
		}
	}
	return texts, encodings, false
}

func decodeSourceTexts(texts *[2]string, indices []int, codec encoding.Encoding) bool {
	decoded := *texts
	for _, i := range indices {
		text, err := codec.NewDecoder().String(texts[i])
		if err != nil || strings.ContainsRune(text, utf8.RuneError) {
			return false
		}
		decoded[i] = text
	}
	*texts = decoded
	return true
}

// plainSourceText is whether data has none of the control characters that text
// does not use.
func plainSourceText(data string) bool {
	for i := range len(data) {
		if b := data[i]; b < ' ' && !strings.ContainsRune("\t\n\v\f\r\x1b", rune(b)) {
			return false
		}
	}
	return true
}

// resolveSourceLFS replaces a Git LFS pointer with the content it stands for.
func resolveSourceLFS(ctx context.Context, dir string, s *sourceSnapshot) error {
	object, size, ok := sourceLFSPointer(s)
	if !ok {
		return nil
	}
	s.lfs, s.size, s.data = true, size, ""
	s.object, s.version = "lfs:"+object, "lfs:"+object
	file, err := openSourceLFS(ctx, dir, object)
	if errors.Is(err, os.ErrNotExist) {
		s.object, s.lfsMissing = "", true
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if size > sourceDiffLimit {
		s.tooLarge = true
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(file, sourceDiffLimit+1))
	s.data = string(raw)
	return err
}

func sourceLFSPointer(s *sourceSnapshot) (object string, size int64, ok bool) {
	if s.symlink || s.tooLarge || len(s.data) > 1024 || !strings.HasPrefix(s.data, "version https://git-lfs.github.com/spec/") {
		return "", 0, false
	}
	size = -1
	for line := range strings.Lines(s.data) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "oid":
			object = strings.TrimPrefix(value, "sha256:")
		case "size":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				size = n
			}
		}
	}
	return object, size, size >= 0 && len(object) == 64 && strings.Trim(object, "0123456789abcdef") == ""
}

func openSourceLFS(ctx context.Context, dir, object string) (*os.File, error) {
	common, err := sourceGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	storage := filepath.Join(strings.TrimSpace(common), "lfs")
	configured, err := sourceGit(ctx, dir, "config", "--type=path", "--get", "lfs.storage")
	if err != nil && !sourceAbsent(ctx, err) {
		return nil, err
	}
	if path := strings.TrimSpace(configured); path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(strings.TrimSpace(common), path)
		}
		storage = path
	}
	file, err := os.Open(filepath.Join(storage, "objects", object[:2], object[2:4], object))
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.Join(err, os.ErrNotExist)
	}
	return file, nil
}

// sourceObjectContent reads a file version by the identity a Diff gave it.
func sourceObjectContent(ctx context.Context, dir, object string, limit int64) ([]byte, error) {
	if lfs, ok := strings.CutPrefix(object, "lfs:"); ok {
		file, err := openSourceLFS(ctx, dir, lfs)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		raw, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err == nil && int64(len(raw)) > limit {
			err = errors.New("Preview file is too large")
		}
		return raw, err
	}
	size, err := sourceObjectSize(ctx, dir, object)
	if err != nil {
		return nil, err
	}
	if size > limit {
		return nil, errors.New("Preview file is too large")
	}
	content, err := projectGit(ctx, int(limit)+1, true, "-C", dir, "cat-file", "blob", object)
	return []byte(content), err
}
