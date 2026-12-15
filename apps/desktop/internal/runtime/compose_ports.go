package runtime

import (
	"context"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
	"go.yaml.in/yaml/v3"
)

const (
	composeQueryTimeout = 3 * time.Second
	// composeRetryDelay spaces queries while Docker is missing, stopped, or
	// on another host, and is how long its known endpoint is trusted.
	composeRetryDelay = 15 * time.Second
	// composePortRange is the longest published range offered port by port. A
	// longer one, as media servers publish, is no list of servers to open.
	composePortRange = 32
)

// composeContainer is a running container Docker Compose created, with the
// TCP ports it publishes on this computer. The container engine, not a
// process of the Worktree, listens on them.
type composeContainer struct {
	id, project, service string
	// started is when it last started. A restart keeps the container's id.
	started string
	// directory is the Compose project's directory.
	directory string
	dependsOn []string
	ports     []webListener
}

// composeRun is a `docker compose up` a Worktree's Terminal, command, or
// Agent is running.
type composeRun struct {
	pid       int
	worktree  string
	ancestors []int
	composeInvocation
}

// composeInvocation is what a `docker compose up` command line selects.
type composeInvocation struct {
	project, directory string
	// files and envFiles are those the command line names.
	files, envFiles []string
	// services is empty when the whole project is started.
	services []string
}

// composeEngine reads Compose containers through the docker command, which
// knows the user's context.
type composeEngine struct {
	mu sync.Mutex
	// retryAt is when Docker may be asked again after it could not serve.
	retryAt time.Time
	// localUntil is how long the engine is known to be on this computer.
	localUntil time.Time
}

// containers lists the running Compose containers publishing ports on this
// computer, or none when Docker is missing, stopped, or on another host.
func (e *composeEngine) containers(ctx context.Context) []composeContainer {
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Now().Before(e.retryAt) {
		return nil
	}
	query, cancel := context.WithTimeout(ctx, composeQueryTimeout)
	defer cancel()
	// A canceled request says nothing about Docker.
	giveUp := func() []composeContainer {
		if ctx.Err() == nil {
			e.retryAt = time.Now().Add(composeRetryDelay)
		}
		return nil
	}
	// Reading the endpoint contacts no engine, so one on another host is
	// never connected to.
	if !time.Now().Before(e.localUntil) {
		host, err := dockerOutput(query, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
		if err != nil || !localDockerHost(strings.TrimSpace(host)) {
			return giveUp()
		}
		e.localUntil = time.Now().Add(composeRetryDelay)
	}
	label := func(name string) string { return `{{.Label "com.docker.compose.` + name + `"}}` }
	out, err := dockerOutput(query, "ps", "--no-trunc", "--filter", "label=com.docker.compose.project", "--format",
		strings.Join([]string{"{{.ID}}", label("project"), label("service"), label("project.working_dir"), label("depends_on"), "{{.Ports}}"}, "\t"))
	if err != nil {
		return giveUp()
	}
	containers := parseComposeContainers(out)
	readContainerStarts(query, containers)
	return containers
}

// readContainerStarts fills in when each container started. One that ended
// meanwhile is left out of the answer, and docker then reports an error.
func readContainerStarts(ctx context.Context, containers []composeContainer) {
	var ids []string
	for _, container := range containers {
		if len(container.ports) > 0 {
			ids = append(ids, container.id)
		}
	}
	if len(ids) == 0 {
		return
	}
	out, _ := dockerOutput(ctx, append([]string{"inspect", "--type", "container", "--format", "{{.Id}}\t{{.State.StartedAt}}"}, ids...)...)
	started := map[string]string{}
	for line := range strings.Lines(out) {
		id, at, _ := strings.Cut(strings.TrimSpace(line), "\t")
		started[id] = at
	}
	for i := range containers {
		containers[i].started = started[containers[i].id]
	}
}

func dockerOutput(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	processes.ConfigureCommand(cmd)
	// docker may be a script whose own child outlives it holding the output.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

// localDockerHost reports whether the engine publishes ports on this computer.
func localDockerHost(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "unix", "npipe":
		return true
	case "tcp", "http", "https":
		ip := net.ParseIP(parsed.Hostname())
		return parsed.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	}
	return false
}

func parseComposeContainers(out string) []composeContainer {
	var containers []composeContainer
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(fields) != 6 || fields[3] == "" {
			continue
		}
		container := composeContainer{id: fields[0], project: fields[1], service: fields[2], directory: resolvedPath(fields[3]), ports: parsePublishedPorts(fields[5])}
		// Each dependency reads service:condition:restart.
		for dependency := range strings.SplitSeq(fields[4], ",") {
			if name, _, _ := strings.Cut(dependency, ":"); name != "" {
				container.dependsOn = append(container.dependsOn, name)
			}
		}
		containers = append(containers, container)
	}
	return containers
}

// parsePublishedPorts reads the TCP ports docker ps reports as published:
// "0.0.0.0:8000-8001->8000-8001/tcp, [::]:53->53/udp, 5432/tcp" publishes
// 8000 and 8001. A port published on several addresses is one port.
func parsePublishedPorts(value string) []webListener {
	var published []webListener
	for entry := range strings.SplitSeq(value, ", ") {
		address, target, ok := strings.Cut(entry, "->")
		if !ok || !strings.HasSuffix(target, "/tcp") {
			continue
		}
		at := strings.LastIndexByte(address, ':')
		if at < 0 {
			continue
		}
		low, high, ranged := strings.Cut(address[at+1:], "-")
		first, err := strconv.Atoi(low)
		last := first
		if err == nil && ranged {
			last, err = strconv.Atoi(high)
		}
		if err != nil || first <= 0 || last > 65535 || last-first >= composePortRange {
			continue
		}
		for port := first; port <= last; port++ {
			published = append(published, webListener{host: address[:at], port: port})
		}
	}
	localhostFirst(published)
	var ports []webListener
	for _, listener := range published {
		if !slices.ContainsFunc(ports, func(p webListener) bool { return p.port == listener.port }) {
			ports = append(ports, listener)
		}
	}
	return ports
}

// composeListeners attributes the ports of Compose containers as a process's
// own listeners are: to the Worktree running their `docker compose up`, or
// else to the one holding the Compose project.
func composeListeners(containers []composeContainer, runs []composeRun, worktrees map[string]string) []webOwnedListener {
	var owned []webOwnedListener
	for _, container := range containers {
		worktree, ancestors := containingWorktree(container.directory, worktrees), []int(nil)
		if run := composeRunOf(container, containers, runs); run != nil {
			worktree, ancestors = run.worktree, run.ancestors
		}
		if worktree == "" {
			continue
		}
		for _, port := range container.ports {
			owned = append(owned, webOwnedListener{webListener: port, container: container.id + "@" + container.started, worktree: worktree, name: container.service, ancestors: ancestors})
		}
	}
	return owned
}

// composeRunOf returns the run that started the container, or nil when none
// did or several could have.
func composeRunOf(container composeContainer, containers []composeContainer, runs []composeRun) *composeRun {
	var found *composeRun
	for i := range runs {
		run := &runs[i]
		if !samePath(run.directory, container.directory) || run.project != container.project || !run.starts(container, containers) {
			continue
		}
		if found != nil {
			return nil
		}
		found = run
	}
	return found
}

// starts reports whether the run's services include the container's, by name
// or as a dependency.
func (r *composeRun) starts(container composeContainer, containers []composeContainer) bool {
	if len(r.services) == 0 {
		return true
	}
	services := slices.Clone(r.services)
	for i := 0; i < len(services); i++ {
		if services[i] == container.service {
			return true
		}
		for _, other := range containers {
			if other.project != container.project || other.service != services[i] {
				continue
			}
			for _, dependency := range other.dependsOn {
				if !slices.Contains(services, dependency) {
					services = append(services, dependency)
				}
			}
		}
	}
	return false
}

// composeRuns finds the `docker compose up` processes Worktrees started.
func (m *WebServerMonitor) composeRuns(ctx context.Context, rows map[int]processRow, roots map[int]*worktreeProcess) []composeRun {
	var runs []composeRun
	arguments := map[int][]string{}
	for pid, row := range rows {
		// docker runs Compose as a child with the same arguments.
		if !dockerProgram(row) || dockerProgram(rows[row.ppid]) {
			continue
		}
		worktree := launchingWorktree(pid, rows, roots, m.runtimePID)
		if worktree == "" {
			continue
		}
		args := row.args
		if len(args) <= 1 {
			args = listenerArguments(pid)
		}
		if _, ok := parseComposeUp(args, "", nil); ok {
			arguments[pid] = args
			runs = append(runs, composeRun{pid: pid, worktree: worktree, ancestors: processAncestors(pid, rows, m.runtimePID)})
		}
	}
	if len(runs) == 0 {
		return nil
	}
	pids := make([]int, len(runs))
	for i, run := range runs {
		pids[i] = run.pid
	}
	directories := processDirectories(ctx, pids)
	started := runs[:0]
	for _, run := range runs {
		if cwd := directories[run.pid]; cwd != "" {
			run.composeInvocation, _ = parseComposeUp(arguments[run.pid], cwd, processEnvironment(run.pid))
			started = append(started, run)
		}
	}
	return started
}

func dockerProgram(row processRow) bool {
	name := row.exe
	if len(row.args) > 0 && row.args[0] != "" {
		name = row.args[0]
	}
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") {
	case "docker", "docker-compose":
		return true
	}
	return false
}

// Options whose next argument is their value.
var (
	dockerValueFlags  = []string{"--config", "-c", "--context", "-H", "--host", "-l", "--log-level", "--tlscacert", "--tlscert", "--tlskey"}
	composeValueFlags = []string{"--ansi", "--env-file", "-f", "--file", "--parallel", "--profile", "--progress", "--project-directory", "-p", "--project-name"}
	upValueFlags      = []string{"--attach", "--exit-code-from", "--no-attach", "--pull", "--scale", "-t", "--timeout", "--wait-timeout"}
)

// parseComposeUp reads a `docker compose up` command line run in cwd with
// environment, or reports false for any other command.
func parseComposeUp(args []string, cwd string, environment []string) (composeInvocation, bool) {
	var run composeInvocation
	if len(args) == 0 {
		return run, false
	}
	standalone := strings.HasPrefix(strings.ToLower(filepath.Base(args[0])), "docker-compose")
	args = args[1:]
	if !standalone || len(args) > 0 && args[0] == "compose" {
		_, rest := leadingFlags(args, dockerValueFlags)
		if len(rest) == 0 || rest[0] != "compose" {
			return run, false
		}
		args = rest[1:]
	}
	flags, rest := leadingFlags(args, composeValueFlags)
	if len(rest) == 0 || rest[0] != "up" {
		return run, false
	}
	absolute := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(cwd, path)
	}
	for _, flag := range flags {
		switch flag[0] {
		case "-p", "--project-name":
			run.project = flag[1]
		case "--project-directory":
			run.directory = absolute(flag[1])
		case "-f", "--file":
			if flag[1] != "-" {
				run.files = append(run.files, absolute(flag[1]))
			}
		case "--env-file":
			run.envFiles = append(run.envFiles, absolute(flag[1]))
		}
	}
	// Compose reads the .env file where it starts looking, then the project's.
	start := cwd
	if run.directory != "" {
		start = run.directory
	} else if len(run.files) > 0 {
		start = filepath.Dir(run.files[0])
	}
	if len(run.files) == 0 {
		values := run.variables(environment, start)
		if files := values["COMPOSE_FILE"]; files != "" {
			separator := values["COMPOSE_PATH_SEPARATOR"]
			if separator == "" {
				separator = string(os.PathListSeparator)
			}
			for file := range strings.SplitSeq(files, separator) {
				run.files = append(run.files, absolute(file))
			}
		} else {
			run.files = defaultComposeFiles(start)
		}
	}
	if run.directory == "" {
		run.directory = cwd
		if len(run.files) > 0 {
			run.directory = filepath.Dir(run.files[0])
		}
	}
	if run.project == "" {
		run.project = run.projectName(run.variables(environment, start, run.directory))
	}
	run.directory = resolvedPath(run.directory)
	for rest = rest[1:]; len(rest) > 0; rest = rest[1:] {
		if _, rest = leadingFlags(rest, upValueFlags); len(rest) == 0 {
			break
		}
		run.services = append(run.services, rest[0])
	}
	return run, true
}

// leadingFlags splits the options args starts with, as name and value, from
// the rest. One-letter options may be joined, the last with its value: -dt5.
func leadingFlags(args, withValue []string) (flags [][2]string, rest []string) {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		name, value, joined := strings.Cut(args[0], "=")
		if letters := args[0][1:]; letters != "" && letters[0] != '-' {
			for len(letters) > 1 && !slices.Contains(withValue, "-"+letters[:1]) {
				flags = append(flags, [2]string{"-" + letters[:1], ""})
				letters = letters[1:]
			}
			name, value, joined = "-"+letters[:1], strings.TrimPrefix(letters[1:], "="), len(letters) > 1
		}
		args = args[1:]
		if !joined && slices.Contains(withValue, name) && len(args) > 0 {
			value, args = args[0], args[1:]
		}
		flags = append(flags, [2]string{name, value})
	}
	return flags, args
}

// defaultComposeFiles returns the Compose file docker compose finds from dir
// upward, then its override file, or nothing when there is none.
func defaultComposeFiles(dir string) []string {
	first := func(dir string, names ...string) []string {
		for _, name := range names {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); err == nil {
				return []string{path}
			}
		}
		return nil
	}
	for dir != "" {
		if file := first(dir, "compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"); file != nil {
			return append(file, first(dir, "compose.override.yml", "compose.override.yaml", "docker-compose.override.yml", "docker-compose.override.yaml")...)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil
}

// variables are those docker compose reads its settings from: environment,
// then the env files the command line names, or else the .env file of each
// directory. The earlier one wins.
func (r *composeInvocation) variables(environment []string, directories ...string) map[string]string {
	values := map[string]string{}
	envFiles := r.envFiles
	if len(envFiles) == 0 {
		for _, directory := range slices.Backward(directories) {
			envFiles = append(envFiles, filepath.Join(directory, ".env"))
		}
	}
	for _, path := range envFiles {
		if data, err := os.ReadFile(path); err == nil {
			readEnvFile(string(data), values)
		}
	}
	for _, entry := range environment {
		if name, value, ok := strings.Cut(entry, "="); ok {
			values[name] = value
		}
	}
	return values
}

// projectName is the name docker compose gives a project the command line
// does not name: COMPOSE_PROJECT_NAME, the Compose files' own name, or the
// directory's.
func (r *composeInvocation) projectName(values map[string]string) string {
	if name := values["COMPOSE_PROJECT_NAME"]; name != "" {
		return normalizedProjectName(name)
	}
	named := ""
	for _, path := range r.files {
		var file struct {
			Name string `yaml:"name"`
		}
		if data, err := os.ReadFile(path); err == nil && yaml.Unmarshal(data, &file) == nil && file.Name != "" {
			named = file.Name
		}
	}
	// The name may read variables: ${NAME}, ${NAME:-default}.
	named = os.Expand(named, func(key string) string {
		name, fallback, _ := strings.Cut(key, "-")
		if value := values[strings.TrimSuffix(name, ":")]; value != "" {
			return value
		}
		return fallback
	})
	if named != "" {
		return normalizedProjectName(named)
	}
	return normalizedProjectName(filepath.Base(r.directory))
}

// normalizedProjectName keeps the characters docker compose allows in names.
func normalizedProjectName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, strings.ToLower(name))
	return strings.TrimLeft(name, "-_")
}

// readEnvFile adds a .env file's variables to values.
func readEnvFile(data string, values map[string]string) {
	for line := range strings.Lines(data) {
		name, value, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if !ok || strings.HasPrefix(name, "#") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) > 1 && (value[0] == '"' || value[0] == '\'') && strings.IndexByte(value[1:], value[0]) >= 0 {
			value, _, _ = strings.Cut(value[1:], value[:1])
		} else {
			value, _, _ = strings.Cut(value, " #")
			value = strings.TrimSpace(value)
		}
		values[strings.TrimSpace(name)] = value
	}
}

func resolvedPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func samePath(a, b string) bool {
	if goruntime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
