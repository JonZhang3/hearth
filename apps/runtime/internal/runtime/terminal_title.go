package runtime

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type nativeAgentTitle struct {
	text   string
	native bool
}

type terminalTitleReader func(context.Context, string, string) nativeAgentTitle

type terminalTitleJob struct{ cancel context.CancelFunc }

var (
	placeholderAgentTitle = regexp.MustCompile(`^(New session|Child session) - [0-9]{4}-`)
	codexStateDatabase    = regexp.MustCompile(`^state_([0-9]+)\.sqlite$`)
	openCodeTitleID       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)
)

func normalizeNativeAgentTitle(value string) string {
	value = strings.Join(strings.FieldsFunc(value, func(r rune) bool {
		return r <= 0x1f || r == 0x7f || unicode.IsSpace(r)
	}), " ")
	runes := []rune(value)
	return string(runes[:min(len(runes), 80)])
}

func providerNativeTitle(value string) nativeAgentTitle {
	title := normalizeNativeAgentTitle(value)
	if title == "" || placeholderAgentTitle.MatchString(title) {
		return nativeAgentTitle{}
	}
	return nativeAgentTitle{text: title, native: true}
}

func (a *terminalActivity) applyTitle(title nativeAgentTitle) {
	if title.text != "" && (title.native || a.title.text == "") {
		a.title = title
	}
}

func hookTitle(kind, event string, data, props map[string]any) nativeAgentTitle {
	for _, fields := range []map[string]any{data, props} {
		title := providerNativeTitle(hookText(fields, "customTitle", "aiTitle", "session_title", "thread_name", "threadName"))
		if title.text != "" {
			return title
		}
	}
	if kind == "opencode" && (event == "sessioncreated" || event == "sessionupdated") {
		info, _ := props["info"].(map[string]any)
		title := hookText(info, "title")
		if title == "" {
			title = hookText(props, "title")
		}
		return providerNativeTitle(title)
	}
	if event == "userpromptsubmit" || event == "beforeagentstart" {
		prompt := hookText(data, "prompt")
		if prompt == "" {
			prompt = hookText(props, "prompt")
		}
		return nativeAgentTitle{text: normalizeNativeAgentTitle(prompt)}
	}
	return nativeAgentTitle{}
}

func (h *AgentHooks) setTerminalTitleReader(token string, reader terminalTitleReader) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil {
		b.stopTitleRead()
		b.lookup = reader
	}
}

func (b *hookBinding) stopTitleRead() {
	if b.job != nil {
		b.job.cancel()
		b.job = nil
	}
}

// readTerminalTitle starts bounded reads after a successful turn. The Provider
// may commit the generated title after its done event. h.mu must be held.
func (h *AgentHooks) readTerminalTitle(b *hookBinding) {
	a := b.activity
	if b.lookup == nil || b.job != nil || a.ended || a.kind == "opencode" && a.title.native {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	job := &terminalTitleJob{cancel: cancel}
	b.job = job
	reader := b.lookup
	go func() {
		defer cancel()
		defer func() {
			h.mu.Lock()
			if b.job == job {
				b.job = nil
			}
			h.mu.Unlock()
		}()
		delays := []time.Duration{0, 350 * time.Millisecond, time.Second, 3 * time.Second}
		if a.kind == "opencode" {
			delays = delays[:1] // Later titles arrive via session.updated.
		}
		for _, delay := range delays {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			title := reader(ctx, a.session, a.sessionFile)
			h.mu.Lock()
			current := b.job == job && ctx.Err() == nil && !h.closed
			// A newer hook title takes precedence over a read already in flight.
			if current && (a.title == b.activity.title || !b.activity.title.native) {
				b.activity.applyTitle(title)
				b.captureRecovery()
			}
			h.mu.Unlock()
			if !current || title.native && title != a.title {
				return
			}
		}
	}()
}

func (service *ChatService) providerTerminalTitleReader(config c.ProviderInstanceConfig, env map[string]string, home, cwd string, args []string) terminalTitleReader {
	directory := hookTarget(config.Kind, env, home, cwd).Directory
	switch config.Kind {
	case "codex":
		// Every account of an instance shares its databases.
		databases := directory
		if path := env["CODEX_SQLITE_HOME"]; filepath.IsAbs(path) {
			databases = path
		}
		return func(ctx context.Context, id, _ string) nativeAgentTitle {
			return readCodexTerminalTitle(ctx, directory, databases, id)
		}
	case "claude", "pi":
		root := filepath.Join(directory, "projects")
		var explicitFile string
		if config.Kind == "pi" {
			root, explicitFile = providerPiTerminalFiles(directory, env, home, cwd, args)
		}
		return func(_ context.Context, id, file string) nativeAgentTitle {
			return readTerminalTranscriptTitle(config.Kind, root, explicitFile, file, id)
		}
	case "grok":
		return func(_ context.Context, id, _ string) nativeAgentTitle {
			return providerNativeTitle(grokSessionTitle(directory, id))
		}
	case "opencode":
		return func(ctx context.Context, id, _ string) nativeAgentTitle {
			if !openCodeTitleID.MatchString(id) {
				return nativeAgentTitle{}
			}
			conn, cleanup, err := service.openCodeWorktree(ctx, config, cwd, maps.Clone(env))
			if err != nil {
				return nativeAgentTitle{}
			}
			defer cleanup()
			result, err := conn.session(ctx, id)
			if err != nil || result.ID != id {
				return nativeAgentTitle{}
			}
			return providerNativeTitle(result.Title)
		}
	}
	return nil
}

func providerPiTerminalFiles(directory string, env map[string]string, home, cwd string, args []string) (root, explicitFile string) {
	// Pi writes sessions where its environment says, as an account does
	// to share them with the Provider's own sign-in, unless a flag says.
	root = filepath.Join(directory, "sessions")
	if value := env["PI_CODING_AGENT_SESSION_DIR"]; value != "" {
		root = ExpandProviderHome(value, home, cwd)
	}
	for i, arg := range args {
		flag, value, equals := strings.Cut(arg, "=")
		if !equals && i+1 < len(args) {
			value = args[i+1]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			continue
		}
		switch flag {
		case "--session-dir":
			root = ExpandProviderHome(value, home, cwd)
		case "--session":
			explicitFile = ExpandProviderHome(value, home, cwd)
		}
	}
	return
}

// readCodexTerminalTitle prioritizes the live SQLite title, including its WAL,
// and supports older Codex homes whose titles only exist in the JSONL index.
func readCodexTerminalTitle(ctx context.Context, home, databaseHome, id string) nativeAgentTitle {
	files, _ := os.ReadDir(databaseHome)
	type versionedDB struct {
		name    string
		version int
	}
	var databases []versionedDB
	for _, file := range files {
		match := codexStateDatabase.FindStringSubmatch(file.Name())
		if len(match) != 0 && file.Type().IsRegular() {
			version, err := strconv.Atoi(match[1])
			if err == nil {
				databases = append(databases, versionedDB{file.Name(), version})
			}
		}
	}
	slices.SortFunc(databases, func(a, b versionedDB) int { return b.version - a.version })
	for _, file := range databases {
		path := filepath.ToSlash(filepath.Join(databaseHome, file.name))
		location := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(path, "/"), RawQuery: "mode=ro"}
		db, err := sql.Open("sqlite", location.String())
		if err != nil {
			continue
		}
		var name string
		err = db.QueryRowContext(ctx, "SELECT name FROM threads WHERE id = ? LIMIT 1", id).Scan(&name)
		_ = db.Close()
		if err == nil {
			if title := providerNativeTitle(name); title.text != "" {
				return title
			}
		}
	}
	var title nativeAgentTitle
	readNativeTitleRecords(home, "session_index.jsonl", 8<<20, nil, func(record map[string]any) bool {
		if hookText(record, "id") == id {
			if candidate := providerNativeTitle(hookText(record, "thread_name", "title")); candidate.text != "" {
				title = candidate
			}
		}
		return true
	})
	return title
}

func terminalTranscriptLocation(root, explicitFile, file string) (directory, relative string, ok bool) {
	if !filepath.IsAbs(file) || !strings.EqualFold(filepath.Ext(file), ".jsonl") || strings.IndexFunc(file, unicode.IsControl) >= 0 {
		return "", "", false
	}
	if explicitFile != "" && filepath.Clean(file) == filepath.Clean(explicitFile) {
		root = filepath.Dir(explicitFile)
	}
	relative, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(relative) {
		// Managed accounts can expose the same transcript directory through a
		// symlink. Accept the canonical location only under that same root.
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", "", false
		}
		relative, err = filepath.Rel(canonical, file)
		if err != nil || !filepath.IsLocal(relative) {
			return "", "", false
		}
	}
	return root, relative, true
}

func readTerminalTranscriptTitle(kind, root, explicitFile, file, id string) nativeAgentTitle {
	root, relative, ok := terminalTranscriptLocation(root, explicitFile, file)
	if !ok {
		return nativeAgentTitle{}
	}
	var custom, generated, native, prompt nativeAgentTitle
	var validateHeader func(map[string]any) bool
	if kind == "pi" {
		validateHeader = func(record map[string]any) bool {
			return hookText(record, "type") == "session" && hookText(record, "id") == id
		}
	}
	readNativeTitleRecords(root, relative, 4<<20, validateHeader, func(record map[string]any) bool {
		kindOfRecord := hookText(record, "type")
		session := hookText(record, "sessionId")
		if kindOfRecord == "session" {
			session = hookText(record, "id", "sessionId")
		}
		if session != "" && session != id || kind == "claude" && session == "" && filepath.Base(file) != id+".jsonl" {
			return true
		}
		update := func(target *nativeAgentTitle, fields ...string) {
			if candidate := providerNativeTitle(hookText(record, fields...)); candidate.text != "" {
				*target = candidate
			}
		}
		if kind == "claude" {
			switch kindOfRecord {
			case "custom-title":
				update(&custom, "customTitle")
			case "ai-title":
				update(&generated, "aiTitle")
			case "agent-name":
				update(&native, "agentName")
			}
		} else if kindOfRecord == "session_info" {
			native = providerNativeTitle(hookText(record, "name", "title"))
		} else if kindOfRecord == "session" {
			update(&native, "name", "title")
		}
		if prompt.text == "" && (kindOfRecord == "message" || kindOfRecord == "user") {
			message, _ := record["message"].(map[string]any)
			if hookText(message, "role") == "user" {
				prompt.text = terminalTranscriptPrompt(message["content"])
			}
		}
		return true
	})
	for _, title := range []nativeAgentTitle{custom, generated, native, prompt} {
		if title.text != "" {
			return title
		}
	}
	return nativeAgentTitle{}
}

func terminalTranscriptPrompt(content any) string {
	if text, ok := content.(string); ok {
		return normalizeNativeAgentTitle(text)
	}
	parts, _ := content.([]any)
	var text []string
	for _, part := range parts {
		record, _ := part.(map[string]any)
		if hookText(record, "type") == "text" {
			text = append(text, hookText(record, "text"))
		}
	}
	return normalizeNativeAgentTitle(strings.Join(text, " "))
}

// Title-only reads stay under the launch's configured root and never load an
// unbounded transcript. A symlink cannot widen this root.
func readNativeTitleRecords(directory, relative string, limit int64, validateHeader, consume func(map[string]any) bool) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	file, err := root.Open(relative)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	if validateHeader != nil {
		line, err := bufio.NewReaderSize(file, 16<<10).ReadSlice('\n')
		var record map[string]any
		if err != nil && err != io.EOF || json.Unmarshal(line, &record) != nil || !validateHeader(record) {
			return
		}
	}
	offset := max(info.Size()-limit, 0)
	data, err := io.ReadAll(io.NewSectionReader(file, offset, min(info.Size(), limit)))
	if err != nil {
		return
	}
	if offset > 0 {
		_, data, _ = bytes.Cut(data, []byte{'\n'})
	}
	for len(data) != 0 {
		var line []byte
		line, data, _ = bytes.Cut(data, []byte{'\n'})
		var record map[string]any
		if json.Unmarshal(line, &record) == nil && !consume(record) {
			return
		}
	}
}
