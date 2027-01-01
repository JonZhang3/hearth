package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	_ "golang.org/x/image/webp"
)

var projectIconPatterns = []string{
	"favicon.svg", "favicon.png", "favicon-*.svg", "favicon-*.png", "favico.svg", "favico.png",
	"icon.svg", "icon.png", "app-icon.svg", "app-icon.png", "apple-touch-icon.png", "apple-touch-icon-*.png",
	"icon-*.png", "android-chrome-*.png", "safari-pinned-tab.svg", "mstile-*.png", "logo.svg", "logo.png", "favicon.ico", "favico.ico",
}
var projectIconDirectories = []string{"public", "static", "priv/static", "assets", "images", "img"}

// ReadProjectIcon examines only bounded, regular files within the local Project.
// It does not read symlink targets or pass repository SVGs through a WebView.
func (p *ProjectAdder) ReadProjectIcon(ctx context.Context, id string) (*c.ProjectIconImage, error) {
	// Serialize reads for this icon without blocking other Project operations
	// while scanning the checkout or waiting on the GitHub fallback.
	value, err := p.iconReads.Run(id, func() (any, error) {
		return p.readProjectIcon(ctx, id)
	})
	return value.(*c.ProjectIconImage), err
}

func (p *ProjectAdder) readProjectIcon(ctx context.Context, id string) (*c.ProjectIconImage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	project, err := p.storage.GetProject(id)
	if err != nil || project == nil {
		return nil, err
	}
	dir := p.iconRoot
	key := sha256.Sum256([]byte(id))
	path := filepath.Join(dir, hex.EncodeToString(key[:])+".bin")
	binding, err := p.storage.GetLocalProjectBinding(id)
	if err != nil || binding == nil {
		return nil, err
	}
	root := canonicalProjectPath(binding.RootPath)
	metadata := project.AutomaticIcon
	icon := findProjectIcon(ctx, root)
	source := "local"
	if icon == nil && metadata != nil {
		// An inaccessible checkout can still display its last known icon.
		// When available, a deleted repository icon must stop appearing.
		info, statErr := os.Stat(root)
		if metadata.Source != "local" || statErr != nil || !info.IsDir() {
			icon = readCachedProjectIcon(path, metadata)
			if icon != nil {
				return icon, nil
			}
		}
	}
	if icon == nil && project.VCS == "git" {
		icon = readProjectGitHubIcon(ctx, root)
		source = "github"
	}
	if icon == nil {
		return nil, ctx.Err()
	}
	revision := projectIconRevision(icon.MIMEType, icon.Data)
	if metadata != nil && metadata.Revision == revision && metadata.Source == source && readCachedProjectIcon(path, metadata) != nil {
		return icon, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".icon-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := tmp.Write(icon.Data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return nil, writeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	p.storage.mu.Lock()
	defer p.storage.mu.Unlock()
	current, err := p.storage.getLocalProjectBindingLocked(id)
	if err != nil {
		return nil, err
	}
	if current == nil || current.RootPath != binding.RootPath || current.VCS != binding.VCS {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(c.ProjectAutomaticIcon{Source: source, MIMEType: icon.MIMEType, Revision: revision})
	_, err = p.storage.conn.ExecContext(ctx, `UPDATE projects SET automatic_icon_json=? WHERE id=?`, string(raw), id)
	return icon, err
}

func readCachedProjectIcon(path string, metadata *c.ProjectAutomaticIcon) *c.ProjectIconImage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, (512<<10)+1))
	if err != nil || len(raw) > 512<<10 || projectIconRevision(metadata.MIMEType, raw) != metadata.Revision {
		return nil
	}
	return &c.ProjectIconImage{MIMEType: metadata.MIMEType, Data: raw}
}

func projectIconRevision(mime string, data []byte) string {
	hash := sha256.New()
	hash.Write([]byte(mime + "\x00"))
	hash.Write(data)
	return hex.EncodeToString(hash.Sum(nil))
}

func findProjectIcon(ctx context.Context, root string) *c.ProjectIconImage {
	budget := 512
	var scan func(string, int) *c.ProjectIconImage
	scan = func(dir string, depth int) *c.ProjectIconImage {
		if ctx.Err() != nil || budget <= 0 || canonicalProjectPath(dir) != dir {
			return nil
		}
		budget--
		entries, _ := os.ReadDir(dir)
		for _, pattern := range projectIconPatterns {
			for _, entry := range entries {
				match, _ := filepath.Match(pattern, strings.ToLower(entry.Name()))
				if !match || !entry.Type().IsRegular() {
					continue
				}
				file := filepath.Join(dir, entry.Name())
				if value := readProjectIconFile(file); value != nil {
					return value
				}
			}
		}
		if depth > 0 {
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				switch entry.Name() {
				case ".git", "node_modules", "dist", "build", ".next", ".nuxt", ".output", "coverage", ".cache", "vendor", "src", "lib", "test", "tests", "__tests__":
					continue
				}
				if value := scan(filepath.Join(dir, entry.Name()), depth-1); value != nil {
					return value
				}
			}
		}
		return nil
	}
	priority := func(base string) *c.ProjectIconImage {
		for _, dir := range projectIconDirectories {
			if v := scan(filepath.Join(base, dir), 2); v != nil {
				return v
			}
		}
		return nil
	}
	if v := priority(root); v != nil {
		return v
	}
	for _, group := range []string{"packages", "apps"} {
		dir := filepath.Join(root, group)
		if canonicalProjectPath(dir) != dir {
			continue
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if ctx.Err() != nil || budget <= 0 {
				break
			}
			if !entry.IsDir() {
				continue
			}
			base := filepath.Join(dir, entry.Name())
			if v := priority(base); v != nil {
				return v
			}
			if v := scan(base, 0); v != nil {
				return v
			}
		}
	}
	return scan(root, 0)
}

func readProjectIconFile(path string) *c.ProjectIconImage {
	const maxBytes = 32 * 1024
	if canonicalProjectPath(path) != path {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxBytes {
		return nil
	}
	mime := ""
	if strings.HasSuffix(strings.ToLower(path), ".svg") && bytes.Contains(bytes.ToLower(raw[:min(1024, len(raw))]), []byte("<svg")) {
		mime = "image/svg+xml"
	} else {
		if len(raw) >= 6 && binary.LittleEndian.Uint32(raw) == 0x00010000 {
			ico := raw
			raw = nil
			best := 0
			for i := 0; i < int(binary.LittleEndian.Uint16(ico[4:])); i++ {
				pos := 6 + 16*i
				if pos+16 > len(ico) {
					break
				}
				w := int(ico[pos])
				if w == 0 {
					w = 256
				}
				count, offset := int(binary.LittleEndian.Uint32(ico[pos+8:])), int(binary.LittleEndian.Uint32(ico[pos+12:]))
				if w > best && offset >= 0 && count >= 8 && offset <= len(ico) && count <= len(ico)-offset && bytes.HasPrefix(ico[offset:], []byte("\x89PNG\r\n\x1a\n")) {
					raw, best = ico[offset:offset+count], w
				}
			}
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width < 1 || cfg.Width != cfg.Height || cfg.Width > 1024 {
			return nil
		}
		mime = "image/" + format
	}
	return &c.ProjectIconImage{MIMEType: mime, Data: raw}
}

var githubProjectRemote = regexp.MustCompile(`(?i)^(?:(?:https?|ssh|git)://(?:[^@/\s]+@)?github\.com/|(?:[^@/\s:]+@)?github\.com:)([a-z0-9][a-z0-9-]{0,38})/[^/\s?#]+(?:[?#].*)?$`)

// Only the public owner slug leaves the local process. Redirects are limited to
// the same two HTTPS hosts, including intermediate hops.
func readProjectGitHubIcon(ctx context.Context, root string) *c.ProjectIconImage {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := projectGit(ctx, 64<<10, true, "-C", root, "remote", "-v")
	if err != nil {
		return nil
	}
	type owner struct {
		name   string
		origin bool
	}
	var owners []owner
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[len(fields)-1] != "(fetch)" {
			continue
		}
		match := githubProjectRemote.FindStringSubmatch(fields[1])
		if len(match) == 2 {
			owners = append(owners, owner{match[1], fields[0] == "origin"})
		}
	}
	slices.SortStableFunc(owners, func(a, b owner) int {
		if a.origin == b.origin {
			return 0
		}
		if a.origin {
			return -1
		}
		return 1
	})
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := strings.ToLower(req.URL.Hostname())
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.Port() != "" || host != "github.com" && host != "avatars.githubusercontent.com" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	seen := map[string]bool{}
	for _, candidate := range owners {
		key := strings.ToLower(candidate.name)
		if seen[key] {
			continue
		}
		if len(seen) == 3 {
			break
		}
		seen[key] = true
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/"+candidate.name+".png?size=64", nil)
		if err != nil {
			continue
		}
		response, err := client.Do(req)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, (512<<10)+1))
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || len(raw) > 512<<10 {
			continue
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err == nil && cfg.Width > 0 && cfg.Width == cfg.Height && cfg.Width <= 1024 {
			return &c.ProjectIconImage{MIMEType: "image/" + format, Data: raw}
		}
	}
	return nil
}
