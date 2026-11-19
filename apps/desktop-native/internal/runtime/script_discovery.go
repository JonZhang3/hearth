package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

const (
	discoveryMaxFile    = 1 << 20
	discoveryMaxBytes   = 16 * discoveryMaxFile
	discoveryMaxReads   = 2000
	discoveryMaxEntries = 20000
	discoveryMaxDepth   = 12
)

var discoveryConfig = regexp.MustCompile(`^(?:package\.json|project\.(?:ya?ml|json)|pnpm-workspace\.yaml|deno\.jsonc?|pom\.xml|(?:settings|build)\.gradle(?:\.kts)?|Cargo\.toml|pyproject\.toml|Pipfile|setup\.cfg|requirements[^/]*\.txt|Gemfile|Rakefile|.*\.rake|composer\.json|pubspec\.yaml|melos\.yaml|GNUmakefile|Makefile|makefile|\.?justfile|Justfile|[Tt]askfile(?:\.dist)?\.ya?ml|CMake(?:User)?Presets\.json|CMakeLists\.txt|Package\.swift|.*\.(?:xcscheme|csproj|fsproj|vbproj|sln|slnx)|go\.(?:mod|work))$`)

type scriptDiscovery struct {
	ctx                   context.Context
	root                  *os.Root
	platform              string
	order                 *collate.Collator
	result                c.ScriptDiscoverResult
	files                 map[string][]byte
	fileOrder             []string
	entries               map[string]bool
	rustBins              map[string][]string
	xcodeWorkspaces       map[string][]string
	directories           map[string][]string
	pythonEvidence        map[string]discoveryPythonEvidence
	parsed                map[string]discoveryDocument
	candidates            map[string]int
	bytes, reads, visited int
	declarations          []discoveryMember
}

// DiscoverScriptCommands inspects workspace configuration and returns launchers as data.
func DiscoverScriptCommands(ctx context.Context, rootPath string) (*c.ScriptDiscoverResult, error) {
	return discoverScriptCommands(ctx, rootPath, runtime.GOOS)
}

func discoverScriptCommands(ctx context.Context, rootPath, platform string) (*c.ScriptDiscoverResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	canonical, err := filepath.Abs(rootPath)
	if err != nil {
		return nil, err
	}
	canonical, err = filepath.EvalSymlinks(canonical)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	d := scriptDiscovery{
		ctx: ctx, root: root, rustBins: make(map[string][]string), xcodeWorkspaces: make(map[string][]string), platform: platform, order: collate.New(language.English),
		result:         c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{}, Diagnostics: []c.ScriptDiscoveryDiagnostic{}},
		pythonEvidence: make(map[string]discoveryPythonEvidence), files: make(map[string][]byte), entries: make(map[string]bool), directories: make(map[string][]string),
		parsed: make(map[string]discoveryDocument), candidates: make(map[string]int),
	}
	d.walk(".", 0, nil)
	d.detectCommands()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(d.result.Candidates, func(a, b c.ScriptDiscoveryCandidate) int {
		if a.WorkingDirectory != b.WorkingDirectory {
			if a.WorkingDirectory == "." {
				return -1
			}
			if b.WorkingDirectory == "." {
				return 1
			}
			return d.order.CompareString(a.WorkingDirectory, b.WorkingDirectory)
		}
		if a.Kind != b.Kind {
			if a.Kind == "defined" {
				return -1
			}
			return 1
		}
		return d.order.CompareString(a.Name, b.Name)
	})
	return &d.result, nil
}

func (d *scriptDiscovery) diagnostic(source, code string) {
	item := c.ScriptDiscoveryDiagnostic{Path: source, Code: code}
	if len(d.result.Diagnostics) < 100 && !slices.Contains(d.result.Diagnostics, item) {
		d.result.Diagnostics = append(d.result.Diagnostics, item)
	}
}

func (d *scriptDiscovery) limit(source string) {
	d.result.Truncated = true
	d.diagnostic(source, "limit")
}

func (d *scriptDiscovery) has(directory, name string) bool {
	return d.entries[path.Join(directory, name)]
}

func (d *scriptDiscovery) read(source string) []byte {
	if d.ctx.Err() != nil {
		return nil
	}
	name := path.Clean(source)
	if data, ok := d.files[name]; ok {
		return data
	}
	local, err := filepath.Localize(name)
	if name == "." {
		return nil
	}
	if err != nil {
		d.diagnostic(source, "outside")
		return nil
	}
	if d.reads >= discoveryMaxReads || d.bytes >= discoveryMaxBytes {
		d.limit(source)
		return nil
	}
	d.reads++

	relative := local
	info, err := d.root.Stat(relative)
	if err != nil {
		// os.Root rejects absolute symlinks, including links back into the
		// workspace. Resolve only after a contained stat fails so ordinary files
		// avoid a separate filepath walk.
		canonical, resolveErr := filepath.EvalSymlinks(filepath.Join(d.root.Name(), local))
		if resolveErr != nil {
			if !errors.Is(resolveErr, os.ErrNotExist) {
				d.diagnostic(source, "unreadable")
			}
			return nil
		}
		relative, err = filepath.Rel(d.root.Name(), canonical)
		if err != nil || !filepath.IsLocal(relative) {
			d.diagnostic(source, "outside")
			return nil
		}
		info, err = d.root.Stat(relative)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				d.diagnostic(source, "unreadable")
			}
			return nil
		}
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	// Keep the open rooted even if a resolved symlink changes after the stat.
	file, err := d.root.OpenFile(relative, fileReadFlags(), 0)
	if err != nil {
		d.diagnostic(source, "unreadable")
		return nil
	}
	defer func() { _ = file.Close() }()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		d.diagnostic(source, "unreadable")
		return nil
	}
	size := info.Size()
	if size > int64(min(discoveryMaxFile, discoveryMaxBytes-d.bytes)) {
		d.limit(source)
		return nil
	}
	data := make([]byte, int(size)+1)
	n, err := io.ReadFull(file, data)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		d.diagnostic(source, "unreadable")
		return nil
	}
	if n > int(size) {
		if n > discoveryMaxFile {
			d.limit(source)
		} else {
			d.diagnostic(source, "unreadable")
		}
		return nil
	}
	d.bytes += n
	d.files[name] = data[:n]
	d.fileOrder = append(d.fileOrder, name)
	directory := path.Dir(name)
	d.directories[directory] = append(d.directories[directory], name)
	return data[:n]
}

type discoveryOptions struct {
	notes        []string
	needsInput   bool
	alternatives []c.ScriptDiscoveryAlternative
}

func (d *scriptDiscovery) emit(source, ecosystem, name, command, kind, directory string, options discoveryOptions) {
	if d.ctx.Err() != nil {
		return
	}
	key := directory + "\x00" + command
	if index, ok := d.candidates[key]; ok {
		previous := &d.result.Candidates[index]
		if !slices.Contains(previous.Sources, source) {
			previous.Sources = append(previous.Sources, source)
		}
		if kind == "defined" {
			previous.Kind = kind
		}
		return
	}
	if len(d.result.Candidates) >= 1000 {
		d.limit(source)
		return
	}
	cwd, err := c.NormalizeScriptWorkingDirectory(directory)
	if err != nil || name == "" || command == "" || utf8.RuneCountInString(command) > 4000 {
		d.diagnostic(source, "unsupported")
		return
	}
	for _, alternative := range options.alternatives {
		if alternative.Command == "" || utf8.RuneCountInString(alternative.Command) > 4000 {
			d.diagnostic(source, "unsupported")
			return
		}
	}
	count := 0
	for i := range name {
		if count == 80 {
			name = name[:i]
			break
		}
		count++
	}
	sum := sha256.Sum256([]byte(key))
	d.candidates[key] = len(d.result.Candidates)
	d.result.Candidates = append(d.result.Candidates, c.ScriptDiscoveryCandidate{
		ID: hex.EncodeToString(sum[:12]), Name: name, Command: command, Kind: kind,
		WorkingDirectory: cwd, Ecosystem: ecosystem, Sources: []string{source},
		Notes: append([]string{}, options.notes...), NeedsInput: options.needsInput, Alternatives: options.alternatives,
	})
}

func discoveryParents(dir string) []string {
	parents := []string{dir}
	for dir != "." {
		dir = path.Dir(dir)
		parents = append(parents, dir)
	}
	return parents
}

// discoveryRelative works on slash-separated workspace paths even on Windows.
func discoveryRelative(base, name string) string {
	if base == name {
		return ""
	}
	if base == "." {
		return name
	}
	left, right := strings.Split(base, "/"), strings.Split(name, "/")
	for len(left) > 0 && len(right) > 0 && left[0] == right[0] {
		left, right = left[1:], right[1:]
	}
	return strings.Repeat("../", len(left)) + strings.Join(right, "/")
}

var discoveryBareArgument = regexp.MustCompile(`^[a-zA-Z0-9_./:@+=,-]+$`)

func (d *scriptDiscovery) windows() bool {
	return d.platform == "windows" || d.platform == "win32"
}

// quote returns an empty string for identifiers the target shell cannot represent safely.
func (d *scriptDiscovery) quote(source, value string) string {
	if value != "" && !strings.HasPrefix(value, "-") && !strings.ContainsFunc(value, func(r rune) bool { return r < 32 || r == 127 }) {
		if discoveryBareArgument.MatchString(value) {
			return value
		}
		if !d.windows() {
			return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
		}
		if !strings.ContainsAny(value, "\"%!`$") {
			return "\"" + value + "\""
		}
	}
	d.diagnostic(source, "unsupported")
	return ""
}
