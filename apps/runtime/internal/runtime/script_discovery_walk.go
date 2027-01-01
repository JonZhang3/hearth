package runtime

import (
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

var discoveryExcluded = map[string]bool{
	".git": true, ".cache": true, "__pycache__": true, "node_modules": true,
	"dist": true, "build": true, ".next": true, "target": true, ".venv": true, ".wrangler": true,
	".DS_Store": true, "Thumbs.db": true, "desktop.ini": true,
	"vendor": true, "Pods": true, "DerivedData": true, ".gradle": true, ".dart_tool": true,
	".build": true, ".bundle": true, "venv": true, ".tox": true, ".mypy_cache": true, ".ruff_cache": true,
	"obj": true, ".idea": true,
}

type discoveryMember struct {
	pattern  string
	excluded bool
}

type discoveryIgnoreScope struct {
	base  string
	rules []discoveryIgnoreRule
}

type discoveryIgnoreRule struct {
	pattern                      string
	negated, directory, basename bool
}

func (d *scriptDiscovery) walk(directory string, depth int, rules []discoveryIgnoreScope) {
	if d.ctx.Err() != nil || d.visited > discoveryMaxEntries {
		return
	}
	if depth > discoveryMaxDepth {
		d.limit(directory)
		return
	}
	local, err := filepath.Localize(directory)
	if err != nil {
		d.diagnostic(directory, "unreadable")
		return
	}
	dir, err := d.root.Open(local)
	if err != nil {
		d.diagnostic(directory, "unreadable")
		return
	}
	entries, err := dir.ReadDir(discoveryMaxEntries - d.visited + 1)
	_ = dir.Close()
	if err != nil && err != io.EOF {
		d.diagnostic(directory, "unreadable")
		return
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return d.order.CompareString(a.Name(), b.Name()) })
	for _, entry := range entries {
		if entry.Name() == ".gitignore" {
			if raw := d.read(path.Join(directory, ".gitignore")); len(raw) > 0 {
				rules = append(rules, discoveryIgnoreScope{base: directory, rules: discoveryIgnore(string(raw))})
			}
			break
		}
	}

	for _, entry := range entries {
		d.visited++
		if d.visited > discoveryMaxEntries {
			d.limit(directory)
			return
		}
		if d.ctx.Err() != nil {
			return
		}
		name := path.Join(directory, entry.Name())
		d.entries[name] = true
		if strings.HasSuffix(name, ".rs") {
			d.indexRustBin(name)
		}
		if strings.HasSuffix(name, ".xcworkspace") {
			d.xcodeWorkspaces[directory] = append(d.xcodeWorkspaces[directory], name)
		}
		if !entry.IsDir() && discoveryConfig.MatchString(entry.Name()) &&
			(!discoveryIgnored(rules, name, false) || d.declaredFile(directory)) {
			d.read(name)
		}
	}

	d.declareMembers(directory)
	for _, entry := range entries {
		if d.ctx.Err() != nil || d.visited > discoveryMaxEntries {
			return
		}
		base := entry.Name()
		if !entry.IsDir() || discoveryExcluded[base] || strings.HasPrefix(base, "._") || strings.HasPrefix(base, ".hearth-write-") {
			continue
		}
		name := path.Join(directory, base)
		if slices.ContainsFunc(d.declarations, func(member discoveryMember) bool {
			return member.excluded && discoveryMemberMatch(member.pattern, name)
		}) {
			continue
		}
		if discoveryIgnored(rules, name, true) && !slices.ContainsFunc(d.declarations, func(member discoveryMember) bool {
			return !member.excluded && (discoveryMemberPartial(member.pattern, name) || discoveryMemberMatch(member.pattern+"/**", name))
		}) {
			continue
		}
		d.walk(name, depth+1, rules)
	}
}

func (d *scriptDiscovery) declaredFile(directory string) bool {
	return slices.ContainsFunc(d.declarations, func(member discoveryMember) bool {
		return !member.excluded && discoveryMemberMatch(member.pattern, directory)
	})
}

var discoveryGlobGroup = regexp.MustCompile(`[@?+*!]\(`)

func discoveryMemberMatch(pattern, name string) bool {
	return discoveryMemberParts(pattern, name, false)
}

func discoveryMemberPartial(pattern, name string) bool {
	return discoveryMemberParts(pattern, name, true)
}

func discoveryMemberParts(pattern, name string, partial bool) bool {
	components, names := strings.Split(pattern, "/"), strings.Split(name, "/")
	// The scan limits path depth, so a bitset of consumed components keeps
	// globstar matching bounded even with several globstars in one declaration.
	var positions uint32 = 1
	complete := uint32(1) << len(names)
	for index, component := range components {
		if partial && positions&complete != 0 {
			return true
		}
		var next uint32
		if component == "**" {
			// A trailing globstar needs at least one component when matching
			// an entire path. An interior globstar may match zero.
			if index < len(components)-1 || partial {
				next = positions
			}
			for i, base := range names {
				if (positions|next)&(uint32(1)<<i) != 0 && !strings.HasPrefix(base, ".") {
					next |= uint32(1) << (i + 1)
				}
			}
		} else {
			for i, base := range names {
				if positions&(uint32(1)<<i) == 0 {
					continue
				}
				if discoveryMemberSegment(component, base) {
					next |= uint32(1) << (i + 1)
				}
			}
		}
		positions = next
		if positions == 0 {
			return false
		}
	}
	return positions&complete != 0
}

func discoveryMemberSegment(pattern, name string) bool {
	if discoveryGlobGroup.MatchString(pattern) || (strings.HasPrefix(name, ".") && strings.HasPrefix(pattern, "[")) {
		// Match shell-style groups with the same matcher used for SSH Includes.
		return strings.Count(pattern, "(") <= 8 && matchGlobGroups(pattern, name, false)
	}
	if strings.HasPrefix(name, ".") && !strings.HasPrefix(pattern, ".") && !strings.HasPrefix(pattern, `\.`) {
		return false
	}
	match, _ := doublestar.Match(pattern, name)
	return match
}

func discoveryIgnore(text string) []discoveryIgnoreRule {
	var rules []discoveryIgnoreRule
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		for strings.HasSuffix(line, " ") {
			escapes := 0
			for i := len(line) - 2; i >= 0 && line[i] == '\\'; i-- {
				escapes++
			}
			if escapes%2 != 0 {
				break
			}
			line = line[:len(line)-1]
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		negated := strings.HasPrefix(line, "!")
		line = strings.TrimPrefix(line, "!")
		directory := strings.HasSuffix(line, "/")
		line = strings.TrimSuffix(line, "/")
		basename := !strings.Contains(line, "/")
		line = strings.ToLower(strings.TrimPrefix(line, "/"))
		// Braces are literal in gitignore; doublestar otherwise treats them as alternatives.
		line = escapeDiscoveryIgnoreBraces(line)
		if line != "" && doublestar.ValidatePattern(line) {
			rules = append(rules, discoveryIgnoreRule{pattern: line, negated: negated, directory: directory, basename: basename})
		}
	}
	return rules
}

func escapeDiscoveryIgnoreBraces(line string) string {
	var result strings.Builder
	escaped := false
	for _, char := range line {
		if !escaped && (char == '{' || char == '}') {
			result.WriteByte('\\')
		}
		result.WriteRune(char)
		escaped = !escaped && char == '\\'
	}
	return result.String()
}

func discoveryIgnored(scopes []discoveryIgnoreScope, name string, directory bool) bool {
	for _, scope := range scopes {
		relative := strings.ToLower(discoveryRelative(scope.base, name))
		parts := strings.Split(relative, "/")
		for i, base := range parts {
			ignored := false
			isDir := i < len(parts)-1 || directory
			pathname := strings.Join(parts[:i+1], "/")
			for _, rule := range scope.rules {
				if rule.directory && !isDir {
					continue
				}
				target := pathname
				if rule.basename {
					target = base
				}
				// A bare /** leaves its parent visible. Keep the zero-directory
				// match for /**/ to match the original ignore matcher.
				if prefix, ok := strings.CutSuffix(rule.pattern, "/**"); ok && !rule.directory {
					if equal, _ := doublestar.Match(prefix, target); equal {
						continue
					}
				}
				if match, _ := doublestar.Match(rule.pattern, target); match {
					ignored = !rule.negated
				}
			}
			if ignored {
				return true
			}
		}
	}
	return false
}

var (
	discoveryGoMembers      = regexp.MustCompile(`(?m)^\s*use\s+([^()\s]+)|^\s*(\.?\.?/[^\s]+)\s*$`)
	discoveryGradleIncludes = regexp.MustCompile(`(?m)^\s*include\s*\(?([^\n]+)`)
	discoveryGradleMember   = regexp.MustCompile(`["'](:?[\w:-]+)["']`)
)

func (d *scriptDiscovery) gradleSettings(dir string) string {
	if data := d.files[path.Join(dir, "settings.gradle")]; data != nil {
		return string(data)
	}
	return string(d.files[path.Join(dir, "settings.gradle.kts")])
}

func discoveryGradleMembers(settings string) []string {
	var modules []string
	for _, group := range discoveryGradleIncludes.FindAllStringSubmatch(settings, -1) {
		for _, entry := range discoveryGradleMember.FindAllStringSubmatch(group[1], -1) {
			modules = append(modules, strings.TrimPrefix(entry[1], ":"))
		}
	}
	return modules
}

func (d *scriptDiscovery) declareMembers(dir string) {
	workspace := d.document(path.Join(dir, "package.json"))["workspaces"]
	members := d.document(path.Join(dir, "pnpm-workspace.yaml"))["packages"]
	if members == nil {
		if _, ok := workspace.([]any); ok {
			members = workspace
		} else {
			members = discoveryAt(workspace, "packages")
		}
	}
	cargo := d.document(path.Join(dir, "Cargo.toml"))
	uv := discoveryAt(d.document(path.Join(dir, "pyproject.toml")), "tool", "uv", "workspace")
	dart := d.document(path.Join(dir, "pubspec.yaml"))
	deno := d.document(path.Join(dir, d.denoFile(dir)))
	pom := d.document(path.Join(dir, "pom.xml"))
	for _, value := range []any{members, discoveryAt(cargo, "workspace", "members"), discoveryAt(uv, "members"), dart["workspace"], deno["workspace"], discoveryAt(pom, "project", "modules", "module")} {
		for _, member := range discoveryStrings(value) {
			d.addMember(dir, strings.TrimPrefix(member, "!"), strings.HasPrefix(member, "!"))
		}
	}
	for _, value := range []any{discoveryAt(cargo, "workspace", "exclude"), discoveryAt(uv, "exclude")} {
		for _, member := range discoveryStrings(value) {
			d.addMember(dir, member, true)
		}
	}
	for _, match := range discoveryGoMembers.FindAllSubmatch(d.files[path.Join(dir, "go.work")], -1) {
		value := string(match[1])
		if value == "" {
			value = string(match[2])
		}
		d.addMember(dir, strings.Trim(value, "\""), false)
	}
	for _, member := range discoveryGradleMembers(d.gradleSettings(dir)) {
		d.addMember(dir, strings.ReplaceAll(member, ":", "/"), false)
	}
}

func (d *scriptDiscovery) addMember(dir, member string, excluded bool) {
	pattern := path.Join(dir, member)
	if len(pattern) > 1024 || strings.Count(pattern, "{") > 8 {
		d.limit(dir)
		return
	}
	const maxAlternatives = 512
	room := min(maxAlternatives, discoveryMaxEntries-len(d.declarations))
	alternatives := expandGlobBraces(pattern, room+1)
	if len(alternatives) > room {
		d.limit(dir)
		alternatives = alternatives[:room]
	}
	for _, alternative := range alternatives {
		d.declarations = append(d.declarations, discoveryMember{pattern: alternative, excluded: excluded})
	}
}

func (d *scriptDiscovery) denoFile(dir string) string {
	if d.has(dir, "deno.json") {
		return "deno.json"
	}
	return "deno.jsonc"
}

func (d *scriptDiscovery) indexRustBin(name string) {
	bin := path.Dir(name)
	if path.Base(name) == "main.rs" && path.Base(bin) != "bin" {
		bin = path.Dir(bin)
	}
	if path.Base(bin) == "bin" && path.Base(path.Dir(bin)) == "src" {
		dir := path.Dir(path.Dir(bin))
		d.rustBins[dir] = append(d.rustBins[dir], discoveryRelative(dir, name))
	}
}
