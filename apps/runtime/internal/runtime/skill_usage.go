package runtime

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/klauspost/compress/zstd"
)

// skillUsage knows when each Skill was last used, read from the sessions the
// Agents record themselves, so that it covers work done outside Hearth. They
// reach gigabytes: each file is read once, and then only what was appended.
type skillUsage struct {
	ctx  context.Context
	file string

	mu       sync.Mutex
	state    skillUsageState
	failures []string // Providers with sessions that could not be read.
	ready    bool     // The sessions were read since Hearth started.
	running  bool
	answered bool // A list went out during the current read.
	read     time.Time
}

// skillUsageState is the cache file. Agents delete old sessions, so a use
// outlives the session it came from.
type skillUsageState struct {
	Version int                         `json:"version"`
	Files   map[string]skillSessionFile `json:"files"`
	// Uses maps how an Agent names a Skill to the Unix time of its last use:
	// "claude:" and "opencode:" names, and "path:" resolved SKILL.md files.
	Uses map[string]int64 `json:"uses"`
}

type skillSessionFile struct {
	Size     int64 `json:"size"`
	Modified int64 `json:"modified"`
	Next     int64 `json:"next"` // Byte offset, or the last update read from a database.
}

const (
	skillUsageVersion  = 2
	skillUsageInterval = time.Minute
	skillUsageReaders  = 4
	maxSkillUseLine    = 1 << 20
)

// TrackUsage reads the Agents' sessions whenever the Skills are listed, until
// ctx ends. file caches the result.
func (s *SkillCatalog) TrackUsage(ctx context.Context, file string) {
	usage := &skillUsage{ctx: ctx, file: file}
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &usage.state) != nil {
		usage.state = skillUsageState{}
	} else if usage.state.Version != skillUsageVersion {
		// Read the sessions again, but keep the uses of those deleted since.
		usage.state.Files = nil
	}
	s.usage = usage
}

func (u *skillUsage) snapshot() (map[string]int64, []string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.answered = true
	return u.state.Uses, u.failures, u.ready // Both are replaced, never changed.
}

// refreshUsage reads new session content in the background, and reports a
// change only if a list already went out without it.
func (s *SkillCatalog) refreshUsage() {
	u := s.usage
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running || u.ready && time.Since(u.read) < skillUsageInterval {
		return
	}
	u.running, u.answered = true, false
	previous := u.state
	go func() {
		next, failures, err := s.readUsage(u.ctx, previous)
		changed := !maps.Equal(next.Uses, previous.Uses)
		if err == nil && (changed || !maps.Equal(next.Files, previous.Files)) {
			if raw, err := json.Marshal(next); err == nil {
				_ = writeFileAtomically(u.file, raw)
			}
		}
		u.mu.Lock()
		u.running = false
		if err != nil {
			u.mu.Unlock()
			return
		}
		notify := u.answered && (changed || !u.ready || !slices.Equal(failures, u.failures))
		u.state, u.failures, u.ready, u.read = next, failures, true, time.Now()
		u.mu.Unlock()
		if notify {
			s.changed()
		}
	}()
}

type skillSession struct {
	path, kind, provider string
	info                 fs.FileInfo
}

// readUsage returns previous with what the sessions gained since, and the
// Providers with sessions it could not read. Those are tried again next time.
func (s *SkillCatalog) readUsage(ctx context.Context, previous skillUsageState) (skillUsageState, []string, error) {
	next := skillUsageState{Version: skillUsageVersion, Files: map[string]skillSessionFile{}, Uses: maps.Clone(previous.Uses)}
	if next.Uses == nil {
		next.Uses = map[string]int64{}
	}
	sessions, failed, err := s.agentSessions(ctx)
	if err != nil {
		return previous, nil, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	queue := make(chan skillSession)
	for range skillUsageReaders {
		wg.Go(func() {
			for session := range queue {
				size, modified := session.info.Size(), session.info.ModTime().UnixNano()
				seen, known := previous.Files[session.path]
				if !known || seen.Size != size || seen.Modified != modified {
					uses := map[string]int64{}
					use := func(key string, at int64) { uses[key] = max(uses[key], at) }
					var err error
					if session.kind == "opencode" {
						seen.Next, err = readOpenCodeSkillUses(ctx, session.path, seen.Next, use)
					} else {
						if seen.Size > size {
							seen.Next = 0 // The file was rewritten.
						}
						seen.Next, err = readSessionSkillUses(ctx, session, s.home, seen.Next, use)
					}
					seen.Size, seen.Modified = size, modified
					mu.Lock()
					for key, at := range uses {
						next.Uses[key] = max(next.Uses[key], at)
					}
					if err != nil {
						if !errors.Is(err, fs.ErrNotExist) {
							failed[session.provider] = true
						}
						mu.Unlock()
						continue
					}
					mu.Unlock()
				}
				mu.Lock()
				next.Files[session.path] = seen
				mu.Unlock()
			}
		})
	}
	for _, session := range sessions {
		queue <- session
	}
	close(queue)
	wg.Wait()
	return next, slices.Sorted(maps.Keys(failed)), ctx.Err()
}

// agentSessions lists the session files of every configured Provider instance
// and account.
func (s *SkillCatalog) agentSessions(ctx context.Context) ([]skillSession, map[string]bool, error) {
	configs, err := s.storage.ListProviders()
	if err != nil {
		return nil, nil, err
	}
	var sessions []skillSession
	failed, seen := map[string]bool{}, map[string]bool{}
	add := func(cfg c.ProviderInstanceConfig, root string) {
		root, err := realpath.Resolve(root)
		if err != nil || seen[root] {
			return
		}
		seen[root] = true
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				failed[cfg.DisplayName] = failed[cfg.DisplayName] || !errors.Is(err, fs.ErrNotExist)
				return nil
			}
			// Codex compresses the sessions it has not touched for a while.
			if entry.Type().IsRegular() && (strings.HasSuffix(path, ".jsonl") || cfg.Kind == "codex" && strings.HasSuffix(path, ".jsonl.zst")) {
				if info, err := entry.Info(); err == nil {
					sessions = append(sessions, skillSession{path, cfg.Kind, cfg.DisplayName, info})
				}
			}
			return nil
		})
	}
	for _, cfg := range configs {
		env, err := BuildProviderEnvironment(cfg, s.environment(), nil, s.home, s.home)
		if err != nil {
			// A Provider that is off may never have been set up.
			failed[cfg.DisplayName] = failed[cfg.DisplayName] || cfg.Enabled
			continue
		}
		userHome := providerHome(cfg.Kind, env, s.home)
		if cfg.Kind == "opencode" {
			data := env["XDG_DATA_HOME"]
			if !filepath.IsAbs(data) {
				data = filepath.Join(userHome, ".local", "share")
			}
			databases, _ := filepath.Glob(filepath.Join(data, "opencode", "opencode*.db"))
			for _, path := range databases {
				// A recent change can be in the write-ahead log alone.
				for _, file := range []string{path + "-wal", path} {
					if info, err := os.Stat(file); err == nil && info.Size() > 0 {
						sessions = append(sessions, skillSession{path, cfg.Kind, cfg.DisplayName, info})
						break
					}
				}
			}
			continue
		}
		dirs := []string{agentConfigDir(cfg, env, userHome, s.home)}
		if cfg.Kind != "pi" {
			accounts, err := s.storage.ListProviderAccounts(cfg.InstanceID)
			failed[cfg.DisplayName] = failed[cfg.DisplayName] || err != nil
			for _, account := range accounts {
				dirs = append(dirs, account.AuthPath)
			}
		}
		for _, dir := range dirs {
			switch cfg.Kind {
			case "claude":
				add(cfg, filepath.Join(dir, "projects"))
			case "codex":
				add(cfg, filepath.Join(dir, "sessions"))
				add(cfg, filepath.Join(dir, "archived_sessions"))
			case "pi":
				add(cfg, filepath.Join(dir, "sessions"))
			}
		}
	}
	maps.DeleteFunc(failed, func(_ string, unread bool) bool { return !unread })
	return sessions, failed, ctx.Err()
}

// readSessionSkillUses reports the Skill uses a session gained after offset,
// and where the next read starts. A line the Agent is still writing is left
// for that read.
func readSessionSkillUses(ctx context.Context, session skillSession, home string, offset int64, use func(string, int64)) (int64, error) {
	f, err := os.Open(session.path)
	if err != nil {
		return offset, err
	}
	defer func() { _ = f.Close() }()
	var content io.Reader = f
	if strings.HasSuffix(session.path, ".zst") {
		// A compressed session is complete, so a changed one is read anew.
		decoder, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return offset, err
		}
		defer decoder.Close()
		content, offset = decoder, 0
	} else if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return offset, err
	}
	reader := bufio.NewReaderSize(content, maxSkillUseLine)
	long := int64(0) // Length read of a line no Skill use is as long as.
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long += int64(len(line))
			if ctx.Err() != nil {
				return offset, ctx.Err()
			}
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return offset, err
		}
		if long == 0 {
			sessionSkillUses(session.kind, line, home, use)
		}
		offset += long + int64(len(line))
		long = 0
		if ctx.Err() != nil {
			return offset, ctx.Err()
		}
	}
}

var (
	claudeSkillCommand = regexp.MustCompile(`<command-name>/([^<\s]+)</command-name>`)

	// A SKILL.md path in a command stands in quotes or a tag, or on its own
	// with its spaces escaped.
	skillFileQuoted = regexp.MustCompile(`["'\x60>]((?:~|\$HOME|\$\{HOME\})?/[^"'\x60<>\r\n]*/SKILL\.md|[A-Za-z]:[\\/][^"'\x60<>\r\n]*[\\/]SKILL\.md)`)
	skillFileBare   = regexp.MustCompile(`(?:~|\$HOME|\$\{HOME\})?/(?:\\[ ()&']|[^\s"'\x60\;|<>(){}$*])+/SKILL\.md|\b[A-Za-z]:[\\/][^\s"'\x60;|&<>(){}$*]*[\\/]SKILL\.md`)
	shellEscape     = regexp.MustCompile(`\\([ ()&'])`)

	// Commands are nested in JSON and source code, each of which escapes them.
	repeatedEscape = regexp.MustCompile(`\\+`)
	sourceEscapes  = strings.NewReplacer(`\"`, `"`, `\n`, "\n", `\r`, "\n", `\t`, "\t")
)

// skillFileMentions returns the installed SKILL.md files that text names.
func skillFileMentions(text, home string) []string {
	text = repeatedEscape.ReplaceAllLiteralString(text, `\`)
	if runtime.GOOS == "windows" {
		text = strings.ReplaceAll(text, `\"`, `"`)
	} else {
		text = sourceEscapes.Replace(text)
	}
	var found []string
	add := func(path string) {
		for _, prefix := range []string{"~", "$HOME", "${HOME}"} {
			if rest, ok := strings.CutPrefix(path, prefix); ok {
				path = home + rest
			}
		}
		if path = skillPath(filepath.Clean(path)); path != "" {
			found = append(found, path)
		}
	}
	for _, match := range skillFileQuoted.FindAllStringSubmatch(text, -1) {
		add(match[1])
	}
	for _, match := range skillFileBare.FindAllString(text, -1) {
		add(shellEscape.ReplaceAllString(match, "$1"))
	}
	return found
}

// sessionSkillUses reads one line of a session. Claude names the Skill it
// loads. Codex and Pi read its file, or receive it when the user names it.
func sessionSkillUses(kind string, line []byte, home string, use func(string, int64)) {
	if kind == "claude" {
		if !bytes.Contains(line, []byte(`"Skill"`)) && !bytes.Contains(line, []byte("<command-name>/")) {
			return
		}
	} else if !bytes.Contains(line, []byte("SKILL.md")) {
		return
	}
	type block struct {
		Type, Name, Text string
		Input            struct{ Skill string }
		Arguments        json.RawMessage
	}
	var record struct {
		Type      string
		Timestamp time.Time
		Message   struct {
			Role    string
			Content json.RawMessage
		}
		Payload struct {
			Type, Role, Name         string
			Arguments, Input, Action json.RawMessage
			Content                  []block
		}
	}
	if json.Unmarshal(line, &record) != nil || record.Timestamp.IsZero() {
		return
	}
	at := record.Timestamp.Unix()
	mention := func(text string) {
		for _, path := range skillFileMentions(text, home) {
			use("path:"+path, at)
		}
	}
	// A Skill the user names arrives in the prompt with its file.
	prompted := func(text string) {
		if strings.HasPrefix(strings.TrimSpace(text), "<skill") {
			header, _, _ := strings.Cut(text, "SKILL.md")
			mention(header + "SKILL.md")
		}
	}
	var blocks []block
	_ = json.Unmarshal(record.Message.Content, &blocks)
	switch kind {
	case "claude":
		var command string
		if record.Type == "user" && json.Unmarshal(record.Message.Content, &command) == nil && strings.HasPrefix(command, "<command-") {
			if match := claudeSkillCommand.FindStringSubmatch(command); match != nil {
				use("claude:"+match[1], at)
			}
		}
		for _, item := range blocks {
			if item.Type == "tool_use" && item.Name == "Skill" && item.Input.Skill != "" {
				use("claude:"+strings.TrimPrefix(item.Input.Skill, "/"), at)
			}
		}
	case "codex":
		call := record.Payload
		switch call.Type {
		case "function_call", "custom_tool_call", "local_shell_call":
			if call.Name != "apply_patch" {
				mention(strings.Join([]string{string(call.Arguments), string(call.Input), string(call.Action)}, " "))
			}
		case "message":
			for _, item := range call.Content {
				if call.Role == "user" {
					prompted(item.Text)
				}
			}
		}
	case "pi":
		for _, item := range blocks {
			if item.Type == "toolCall" && item.Name != "edit" && item.Name != "write" {
				mention(string(item.Arguments))
			} else if item.Type == "text" && record.Message.Role == "user" {
				prompted(item.Text)
			}
		}
	}
}

// readOpenCodeSkillUses reports the Skill uses OpenCode stored after since,
// and the last update it read.
func readOpenCodeSkillUses(ctx context.Context, path string, since int64, use func(string, int64)) (int64, error) {
	db, err := sql.Open("sqlite", sqliteFileURL(path, "ro"))
	if err != nil {
		return since, err
	}
	defer func() { _ = db.Close() }()
	last := since
	// 2.x keeps its replies in a table of its own, next to the one of 1.x.
	for _, table := range []struct{ name, skill string }{
		{"part", `data LIKE '%"tool":"skill"%'`},
		{"session_part", `type = 'tool' AND data LIKE '%"name":"skill"%'`},
	} {
		latest, err := readOpenCodeSkillParts(ctx, db, table.name, table.skill, since, use)
		if err != nil {
			return since, err
		}
		last = max(last, latest)
	}
	return last, nil
}

func readOpenCodeSkillParts(ctx context.Context, db *sql.DB, table, skill string, since int64, use func(string, int64)) (int64, error) {
	var latest sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT max(time_updated) FROM `+table).Scan(&latest); err != nil {
		for _, other := range []string{"no such table", "no such column", "file is not a database"} {
			if strings.Contains(err.Error(), other) {
				return since, nil // Not a session database this version can have written.
			}
		}
		return since, err
	}
	rows, err := db.QueryContext(ctx, `SELECT time_created, data FROM `+table+` WHERE time_updated >= ? AND `+skill, since)
	if err != nil {
		return since, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var at int64
		var raw []byte
		if err = rows.Scan(&at, &raw); err != nil {
			return since, err
		}
		var part struct {
			Tool, Name string
			State      struct{ Input struct{ Name, ID string } }
		}
		// Arguments still arriving are text, which does not parse here.
		if json.Unmarshal(raw, &part) != nil || mcpFirst(part.Tool, part.Name) != "skill" {
			continue
		}
		if name := mcpFirst(part.State.Input.Name, part.State.Input.ID); name != "" {
			use("opencode:"+name, at/1000)
		}
	}
	return max(since, latest.Int64), rows.Err()
}

// skillLastUsed is when any Agent last used the Skill. names are those of the
// directories and links it is installed under, by which Claude and OpenCode 2
// know it.
func skillLastUsed(uses map[string]int64, item skillRecord, names []string) string {
	if item.path == "" || len(uses) == 0 {
		return ""
	}
	directory := filepath.Base(filepath.Dir(item.path))
	claude := directory
	if strings.Contains(filepath.ToSlash(item.path), "/skills/synced/") {
		claude = claudeSyncedSkills + directory
	} else if item.Scope == "plugin" {
		claude = claudePluginSkill(item.path)
	}
	last := max(uses["path:"+item.path], uses["claude:"+claude], uses["opencode:"+item.Name], uses["opencode:"+directory])
	for _, name := range names {
		last = max(last, uses["claude:"+name], uses["opencode:"+name])
	}
	if last == 0 {
		return ""
	}
	return time.Unix(last, 0).UTC().Format(time.RFC3339)
}
