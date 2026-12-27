package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeConnection is an OpenCode server as seen from one directory.
// OpenCode 2 replaced the whole HTTP API, so each operation below sends the
// request its server understands and returns the same result for both.
type openCodeConnection struct {
	request openCodeRequest
	v2      bool
	version string // What a configured server, or one of 2.x, reports.
	// withoutPlugins tells that Hearth's plugins are not on this server.
	withoutPlugins bool
}

// openCode2Minimum is the first 2.x version a Chat is known to work with.
const openCode2Minimum = "2.4.0"

// openCodeVersion2 tells whether a version a CLI printed is of OpenCode 2. An
// unknown version is taken for 1.x, whose CLI predates the named output.
func openCodeVersion2(printed *string) bool {
	return versionAtLeast(printed, "2.0.0")
}

// openCodeBinaries keeps what each installed CLI last said it is, for when it
// does not answer. Its stamp changes with an update.
var openCodeBinaries sync.Map // stamp -> bool

// openCodeBinaryVersion2 asks the installed CLI, which answers --version
// without opening its database or starting a server. One that does not answer is
// not taken for either version, as each refuses what the other is started with.
func openCodeBinaryVersion2(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) (bool, error) {
	if cfg.Kind != "opencode" || cfg.ServerURL != nil {
		return false, nil
	}
	stamp := openCodeBinaryStamp(cfg.BinaryPath, cwd, env)
	if stamp == "" {
		return false, nil // There is none, which its start reports.
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := providers.RunProbeCommandResult(ctx, cfg.BinaryPath, []string{"--version"}, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: cfg.Kind})
	if err != nil || output.ExitCode != 0 {
		if known, ok := openCodeBinaries.Load(stamp); ok {
			return known.(bool), nil
		}
		diagnostics := &providers.OutputTail{}
		_, _ = io.WriteString(diagnostics, output.Stderr)
		return false, providerStartFailure(errors.New("OpenCode did not tell its version"), diagnostics)
	}
	printed := providers.PrintedVersion(output.Stdout, output.Stderr)
	v2 := openCodeVersion2(&printed)
	openCodeBinaries.Store(stamp, v2)
	return v2, nil
}

// openCodeVersion2Known reads what the CLI last said it is before asking it.
func openCodeVersion2Known(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) (bool, error) {
	if known, ok := openCodeBinaries.Load(openCodeBinaryStamp(cfg.BinaryPath, cwd, env)); ok {
		return known.(bool), nil
	}
	return openCodeBinaryVersion2(ctx, cfg, cwd, env)
}

// openCodeCredentials are the name and password a server of the version takes.
// OpenCode 2 has a fixed name and still reads the older password variable.
func openCodeCredentials(env map[string]string, v2 bool) (string, string) {
	if v2 {
		return "opencode", mcpFirst(env["OPENCODE_PASSWORD"], env["OPENCODE_SERVER_PASSWORD"])
	}
	return mcpFirst(env["OPENCODE_SERVER_USERNAME"], "opencode"), env["OPENCODE_SERVER_PASSWORD"]
}

// openCodeServerVersion asks a configured server which OpenCode it runs. Only
// 1.x reports its health at the first address; 2.x answers there with its web
// page. A server that says neither is left to the 1.x requests to report. known
// tells that the server already showed it is a 2.x one.
func openCodeServerVersion(parent context.Context, endpoint *url.URL, client *http.Client, env map[string]string, known bool) (version string, v2 bool) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	ask := func(path string, v2 bool) (string, int) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.JoinPath(path).String(), nil)
		if err != nil {
			return "", 0
		}
		if user, password := openCodeCredentials(env, v2); password != "" {
			request.SetBasicAuth(user, password)
		}
		response, err := client.Do(request)
		if err != nil {
			return "", 0
		}
		defer func() { _ = response.Body.Close() }()
		var info struct{ Version string }
		kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if response.StatusCode != http.StatusOK || kind != "application/json" || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&info) != nil {
			return "", response.StatusCode
		}
		return info.Version, response.StatusCode
	}
	if !known {
		version, status := ask("/global/health", false)
		if version != "" || status == 0 {
			return version, openCodeVersion2(&version)
		}
	}
	version, _ = ask("/api/info", true)
	return version, known || version != "" // Only 2.x has this address.
}

// openCodeUnsupportedVersion refuses a 2.x server whose API predates the one
// Hearth speaks, before anything is sent to it.
func openCodeUnsupportedVersion(version string) error {
	installed := NormalizeProviderMaintenanceVersion(&version)
	if installed == nil || *installed == "0.0.0" || versionAtLeast(installed, openCode2Minimum) {
		return nil // A version it does not tell, or of a build of its own, is not known to be old.
	}
	return fmt.Errorf("OpenCode %s is too old. Update it to %s or later.", version, openCode2Minimum)
}

// waitOpenCodeMigration waits until OpenCode 2 has converted the history an
// earlier version left, which it does once and reports as it goes. Sessions
// are incomplete before that.
func waitOpenCodeMigration(ctx context.Context, request openCodeRequest, report func(string)) error {
	pending := 0
	for {
		var state struct {
			Status, Error string
			Progress      struct{ Numerator, Denominator float64 }
		}
		if _, err := request(ctx, http.MethodGet, "/api/experimental/migration/v1", nil, &state); err != nil {
			var status openCodeHTTPError
			if errors.As(err, &status) && status == http.StatusNotFound {
				return nil
			}
			return err
		}
		switch state.Status {
		case "error":
			return fmt.Errorf("OpenCode could not convert its earlier conversations: %s", state.Error)
		case "required":
			// A server that never begins must not hold up every Chat.
			if pending++; pending > 60 {
				return errors.New("OpenCode did not convert its earlier conversations")
			}
			report(c.ChatTurnStageMigrating)
		case "running":
			stage := c.ChatTurnStageMigrating
			if total := state.Progress.Denominator; total > 0 {
				stage += fmt.Sprintf(":%d", int(min(state.Progress.Numerator/total, 1)*100))
			}
			report(stage)
		default:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// openCodeAPIError carries what OpenCode 2 says about a refused request.
type openCodeAPIError struct {
	status  openCodeHTTPError
	message string
}

func (err openCodeAPIError) Error() string {
	if err.message == "" {
		return err.status.Error()
	}
	return "OpenCode: " + err.message
}

func (err openCodeAPIError) Unwrap() error { return err.status }

func readOpenCodeAPIError(status int, body io.Reader) error {
	var reply struct{ Message string }
	_ = json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&reply)
	return openCodeAPIError{openCodeHTTPError(status), reply.Message}
}

// openCode2Data sends a request of the 2.x API and returns its data field.
func openCode2Data[T any](ctx context.Context, request openCodeRequest, method, path string, input any) (T, error) {
	var reply struct{ Data T }
	_, err := request(ctx, method, path, input, &reply)
	return reply.Data, err
}

func openCodeNotFound(err error) bool {
	var status openCodeHTTPError
	return errors.As(err, &status) && status == http.StatusNotFound
}

func validOpenCodeID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\?#%")
}

type openCodeModelRef struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

type openCodeRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// openCodeSession is a session in the shape of 2.x. From a 1.x server it holds
// only what both versions report.
type openCodeSession struct {
	ID       string
	ParentID string
	Title    string
	Agent    string
	Model    *openCodeModelRef
	Location struct{ Directory string }
	Fork     struct{ SessionID string }
	Time     struct{ Created, Updated, Archived any }
	// Outcome is how the session's last run ended, empty before the first.
	Outcome     string
	Permissions []openCodeRule
}

// source is the session a fork came from.
func (s openCodeSession) source() string { return mcpFirst(s.Fork.SessionID, s.ParentID) }

func (conn openCodeConnection) session(ctx context.Context, id string) (openCodeSession, error) {
	if !validOpenCodeID(id) {
		return openCodeSession{}, errors.New("Invalid OpenCode session identity")
	}
	if conn.v2 {
		return openCode2Data[openCodeSession](ctx, conn.request, http.MethodGet, "/api/session/"+id, nil)
	}
	return conn.legacySession(ctx, http.MethodGet, "/session/"+id, nil)
}

func (conn openCodeConnection) legacySession(ctx context.Context, method, path string, input any) (openCodeSession, error) {
	var reply struct{ ID, ParentID, Title, Directory string }
	_, err := conn.request(ctx, method, path, input, &reply)
	session := openCodeSession{ID: reply.ID, ParentID: reply.ParentID, Title: reply.Title}
	session.Location.Directory = reply.Directory
	return session, err
}

// fork copies a session up to the message, or all of it without one, including
// a turn still running in it.
func (conn openCodeConnection) fork(ctx context.Context, id, before, cwd string) (string, error) {
	if !validOpenCodeID(id) {
		return "", errors.New("Invalid OpenCode session identity")
	}
	payload := map[string]string{}
	var child openCodeSession
	var err error
	if conn.v2 {
		if before != "" {
			payload["before"] = before
		}
		child, err = openCode2Data[openCodeSession](ctx, conn.request, http.MethodPost, "/api/session/"+id+"/fork", payload)
	} else {
		if before != "" {
			payload["messageID"] = before
		}
		child, err = conn.legacySession(ctx, http.MethodPost, "/session/"+id+"/fork", payload)
	}
	if err != nil {
		return "", err
	}
	if source := child.source(); !validOpenCodeID(child.ID) || child.ID == id || source != "" && source != id || !sameHistoryPath(child.Location.Directory, cwd) {
		return "", errors.New("OpenCode returned an unrelated fork")
	}
	return child.ID, nil
}

func (conn openCodeConnection) remove(ctx context.Context, id string) error {
	path := "/session/"
	if conn.v2 {
		path = "/api/session/"
	}
	_, err := conn.request(ctx, http.MethodDelete, path+url.PathEscape(id), nil, nil)
	return err
}

func (conn openCodeConnection) archive(ctx context.Context, id string, archived bool) error {
	if conn.v2 {
		_, err := conn.request(ctx, http.MethodPatch, "/api/session/"+url.PathEscape(id), map[string]bool{"archived": archived}, nil)
		return err
	}
	var stamp int64
	if archived {
		stamp = time.Now().UnixMilli()
	}
	_, err := conn.request(ctx, http.MethodPatch, "/session/"+url.PathEscape(id), map[string]any{"time": map[string]int64{"archived": stamp}}, nil)
	return err
}

// abort stops what the session runs. A session at rest is left as it is.
func (conn openCodeConnection) abort(ctx context.Context, id string) error {
	path := "/session/" + id + "/abort"
	if conn.v2 {
		path = "/api/session/" + id + "/interrupt"
	}
	_, err := conn.request(ctx, http.MethodPost, path, nil, nil)
	return err
}

// stop ends what a session runs, with the sub-agents it started. Those go on by
// themselves in 2.x, and the end of one wakes the session.
func (conn openCodeConnection) stop(ctx context.Context, id string) error {
	if err := conn.abort(ctx, id); err != nil || !conn.v2 {
		return err
	}
	parents := map[string]string{id: ""}
	for found, quiet := false, 0; ; {
		active, err := conn.statuses(ctx)
		if err != nil {
			return err
		}
		var running []string
		for other := range active {
			below := other
			for depth := 0; below != id && below != "" && depth < 16; depth++ {
				parent, known := parents[below]
				if !known {
					session, err := conn.session(ctx, below)
					if err != nil && !openCodeNotFound(err) {
						return err
					}
					parent = session.ParentID
					parents[below] = parent
				}
				below = parent
			}
			if below == id {
				running = append(running, other)
			}
			found = found || below == id && other != id
		}
		if !found {
			return nil
		}
		if quiet++; len(running) > 0 {
			quiet = 0
		}
		if quiet == 2 {
			return nil
		}
		for _, other := range running {
			if err := conn.abort(ctx, other); err != nil && !openCodeNotFound(err) {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// statuses lists the sessions at work in this server by what they do. Every
// other session is idle.
func (conn openCodeConnection) statuses(ctx context.Context) (map[string]string, error) {
	var rows map[string]struct{ Type string }
	var err error
	if conn.v2 {
		rows, err = openCode2Data[map[string]struct{ Type string }](ctx, conn.request, http.MethodGet, "/api/session/active", nil)
	} else {
		_, err = conn.request(ctx, http.MethodGet, "/session/status", nil, &rows)
	}
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errors.New("OpenCode did not report its session status")
	}
	result := make(map[string]string, len(rows))
	for id, row := range rows {
		if row.Type != "" && row.Type != "idle" {
			result[id] = row.Type
		}
	}
	return result, nil
}

// writerAccess tells whether a session is free to be written to. A server just
// launched knows only its own work, so verifyDirectory, when set, has it read
// the exact persisted session before an idle status means anything.
func (conn openCodeConnection) writerAccess(ctx context.Context, id, verifyDirectory string) (string, error) {
	if verifyDirectory != "" {
		session, err := conn.session(ctx, id)
		if err != nil {
			return "unknown", err
		}
		if session.ID != id || !sameHistoryPath(session.Location.Directory, verifyDirectory) {
			return "unknown", errors.New("OpenCode returned an unrelated session")
		}
	}
	statuses, err := conn.statuses(ctx)
	if err != nil {
		return "unknown", err
	}
	switch statuses[id] {
	case "":
		return "available", nil
	case "busy", "retry", "running":
		return "occupied", nil
	default:
		return "unknown", nil
	}
}

type openCodeMCPStatus struct{ Status, Error string }

func (conn openCodeConnection) mcpStatus(ctx context.Context) (map[string]openCodeMCPStatus, error) {
	if !conn.v2 {
		var statuses map[string]openCodeMCPStatus
		_, err := conn.request(ctx, http.MethodGet, "/mcp", nil, &statuses)
		return statuses, err
	}
	rows, err := openCode2Data[[]struct {
		Name   string
		Status openCodeMCPStatus
	}](ctx, conn.request, http.MethodGet, "/api/mcp", nil)
	statuses := make(map[string]openCodeMCPStatus, len(rows))
	for _, row := range rows {
		statuses[row.Name] = row.Status
	}
	return statuses, err
}

// addMCP registers a remote endpoint and reports whether it is connected.
func (conn openCodeConnection) addMCP(ctx context.Context, name string, config map[string]any) (bool, error) {
	if !conn.v2 {
		var registered map[string]openCodeMCPStatus
		_, err := conn.request(ctx, http.MethodPost, "/mcp", map[string]any{"name": name, "config": config}, &registered)
		return registered[name].Status == "connected", err
	}
	// Hearth's own tools are called by name, not from the code OpenCode 2 lets a
	// model write against other servers' tools.
	config = maps.Clone(config)
	delete(config, "enabled")
	config["codemode"] = false
	if _, err := conn.request(ctx, http.MethodPut, "/api/experimental/mcp/"+name, map[string]any{"config": config}, nil); err != nil {
		return false, err
	}
	for {
		statuses, err := conn.mcpStatus(ctx)
		if err != nil || statuses[name].Status != "pending" {
			return statuses[name].Status == "connected", err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (conn openCodeConnection) removeMCP(ctx context.Context, name string) error {
	if conn.v2 {
		_, err := conn.request(ctx, http.MethodDelete, "/api/experimental/mcp/"+name, nil, nil)
		return err
	}
	_, err := conn.request(ctx, http.MethodPost, "/mcp/"+name+"/disconnect", nil, nil)
	return err
}

type openCodeAgentInfo struct {
	// ID names the agent in a request. 1.x calls it its name.
	ID, Name, Mode string
	Hidden         bool
}

func (conn openCodeConnection) agents(ctx context.Context) ([]openCodeAgentInfo, error) {
	if conn.v2 {
		return openCode2Data[[]openCodeAgentInfo](ctx, conn.request, http.MethodGet, "/api/agent", nil)
	}
	var agents []openCodeAgentInfo
	_, err := conn.request(ctx, http.MethodGet, "/agent", nil, &agents)
	for i := range agents {
		agents[i].ID = agents[i].Name
	}
	return agents, err
}

// openCodeCommand is a slash command, or a Skill when Skill names one.
type openCodeCommand struct {
	Name, Description, Template, Skill string
	Hints                              []string
}

func (conn openCodeConnection) commands(ctx context.Context) ([]openCodeCommand, error) {
	if !conn.v2 {
		var catalog []struct {
			openCodeCommand
			Source string
		}
		_, err := conn.request(ctx, http.MethodGet, "/command", nil, &catalog)
		commands := make([]openCodeCommand, len(catalog))
		for i, row := range catalog {
			commands[i] = row.openCodeCommand
			commands[i].Skill = ""
			if row.Source == "skill" {
				commands[i].Skill = row.Name
			}
		}
		return commands, err
	}
	commands, err := openCode2Data[[]openCodeCommand](ctx, conn.request, http.MethodGet, "/api/command", nil)
	if err != nil {
		return nil, err
	}
	skills, err := openCode2Data[[]struct{ ID, Name, Description, Content string }](ctx, conn.request, http.MethodGet, "/api/skill", nil)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, command := range commands {
		taken[command.Name] = true
	}
	for _, skill := range skills {
		// A command wins the name it shares with a Skill.
		if skill.ID != "" && !taken[skill.ID] {
			commands = append(commands, openCodeCommand{Name: skill.ID, Description: skill.Description, Template: skill.Content, Skill: skill.ID})
		}
	}
	return commands, nil
}

// sessions lists the sessions of the connection's directory that no other
// session started.
func (conn openCodeConnection) sessions(ctx context.Context, cwd string) ([]map[string]any, error) {
	if !conn.v2 {
		var rows []map[string]any
		_, err := conn.request(ctx, http.MethodGet, "/session", nil, &rows)
		return rows, err
	}
	var sessions []map[string]any
	// The server matches the spelling a session was created with.
	directories := []string{cwd}
	if canonical := canonicalProjectPath(cwd); canonical != cwd {
		directories = append(directories, canonical)
	}
	for _, directory := range directories {
		rows, err := conn.directorySessions(ctx, directory)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, rows...)
	}
	return sessions, nil
}

func (conn openCodeConnection) directorySessions(ctx context.Context, directory string) ([]map[string]any, error) {
	query := url.Values{"directory": {directory}, "parentID": {"null"}, "archived": {"false"}, "limit": {"200"}}
	var sessions []map[string]any
	seen := map[string]bool{}
	for {
		var page struct {
			Data   []map[string]any
			Cursor struct{ Next string }
		}
		if _, err := conn.request(ctx, http.MethodGet, "/api/session?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, row := range page.Data {
			sessions = append(sessions, openCode2SessionRow(row))
		}
		next := page.Cursor.Next
		if next == "" || seen[next] || len(page.Data) == 0 || len(sessions) >= maxHistoryItems {
			return sessions, nil
		}
		seen[next] = true
		query = url.Values{"cursor": {next}, "limit": {"200"}}
	}
}

// openCode2SessionRow gives a 2.x session the field 1.x has for its directory.
// Its fork keeps no parent, as a copied conversation stands on its own.
func openCode2SessionRow(row map[string]any) map[string]any {
	row = maps.Clone(row)
	row["directory"] = chatProviderString(chatProviderObject(row, "location"), "directory")
	return row
}

func (conn openCodeConnection) sessionRow(ctx context.Context, id string) (map[string]any, error) {
	if conn.v2 {
		row, err := openCode2Data[map[string]any](ctx, conn.request, http.MethodGet, "/api/session/"+id, nil)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, errors.New("OpenCode returned no session")
		}
		return openCode2SessionRow(row), nil
	}
	var row map[string]any
	_, err := conn.request(ctx, http.MethodGet, "/session/"+id, nil, &row)
	return row, err
}

// generate answers one prompt without tools or a session, which only 2.x can.
// It uses the settings outside projects, whose models the server starts to load
// with the first call.
func (conn openCodeConnection) generate(ctx context.Context, prompt string, model openCodeModelRef) (string, error) {
	for attempt := 0; ; attempt++ {
		reply, err := openCode2Data[struct{ Text string }](ctx, conn.request, http.MethodPost, "/api/experimental/generate/text", map[string]any{"prompt": prompt, "model": model})
		if !openCodeNotFound(err) || attempt == 15 {
			return reply.Text, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// openCodeLoadTimeout bounds the first request of a 1.x project. OpenCode
// answers it only after installing what its plugins need, which downloads
// packages the first time.
var openCodeLoadTimeout = 3 * time.Minute

// loadProject waits until the server has loaded its directory, so that the
// requests after it answer within their own short limits. Only a server that
// is still loading fails here; the request that needs the directory reports
// anything else that is wrong.
func (conn openCodeConnection) loadProject(parent context.Context) error {
	if conn.v2 {
		conn.waitLoaded(parent)
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, openCodeLoadTimeout)
	defer cancel()
	_, _ = conn.request(ctx, http.MethodGet, "/config", nil, nil)
	if err := parent.Err(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errors.New("OpenCode is still installing its plugins, try again in a few minutes")
	}
	return nil
}

// waitLoaded gives a 2.x server time to load its directory. Until its plugins
// are in, which include the built-in ones, every list of it is empty.
func (conn openCodeConnection) waitLoaded(parent context.Context) {
	if !conn.v2 {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	for {
		plugins, err := openCode2Data[[]json.RawMessage](ctx, conn.request, http.MethodGet, "/api/plugin", nil)
		if err != nil || len(plugins) > 0 {
			return // The request that needs the directory reports what is wrong.
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// configuredServers lists the MCP servers of a 2.x server's configuration. It
// reports each source on its own, where a later one replaces a server whole.
func (conn openCodeConnection) configuredServers(ctx context.Context) (mcpEntries, error) {
	var documents []struct {
		Info struct{ MCP mcpEntries }
	}
	if _, err := conn.request(ctx, http.MethodGet, "/api/config", nil, &documents); err != nil {
		return nil, err
	}
	servers := mcpEntries{}
	for _, document := range documents {
		entries, _ := openCodeServerEntries(document.Info.MCP)
		maps.Copy(servers, entries)
	}
	return servers, nil
}
