package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

var githubAuthorUsername = regexp.MustCompile(`(?i)^(?:[0-9]+\+)?([a-z0-9][a-z0-9-]{0,38})@users\.noreply\.github\.com$`)

// sourceAuthorAvatar is the UI-owned state of one author's avatar. It is read
// and written on the main thread only.
type sourceAuthorAvatar struct {
	image   n.ImageSource
	loading bool
	// retryAt holds back another lookup after a failure worth retrying.
	// unresolvedCommit is a commit GitHub could not find; another commit by
	// the same author may still resolve.
	retryAt          time.Time
	unresolvedCommit string
}

const (
	sourceAvatarImageLimit = 256 << 10
	sourceAvatarFoundTTL   = 7 * 24 * time.Hour
	sourceAvatarMissingTTL = 24 * time.Hour
	sourceAvatarRetryDelay = 5 * time.Minute
	sourceAvatarDiskLimit  = 500
)

var sourceAvatarHTTP = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// api.github.com redirects lookups in renamed or transferred repositories.
		switch req.URL.Host {
		case "github.com", "api.github.com", "avatars.githubusercontent.com":
		default:
			return http.ErrUseLastResponse
		}
		if len(via) > 3 || req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// sourceAvatarRecord is one author's cached lookup. A record without Image
// remembers that GitHub links the author to no account, so lookups stay
// within the API rate limit.
type sourceAvatarRecord struct {
	FetchedAt time.Time `json:"fetchedAt"`
	Image     []byte    `json:"image,omitempty"`
}

// sourceAvatarOutcome says what a lookup learned.
type sourceAvatarOutcome int

const (
	sourceAvatarResolved   sourceAvatarOutcome = iota // an image, or no account for the author
	sourceAvatarUnresolved                            // GitHub cannot see this commit
	sourceAvatarFailed                                // a network failure or rate limit
)

// sourceGitHubAuthorAvatar returns the author's GitHub avatar once it is
// loaded. A noreply address names the account directly; any other address is
// resolved through the commit on GitHub, which links it to its account.
func (d *desktop) sourceGitHubAuthorAvatar(repositoryURL, commitID, email string) n.ImageSource {
	email = strings.ToLower(strings.TrimSpace(email))
	login := ""
	if noreply := githubAuthorUsername.FindStringSubmatch(email); noreply != nil {
		login = strings.ToLower(noreply[1])
	} else if email == "" || repositoryURL == "" || !sourceFullCommitID.MatchString(commitID) {
		return nil
	}
	cache := d.sourceControl.avatars
	avatar := cache[email]
	if avatar == nil {
		if cache == nil || len(cache) >= 128 {
			cache = make(map[string]*sourceAuthorAvatar)
			d.sourceControl.avatars = cache
		}
		avatar = &sourceAuthorAvatar{}
		cache[email] = avatar
	}
	if avatar.image != nil || avatar.loading || time.Now().Before(avatar.retryAt) ||
		(avatar.unresolvedCommit != "" && avatar.unresolvedCommit == commitID) {
		return avatar.image
	}
	avatar.loading = true
	go func() {
		data, outcome := sourceLoadAuthorAvatar(repositoryURL, commitID, email, login)
		var decoded n.ImageSource
		if len(data) > 0 {
			if image, err := n.DecodeImage(data); err == nil {
				decoded = image
			}
		}
		mygo.RunOnMain(func() {
			avatar.loading = false
			avatar.unresolvedCommit = ""
			switch outcome {
			case sourceAvatarUnresolved:
				avatar.unresolvedCommit = commitID
			case sourceAvatarFailed:
				avatar.retryAt = time.Now().Add(sourceAvatarRetryDelay)
			default:
				// A resolved author without an account stays without one until
				// the disk record expires; it is not looked up again this session.
				avatar.retryAt = time.Now().Add(sourceAvatarMissingTTL)
			}
			if decoded != nil {
				avatar.image = decoded
				d.window.Invalidate()
			}
		})
	}()
	return nil
}

func sourceLoadAuthorAvatar(repositoryURL, commitID, email, login string) ([]byte, sourceAvatarOutcome) {
	path := sourceAvatarCachePath(email)
	cached, fresh := sourceReadAvatarRecord(path)
	if fresh {
		return cached.Image, sourceAvatarResolved
	}
	data, outcome := sourceFetchAuthorAvatar(repositoryURL, commitID, login)
	if outcome != sourceAvatarResolved {
		// Keep showing an expired image while GitHub cannot refresh it.
		if len(cached.Image) > 0 {
			return cached.Image, sourceAvatarResolved
		}
		return nil, outcome
	}
	sourceWriteAvatarRecord(path, sourceAvatarRecord{FetchedAt: time.Now(), Image: data})
	return data, sourceAvatarResolved
}

func sourceFetchAuthorAvatar(repositoryURL, commitID, login string) ([]byte, sourceAvatarOutcome) {
	avatarURL := "https://github.com/" + login + ".png?size=64"
	if login == "" {
		var outcome sourceAvatarOutcome
		avatarURL, outcome = sourceGitHubCommitAvatarURL(repositoryURL, commitID)
		if outcome != sourceAvatarResolved || avatarURL == "" {
			return nil, outcome
		}
	}
	response, err := sourceAvatarHTTP.Get(avatarURL)
	if err != nil {
		return nil, sourceAvatarFailed
	}
	defer func() { _ = response.Body.Close() }()
	switch {
	case response.StatusCode == http.StatusNotFound && login != "":
		// The noreply address names an account that no longer exists.
		return nil, sourceAvatarResolved
	case response.StatusCode != http.StatusOK:
		return nil, sourceAvatarFailed
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, sourceAvatarImageLimit+1))
	if err != nil {
		return nil, sourceAvatarFailed
	}
	if len(data) > sourceAvatarImageLimit {
		return nil, sourceAvatarResolved
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width > 512 || config.Height > 512 {
		return nil, sourceAvatarResolved
	}
	return data, sourceAvatarResolved
}

var sourceFullCommitID = regexp.MustCompile(`(?i)^[0-9a-f]{40}([0-9a-f]{24})?$`)

// sourceGitHubCommitAvatarURL asks GitHub which account authored a commit. A
// resolved outcome with no URL means GitHub links the commit to no account.
func sourceGitHubCommitAvatarURL(repositoryURL, commitID string) (string, sourceAvatarOutcome) {
	repo, ok := strings.CutPrefix(repositoryURL, "https://github.com/")
	if !ok {
		return "", sourceAvatarUnresolved
	}
	token := sourceGitHubToken()
	response, err := sourceGitHubCommitRequest(repo, commitID, token)
	if err == nil && response.StatusCode == http.StatusUnauthorized && token != "" {
		// A revoked or expired token must not block public repositories.
		_ = response.Body.Close()
		sourceRejectGitHubToken(token)
		response, err = sourceGitHubCommitRequest(repo, commitID, "")
	}
	if err != nil {
		return "", sourceAvatarFailed
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		// A commit not pushed yet, or a repository this client cannot see,
		// says nothing about the author.
		return "", sourceAvatarUnresolved
	default:
		return "", sourceAvatarFailed
	}
	var commit struct {
		Author *struct {
			AvatarURL string `json:"avatar_url"`
		} `json:"author"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&commit); err != nil {
		return "", sourceAvatarFailed
	}
	if commit.Author == nil {
		return "", sourceAvatarResolved
	}
	parsed, err := url.Parse(commit.Author.AvatarURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "avatars.githubusercontent.com" {
		return "", sourceAvatarResolved
	}
	query := parsed.Query()
	query.Set("s", "64")
	parsed.RawQuery = query.Encode()
	return parsed.String(), sourceAvatarResolved
}

func sourceGitHubCommitRequest(repo, commitID, token string) (*http.Response, error) {
	request, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+repo+"/commits/"+commitID, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return sourceAvatarHTTP.Do(request)
}

// sourceGitHubTokenState remembers a usable token, the token GitHub last
// rejected, and when an absent token may be looked for again, so signing in
// to gh after launch takes effect without a restart.
var sourceGitHubTokenState struct {
	sync.Mutex
	token, rejected string
	retryAt         time.Time
}

// sourceGitHubToken authenticates avatar lookups, which reaches private
// repositories and raises the rate limit. Without one, lookups stay anonymous.
func sourceGitHubToken() string {
	state := &sourceGitHubTokenState
	state.Lock()
	defer state.Unlock()
	if state.token != "" || time.Now().Before(state.retryAt) {
		return state.token
	}
	if token := sourceResolveGitHubToken(); token != "" && token != state.rejected {
		state.token = token
	} else {
		state.retryAt = time.Now().Add(time.Minute)
	}
	return state.token
}

func sourceRejectGitHubToken(token string) {
	state := &sourceGitHubTokenState
	state.Lock()
	defer state.Unlock()
	if state.token == token {
		state.token, state.rejected = "", token
		state.retryAt = time.Now().Add(time.Minute)
	}
}

func sourceResolveGitHubToken() string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token
		}
	}
	gh, err := exec.LookPath("gh")
	if err != nil {
		// Apps opened from Finder do not inherit the login shell's PATH.
		for _, candidate := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"} {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				gh, err = candidate, nil
				break
			}
		}
	}
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, "auth", "token", "--hostname", "github.com")
	processes.ConfigureCommand(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	token := strings.TrimSpace(string(output))
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r == 127 }) {
		return ""
	}
	return token
}

// sourceAvatarCacheDir holds downloaded avatars in the platform cache
// directory, which the system may clear: everything there can be fetched again.
func sourceAvatarCacheDir() string {
	root, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	name := "Hearth"
	if developmentBuild == "1" {
		name = "Hearth Dev"
	}
	return filepath.Join(root, name, "avatars")
}

// sourceAvatarCachePath names the record by a hash so author addresses do not
// appear in file names.
func sourceAvatarCachePath(email string) string {
	dir := sourceAvatarCacheDir()
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(email))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
}

// sourceReadAvatarRecord returns the cached record, even an expired one, and
// whether it is still fresh.
func sourceReadAvatarRecord(path string) (sourceAvatarRecord, bool) {
	var record sourceAvatarRecord
	if path == "" {
		return record, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil || len(record.Image) > sourceAvatarImageLimit {
		return sourceAvatarRecord{}, false
	}
	ttl := sourceAvatarMissingTTL
	if len(record.Image) > 0 {
		ttl = sourceAvatarFoundTTL
	}
	age := time.Since(record.FetchedAt)
	return record, age >= 0 && age < ttl
}

func sourceWriteAvatarRecord(path string, record sourceAvatarRecord) {
	if path == "" {
		return
	}
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	temp, err := os.CreateTemp(dir, ".avatar-*")
	if err != nil {
		return
	}
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil || os.Rename(temp.Name(), path) != nil {
		_ = os.Remove(temp.Name())
		return
	}
	sourcePruneAvatarCache(dir)
}

// sourcePruneAvatarCache keeps the most recently written records.
func sourcePruneAvatarCache(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type record struct {
		name    string
		written time.Time
	}
	var records []record
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			records = append(records, record{entry.Name(), info.ModTime()})
		}
	}
	if len(records) <= sourceAvatarDiskLimit {
		return
	}
	slices.SortFunc(records, func(a, b record) int { return b.written.Compare(a.written) })
	for _, stale := range records[sourceAvatarDiskLimit:] {
		_ = os.Remove(filepath.Join(dir, stale.name))
	}
}

func sourceShortCommitID(id string) string {
	if len(id) > 7 {
		return id[:7]
	}
	return id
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
