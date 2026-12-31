package runtime

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var discoveryTaskNames = []string{
	"Taskfile.yml", "taskfile.yml", "Taskfile.yaml", "taskfile.yaml",
	"Taskfile.dist.yml", "taskfile.dist.yml", "Taskfile.dist.yaml", "taskfile.dist.yaml",
}
var discoveryMakeNames = []string{"GNUmakefile", "makefile", "Makefile"}

var (
	discoveryTaskInclude   = regexp.MustCompile(`[{}$]|://`)
	discoveryTaskVariable  = regexp.MustCompile(`^[\w.-]+$`)
	discoveryMakeTarget    = regexp.MustCompile(`^([A-Za-z0-9_./ -]+)\s*:(.*)$`)
	discoveryMakeInclude   = regexp.MustCompile(`^-?include\s+([^#]+)$`)
	discoveryMakeLiteral   = regexp.MustCompile(`^[\w./:@+-]+$`)
	discoveryMakeDynamic   = regexp.MustCompile(`(?m)^\s*(?:ifeq|ifneq|ifdef|ifndef|define)\b`)
	discoveryJustRecipe    = regexp.MustCompile(`^@?([\w-]+)((?:[^:'"\n]|"(?:\\.|[^"\\])*"|'[^']*')*):(.*)$`)
	discoveryJustToken     = regexp.MustCompile(`(?:[^\s"']|"(?:\\.|[^"\\])*"|'[^']*')+`)
	discoveryJustParameter = regexp.MustCompile(`^[+*]?\$?[\w-]+(?:=(?:"(?:\\.|[^"\\])*"|'[^']*'|[\w.-]+))?$`)
	discoveryJustImport    = regexp.MustCompile(`^import\??\s+["']([^"']+)["']`)
)

type discoveryTaskFile struct {
	source, kind, root, namespace string
}

type discoveryTasks struct {
	discovery *scriptDiscovery
	visited   map[discoveryTaskFile]bool
}

func (d *scriptDiscovery) entrypoint(dir string, names []string) string {
	for _, name := range names {
		if d.has(dir, name) {
			return name
		}
	}
	return ""
}

func (d *scriptDiscovery) discoverTaskFiles() {
	tasks := discoveryTasks{discovery: d, visited: make(map[discoveryTaskFile]bool)}
	for _, file := range d.fileOrder {
		if d.ctx.Err() != nil {
			return
		}
		name, dir := path.Base(file), path.Dir(file)
		kind := ""
		switch {
		case slices.Contains(discoveryMakeNames, name):
			if name == d.entrypoint(dir, discoveryMakeNames) {
				kind = "Make"
			}
		case slices.Contains(discoveryTaskNames, name):
			if name == d.entrypoint(dir, discoveryTaskNames) {
				kind = "Task"
			}
		case name == "justfile" || name == ".justfile" || name == "Justfile":
			kind = "Just"
		}
		if kind != "" {
			tasks.read(discoveryTaskFile{source: file, kind: kind, root: dir}, 0)
		}
	}
}

func (t *discoveryTasks) read(file discoveryTaskFile, depth int) {
	d := t.discovery
	if d.ctx.Err() != nil || t.visited[file] {
		return
	}
	if depth > discoveryMaxDepth || len(t.visited) >= discoveryMaxEntries {
		d.limit(file.source)
		return
	}
	t.visited[file] = true
	data := d.read(file.source)
	if data == nil {
		return
	}
	switch file.kind {
	case "Task":
		t.readTask(file, depth)
	case "Make":
		t.readMake(file, depth, string(data))
	case "Just":
		t.readJust(file, depth, string(data))
	}
}

func (t *discoveryTasks) readTask(file discoveryTaskFile, depth int) {
	d := t.discovery
	doc := d.document(file.source)
	tasks := discoveryObject(doc["tasks"])
	for _, name := range discoveryKeys(tasks) {
		if d.ctx.Err() != nil {
			return
		}
		task := discoveryObject(tasks[name])
		if discoveryTruthy(task["internal"]) {
			continue
		}
		id := file.namespace + name
		quoted := d.quote(file.source, id)
		if quoted == "" {
			continue
		}
		command, options := "task "+quoted, discoveryOptions{}
		required := discoveryStrings(discoveryAt(task, "requires", "vars"))
		if slices.ContainsFunc(required, func(variable string) bool { return !discoveryTaskVariable.MatchString(variable) }) {
			d.diagnostic(file.source, "unsupported")
			continue
		}
		for _, variable := range required {
			command += " " + variable + "=<value>"
		}
		if len(required) > 0 {
			options = discoveryOptions{needsInput: true, notes: []string{"parameters"}}
		}
		d.emit(file.source, file.kind, id, command, "defined", file.root, options)
	}
	includes := discoveryObject(doc["includes"])
	for _, name := range discoveryKeys(includes) {
		if d.ctx.Err() != nil {
			return
		}
		include := discoveryObject(includes[name])
		if discoveryTruthy(include["internal"]) {
			continue
		}
		location, ok := includes[name].(string)
		if !ok {
			location = discoveryString(include["taskfile"])
		}
		if location == "" || discoveryTaskInclude.MatchString(location) {
			d.diagnostic(file.source, "unsupported")
			continue
		}
		next := file
		next.source = path.Join(path.Dir(file.source), location)
		if !discoverySuffix(next.source, ".yml", ".yaml") {
			entry := d.entrypoint(next.source, discoveryTaskNames)
			if entry == "" {
				entry = "Taskfile.yml"
			}
			next.source = path.Join(next.source, entry)
		}
		if !discoveryTruthy(include["flatten"]) {
			next.namespace += name + ":"
		}
		t.read(next, depth+1)
	}
}

func (t *discoveryTasks) readMake(file discoveryTaskFile, depth int, data string) {
	d := t.discovery
	dynamic := discoveryMakeDynamic.MatchString(data)
	options := discoveryOptions{}
	if dynamic {
		options = discoveryOptions{needsInput: true, notes: []string{"dynamic"}}
	}
	for line := range strings.SplitSeq(data, "\n") {
		if d.ctx.Err() != nil {
			return
		}
		if strings.HasPrefix(line, "\t") {
			continue
		}
		if target := discoveryMakeTarget.FindStringSubmatch(line); target != nil && !strings.HasPrefix(target[2], "=") {
			for _, name := range strings.Fields(target[1]) {
				if strings.HasPrefix(name, ".") || strings.Contains(name, "/") {
					continue
				}
				if quoted := d.quote(file.source, name); quoted != "" {
					d.emit(file.source, file.kind, name, "make "+quoted, "defined", file.root, options)
				}
			}
		}
		if include := discoveryMakeInclude.FindStringSubmatch(line); include != nil {
			for _, location := range strings.Fields(include[1]) {
				if !discoveryMakeLiteral.MatchString(location) {
					d.diagnostic(file.source, "unsupported")
					continue
				}
				next := file
				next.source = path.Join(file.root, location)
				t.read(next, depth+1)
			}
		}
	}
	if dynamic || strings.Contains(data, "$(") {
		d.diagnostic(file.source, "unsupported")
	}
}

func (t *discoveryTasks) readJust(file discoveryTaskFile, depth int, data string) {
	d := t.discovery
	private := false
	for line := range strings.SplitSeq(data, "\n") {
		if d.ctx.Err() != nil {
			return
		}
		if strings.HasPrefix(line, "[private]") {
			private = true
			continue
		}
		if recipe := discoveryJustRecipe.FindStringSubmatch(line); recipe != nil && !strings.HasPrefix(recipe[3], "=") {
			hidden := private || strings.HasPrefix(recipe[1], "_")
			private = false
			if hidden {
				continue
			}
			tokens := discoveryJustToken.FindAllString(recipe[2], -1)
			if slices.ContainsFunc(tokens, func(token string) bool { return !discoveryJustParameter.MatchString(token) }) {
				d.diagnostic(file.source, "unsupported")
				continue
			}
			id := file.namespace + recipe[1]
			quoted := d.quote(file.source, id)
			if quoted == "" {
				continue
			}
			command, options := "just "+quoted, discoveryOptions{}
			for _, token := range tokens {
				if strings.Contains(token, "=") || strings.HasPrefix(token, "*") {
					continue
				}
				parameter := strings.TrimPrefix(strings.TrimPrefix(token, "+"), "$")
				command += " <" + parameter + ">"
				options.needsInput = true
			}
			if options.needsInput {
				options.notes = []string{"parameters"}
			}
			d.emit(file.source, file.kind, id, command, "defined", file.root, options)
		}
		if include := discoveryJustImport.FindStringSubmatch(line); include != nil {
			next := file
			next.source = path.Join(path.Dir(file.source), include[1])
			t.read(next, depth+1)
		}
	}
}

type discoveryCMakeDocument struct {
	source string
	doc    discoveryDocument
}

func (d *scriptDiscovery) discoverCMake() {
	for _, source := range d.fileOrder {
		if d.ctx.Err() != nil {
			return
		}
		dir, name := path.Dir(source), path.Base(source)
		switch name {
		case "CMakeLists.txt":
			if !d.has(dir, "CMakePresets.json") && !d.has(dir, "CMakeUserPresets.json") {
				options := discoveryOptions{needsInput: true, notes: []string{"parameters"}}
				d.emit(source, "CMake", "configure", "cmake -S . -B <build-directory>", "suggested", dir, options)
				d.emit(source, "CMake", "build", "cmake --build <build-directory>", "suggested", dir, options)
			}
		case "CMakeUserPresets.json", "CMakePresets.json":
			var documents []discoveryCMakeDocument
			seen := make(map[string]bool)
			d.loadCMake(source, 0, seen, &documents)
			if name == "CMakeUserPresets.json" {
				d.loadCMake(path.Join(dir, "CMakePresets.json"), 0, seen, &documents)
			}
			d.emitCMake(dir, documents)
		}
	}
}

func (d *scriptDiscovery) loadCMake(source string, depth int, seen map[string]bool, documents *[]discoveryCMakeDocument) {
	if d.ctx.Err() != nil || seen[source] {
		return
	}
	if depth > discoveryMaxDepth {
		d.limit(source)
		return
	}
	seen[source] = true
	if d.read(source) == nil {
		return
	}
	doc := d.document(source)
	*documents = append(*documents, discoveryCMakeDocument{source: source, doc: doc})
	for _, include := range discoveryStrings(doc["include"]) {
		if strings.Contains(include, "$") {
			d.diagnostic(source, "unsupported")
			continue
		}
		d.loadCMake(path.Join(path.Dir(source), include), depth+1, seen, documents)
	}
}

func (d *scriptDiscovery) emitCMake(dir string, documents []discoveryCMakeDocument) {
	for _, group := range [...]struct{ key, runner string }{
		{"configurePresets", "cmake --preset"}, {"buildPresets", "cmake --build --preset"}, {"testPresets", "ctest --preset"},
	} {
		presets := make(map[string]discoveryCMakeDocument)
		var names []string
		for _, document := range documents {
			for _, item := range discoveryArray(document.doc[group.key]) {
				preset := discoveryObject(item)
				name := discoveryString(preset["name"])
				if _, exists := presets[name]; name == "" || exists {
					continue
				}
				presets[name] = discoveryCMakeDocument{source: document.source, doc: preset}
				names = append(names, name)
			}
		}
		conditions := make(map[string]discoveryCMakeCondition)
		for _, name := range names {
			if d.ctx.Err() != nil {
				return
			}
			preset := presets[name]
			if discoveryTruthy(preset.doc["hidden"]) {
				continue
			}
			condition := discoveryInheritedCondition(name, presets, conditions, 0)
			if condition.value == false {
				continue
			}
			if quoted := d.quote(preset.source, name); quoted != "" {
				options := discoveryOptions{}
				if condition.value != nil && condition.value != true {
					options = discoveryOptions{needsInput: true, notes: []string{"dynamic"}}
				}
				d.emit(preset.source, "CMake", name, group.runner+" "+quoted, "defined", dir, options)
			}
		}
	}
}

type discoveryCMakeCondition struct {
	value    any
	explicit bool
}

func discoveryInheritedCondition(name string, presets map[string]discoveryCMakeDocument, conditions map[string]discoveryCMakeCondition, depth int) discoveryCMakeCondition {
	unknown := discoveryCMakeCondition{value: "unknown", explicit: true}
	if depth >= 128 {
		return unknown
	}
	if condition, ok := conditions[name]; ok {
		return condition
	}
	preset, ok := presets[name]
	if !ok {
		return unknown
	}
	// Mark an active lookup so invalid cyclic inheritance terminates.
	conditions[name] = unknown
	value, explicit := preset.doc["condition"]
	condition := discoveryCMakeCondition{value: value, explicit: explicit}
	if !condition.explicit {
		for _, parent := range discoveryStrings(preset.doc["inherits"]) {
			condition = discoveryInheritedCondition(parent, presets, conditions, depth+1)
			if condition.explicit {
				break
			}
		}
	}
	conditions[name] = condition
	return condition
}
