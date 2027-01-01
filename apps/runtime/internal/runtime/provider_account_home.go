package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// accountHome is how a Provider keeps one account in a directory of its own,
// over the instance's shared data directory: the account's directory keeps
// its sign-in and links every other entry to the shared one, so settings,
// conversations, skills and plugins are the same for every account.
type accountHome struct {
	provider string
	// signIn is the file holding the account's sign-in. It must stay the
	// account's own file: linked, two accounts would sign in as one.
	signIn string
	// private reports entries an account keeps to itself: its sign-in and
	// what depends on it. A linked one is removed.
	private func(name string) bool
	// local entries belong to the directory that writes them, as scratch
	// space and the endpoints of running processes. They are left alone.
	local []string
	// created are shared directories made before linking, so an account
	// links them even before the Provider first writes them.
	created []string
	// merged hold one file per conversation: an account that kept its own
	// copy moves its files into the shared directory.
	merged []string
	// kept stay the account's own when it already has them, as Codex
	// worktrees whose checkouts point into them.
	kept []string
}

// materialize links the account directory to the shared directory. An entry
// the account holds itself, left by an earlier layout or by the Provider
// running before it was linked, is never deleted: conversations move into the
// shared directory, kept entries stay, and anything else is set aside beside
// the link.
func (h accountHome) materialize(shared, account string) error {
	if sameAccountPath(shared, account) {
		return &c.RuntimeError{Code: "INVALID_PROVIDER_CONFIG", Message: fmt.Sprintf("The %s account directory must differ from the shared one.", h.provider)}
	}
	if err := os.MkdirAll(account, 0o700); err != nil {
		return err
	}
	for _, name := range h.created {
		if err := os.MkdirAll(filepath.Join(shared, name), 0o777); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(shared)
	if err != nil {
		return err
	}
	names := slices.Clone(h.created)
	for _, entry := range entries {
		name := entry.Name()
		if !h.private(name) && !slices.Contains(h.local, name) && name != managedProviderAccountMarker && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	own, err := os.ReadDir(account)
	if err != nil {
		return err
	}
	copies := readAccountCopies(account)
	for _, entry := range own {
		name := entry.Name()
		if name == h.signIn || slices.Contains(names, name) || slices.Contains(h.local, name) {
			continue
		}
		path := filepath.Join(account, name)
		target, linked := accountLinkTarget(path)
		switch {
		case linked && (h.private(name) || filepath.Base(target) == name):
			// It led to a shared entry that is gone, or to the home the
			// instance had before.
			if err := os.Remove(path); err != nil {
				return err
			}
		case !linked && copies[name] != "" && copies[name] == accountFileDigest(path):
			// An unchanged copy goes with the shared file it was made of.
			if err := os.Remove(path); err != nil {
				return err
			}
			delete(copies, name)
		}
	}
	for _, name := range names {
		if err := h.link(shared, account, name, copies); err != nil {
			return err
		}
	}
	if err := saveAccountCopies(account, copies); err != nil {
		return err
	}
	if _, linked := accountLinkTarget(filepath.Join(account, h.signIn)); linked {
		return &c.RuntimeError{Code: "INVALID_PROVIDER_CONFIG", Message: fmt.Sprintf("The %s account directory %s must keep %s as its own file.", h.provider, account, h.signIn)}
	}
	return nil
}

func (h accountHome) link(shared, account, name string, copies map[string]string) error {
	target, link := filepath.Join(shared, name), filepath.Join(account, name)
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() && !accountFileLinks() {
		digest, err := syncAccountFile(target, link, copies[name])
		if err == nil {
			copies[name] = digest
		}
		return err
	}
	delete(copies, name)
	if current, linked := accountLinkTarget(link); linked {
		if sameAccountPath(current, target) {
			return nil
		}
		if err := os.Remove(link); err != nil {
			return err
		}
	} else if info, err := os.Lstat(link); err == nil {
		if info.IsDir() && slices.Contains(h.merged, name) {
			if err := mergeAccountDirectory(link, target); err != nil {
				return err
			}
		}
		if _, err := os.Lstat(link); err == nil {
			if slices.Contains(h.kept, name) {
				return nil
			}
			if err := setAsideAccountEntry(link); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err := createAccountLink(target, link)
	if err != nil && runtime.GOOS == "windows" && !slices.Contains(h.created, name) {
		// Windows links a file only with Developer Mode. The account then
		// keeps its own copy of the file instead of failing.
		log.Printf("%s account keeps its own %s: %v", h.provider, name, err)
		return nil
	}
	return err
}

// accountFileLinks reports whether this machine links files. Windows does
// only with Developer Mode; a junction links directories alone.
var accountFileLinks = sync.OnceValue(func() bool {
	if runtime.GOOS != "windows" {
		return true
	}
	directory, err := os.MkdirTemp("", "hearth-link-probe-")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(directory) }()
	target := filepath.Join(directory, "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		return false
	}
	return os.Symlink(target, filepath.Join(directory, "link")) == nil
})

// accountCopies names, in an account directory, the shared files it holds
// copies of, with the digest each had when both last agreed.
const accountCopies = ".hearth-shared-copies.json"

func readAccountCopies(account string) map[string]string {
	copies := map[string]string{}
	if raw, err := os.ReadFile(filepath.Join(account, accountCopies)); err == nil {
		_ = json.Unmarshal(raw, &copies)
	}
	if copies == nil {
		copies = map[string]string{}
	}
	return copies
}

func saveAccountCopies(account string, copies map[string]string) error {
	path := filepath.Join(account, accountCopies)
	if len(copies) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if maps.Equal(copies, readAccountCopies(account)) {
		return nil
	}
	raw, err := json.Marshal(copies)
	if err != nil {
		return err
	}
	return replaceAccountFile(path, raw)
}

func accountContentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// accountFileDigest digests a regular file, or returns "".
func accountFileDigest(path string) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return accountContentDigest(content)
}

// syncAccountFile keeps the account's copy of a shared file it cannot link
// the same as that file, and returns the digest both then have. agreed is
// the digest they last shared: whichever side changed since is copied to the
// other. The account's copy is set aside when both changed, or when they
// differ without ever having agreed.
func syncAccountFile(target, link, agreed string) (string, error) {
	content, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	digest := accountContentDigest(content)
	if _, linked := accountLinkTarget(link); linked {
		if err := os.Remove(link); err != nil {
			return "", err
		}
	} else if own, err := os.ReadFile(link); err == nil {
		switch accountContentDigest(own) {
		case digest:
			return digest, nil
		case agreed:
		default:
			if digest == agreed {
				// The shared file may itself be a link, as into dotfiles.
				if target, err = filepath.EvalSymlinks(target); err != nil {
					return "", err
				}
				return accountContentDigest(own), replaceAccountFile(target, own)
			}
			if err := setAsideAccountEntry(link); err != nil {
				return "", err
			}
		}
	} else if info, statErr := os.Lstat(link); statErr == nil {
		if !info.Mode().IsRegular() {
			if err := setAsideAccountEntry(link); err != nil {
				return "", err
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}
	return digest, replaceAccountFile(link, content)
}

func replaceAccountFile(path string, content []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	_, writeErr := temporary.Write(content)
	if err := errors.Join(writeErr, temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

// accountLinkTarget reads a symbolic link or Windows junction.
func accountLinkTarget(path string) (string, bool) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target), true
}

func sameAccountPath(a, b string) bool { return accountPathKey(a) == accountPathKey(b) }

// accountPathKey compares paths the way the file system does.
func accountPathKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// mergeAccountDirectory moves what from holds into into, keeping every file
// into already has, and removes from once it is empty.
func mergeAccountDirectory(from, into string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		source, destination := filepath.Join(from, entry.Name()), filepath.Join(into, entry.Name())
		existing, err := os.Lstat(destination)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// What cannot move stays, and the account with it: setting it
			// aside would hide its conversations.
			if err := moveAccountEntry(source, destination, entry); err != nil {
				return err
			}
		case err != nil:
			return err
		case entry.IsDir() && existing.IsDir():
			if err := mergeAccountDirectory(source, destination); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(from); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("Account directory keeps %s: %v", from, err)
	}
	return nil
}

// moveAccountEntry moves an entry, copying it when the shared directory is on
// another volume.
func moveAccountEntry(source, destination string, entry os.DirEntry) error {
	renamed := os.Rename(source, destination)
	if renamed == nil {
		return nil
	}
	switch {
	case entry.IsDir():
		if err := os.Mkdir(destination, 0o700); err != nil {
			return errors.Join(renamed, err)
		}
		return mergeAccountDirectory(source, destination)
	case entry.Type().IsRegular():
		if err := copyAccountFile(source, destination); err != nil {
			return errors.Join(renamed, err)
		}
	case entry.Type()&os.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err == nil {
			err = os.Symlink(target, destination)
		}
		if err != nil {
			return errors.Join(renamed, err)
		}
	default:
		return renamed
	}
	return os.Remove(source)
}

// copyAccountFile copies a file whole or not at all, with its time, which
// orders conversations.
func copyAccountFile(source, destination string) error {
	from, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	info, err := from.Stat()
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".hearth-move-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	_, copyErr := io.Copy(temporary, from)
	if err := errors.Join(copyErr, temporary.Sync(), temporary.Close()); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(temporary.Name(), info.Mode().Perm()), os.Chtimes(temporary.Name(), info.ModTime(), info.ModTime())); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), destination)
}

// setAsideAccountEntry renames an entry out of the way of a shared link.
func setAsideAccountEntry(path string) error {
	aside := path + ".before-shared"
	for i := 2; ; i++ {
		if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
			break
		}
		aside = path + ".before-shared-" + strconv.Itoa(i)
	}
	return os.Rename(path, aside)
}
