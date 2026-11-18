package main

import (
	"bytes"
	"image"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

var githubAuthorUsername = regexp.MustCompile(`(?i)^(?:[0-9]+\+)?([a-z0-9][a-z0-9-]{0,38})@users\.noreply\.github\.com$`)

type sourceAuthorAvatar struct {
	image n.ImageSource
}

var sourceAvatarHTTP = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || req.URL.Scheme != "https" ||
			(req.URL.Host != "github.com" && req.URL.Host != "avatars.githubusercontent.com") {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func (d *desktop) sourceGitHubAuthorAvatar(email string) n.ImageSource {
	noreply := githubAuthorUsername.FindStringSubmatch(strings.TrimSpace(email))
	if noreply == nil {
		return nil
	}
	name := strings.ToLower(noreply[1])
	cache := d.sourceControl.avatars
	if avatar := cache[name]; avatar != nil {
		return avatar.image
	}
	if cache == nil || len(cache) >= 128 {
		cache = make(map[string]*sourceAuthorAvatar)
		d.sourceControl.avatars = cache
	}
	avatar := &sourceAuthorAvatar{}
	cache[name] = avatar
	go func() {
		response, err := sourceAvatarHTTP.Get("https://github.com/" + name + ".png?size=64")
		if err != nil {
			return
		}
		defer func() { _ = response.Body.Close() }()
		const limit = 256 << 10
		if response.StatusCode != http.StatusOK {
			return
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil || len(data) > limit {
			return
		}
		config, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width > 512 || config.Height > 512 {
			return
		}
		decoded, err := n.DecodeImage(data)
		if err == nil {
			mygo.RunOnMain(func() {
				avatar.image = decoded
				d.window.Invalidate()
			})
		}
	}()
	return nil
}

var (
	githubCommitID    = regexp.MustCompile(`(?i)^[0-9a-f]{4,128}$`)
	githubPathSegment = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	githubSCPRemote   = regexp.MustCompile(`(?i)^(?:[^@\s/:]+@)?github\.com:([^/\s]+)/([^/\s?#]+)(?:[?#].*)?$`)
)

// Build a GitHub link from validated path segments, never from the original remote URL.
func sourceGitHubRepositoryURL(remotes []c.SourceControlRemote) string {
	preferred := slices.Clone(remotes)
	slices.SortStableFunc(preferred, func(a, b c.SourceControlRemote) int {
		if a.Name == "origin" && b.Name != "origin" {
			return -1
		}
		if a.Name != "origin" && b.Name == "origin" {
			return 1
		}
		return 0
	})
	for _, remote := range preferred {
		for _, raw := range []string{remote.FetchURL, remote.PushURL} {
			owner, repo := sourceGitHubRepo(raw)
			if owner != "" {
				return "https://github.com/" + owner + "/" + repo
			}
		}
	}
	return ""
}

func sourceGitHubRepo(raw string) (owner, repo string) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", ""
		}
		segments := strings.FieldsFunc(u.EscapedPath(), func(r rune) bool { return r == '/' })
		if len(segments) != 2 {
			return "", ""
		}
		owner, repo = segments[0], segments[1]
	} else if matches := githubSCPRemote.FindStringSubmatch(raw); matches != nil {
		owner, repo = matches[1], matches[2]
	}
	if strings.HasSuffix(strings.ToLower(repo), ".git") {
		repo = repo[:len(repo)-4]
	}
	if !githubPathSegment.MatchString(owner) || !githubPathSegment.MatchString(repo) ||
		owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", ""
	}
	return owner, repo
}
