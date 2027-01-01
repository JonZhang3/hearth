package runtime

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (d *scriptDiscovery) detectCommands() {
	generated := d.discoverXcodeGen()
	for _, source := range d.fileOrder {
		if d.ctx.Err() != nil {
			return
		}
		name := path.Base(source)
		dir := path.Dir(source)
		switch {
		case name == "package.json":
			d.discoverNode(source, dir)
		case name == "deno.json" || name == "deno.jsonc":
			if name == d.denoFile(dir) {
				d.discoverDeno(source, dir)
			}
		case name == "pom.xml":
			d.discoverMaven(source, dir)
		case name == "build.gradle" || name == "build.gradle.kts":
			d.discoverGradle(source, dir)
		case name == "Cargo.toml":
			d.discoverCargo(source, dir)
		case discoveryPythonFile.MatchString(name):
			d.discoverPython(source, dir)
		case name == "go.mod":
			if discoveryGoModule.Match(d.files[source]) {
				for _, task := range []string{"build", "test", "vet"} {
					d.emit(source, "Go", task, "go "+task+" ./...", "suggested", dir, discoveryOptions{})
				}
			}
		case discoverySuffix(name, ".sln", ".slnx", ".csproj", ".fsproj", ".vbproj"):
			d.discoverDotNet(source, dir, name)
		case name == "composer.json":
			d.discoverPHP(source, dir)
		case name == "Gemfile":
			d.discoverGemfile(source, dir)
		case name == "Rakefile" || strings.HasSuffix(name, ".rake"):
			d.discoverRake(source, dir, name)
		case name == "pubspec.yaml" || name == "melos.yaml":
			d.discoverDart(source, dir, name)
		case name == "Package.swift":
			for _, task := range []string{"build", "test"} {
				d.emit(source, "Swift", task, "swift "+task, "suggested", dir, discoveryOptions{})
			}
		case strings.HasSuffix(name, ".xcscheme") && strings.Contains(source, "/xcshareddata/xcschemes/"):
			d.discoverXcodeScheme(source, generated)
		}
	}
	d.discoverTaskFiles()
	d.discoverCMake()
}

var discoveryGoModule = regexp.MustCompile(`(?m)^\s*module\s+\S+`)

func discoveryAlternatives(managers []string, notes []string, command func(string) string) (string, discoveryOptions) {
	options := discoveryOptions{notes: notes}
	primary := command(managers[0])
	if len(managers) > 1 {
		options.needsInput = true
		for index, manager := range managers {
			launcher := primary
			if index != 0 {
				launcher = command(manager)
			}
			options.alternatives = append(options.alternatives, c.ScriptDiscoveryAlternative{Label: manager, Command: launcher})
		}
	}
	return primary, options
}

func (d *scriptDiscovery) nodeManagers(dir string) ([]string, []string) {
	for _, base := range discoveryParents(dir) {
		declared, _, _ := strings.Cut(discoveryString(d.document(path.Join(base, "package.json"))["packageManager"]), "@")
		switch declared {
		case "npm", "pnpm", "yarn", "bun":
			return []string{declared}, nil
		}
		var managers []string
		if d.has(base, "bun.lock") || d.has(base, "bun.lockb") {
			managers = append(managers, "bun")
		}
		if d.has(base, "pnpm-lock.yaml") {
			managers = append(managers, "pnpm")
		}
		if d.has(base, "yarn.lock") {
			managers = append(managers, "yarn")
		}
		if d.has(base, "package-lock.json") || d.has(base, "npm-shrinkwrap.json") {
			managers = append(managers, "npm")
		}
		if len(managers) != 0 {
			return managers, nil
		}
	}
	return []string{"npm"}, []string{"inferred"}
}

func (d *scriptDiscovery) discoverNode(source, dir string) {
	tasks := discoveryObject(d.document(source)["scripts"])
	if len(tasks) == 0 {
		return
	}
	managers, notes := d.nodeManagers(dir)
	for _, task := range discoveryKeys(tasks) {
		if strings.TrimSpace(discoveryString(tasks[task])) == "" {
			continue
		}
		if quoted := d.quote(source, task); quoted != "" {
			command, options := discoveryAlternatives(managers, notes, func(manager string) string { return manager + " run " + quoted })
			d.emit(source, "Node.js", task, command, "defined", dir, options)
		}
	}
}

func (d *scriptDiscovery) discoverDeno(source, dir string) {
	tasks := discoveryObject(d.document(source)["tasks"])
	for _, task := range discoveryKeys(tasks) {
		_, script := tasks[task].(string)
		_, object := discoveryAt(tasks[task], "command").(string)
		if !script && !object {
			continue
		}
		if quoted := d.quote(source, task); quoted != "" {
			d.emit(source, "Deno", task, "deno task "+quoted, "defined", dir, discoveryOptions{})
		}
	}
}

func (d *scriptDiscovery) discoverMaven(source, dir string) {
	project := d.document(source)["project"]
	if !discoveryTruthy(project) {
		return
	}
	wrapper, runner := "mvnw", "mvn"
	if d.windows() {
		wrapper = "mvnw.cmd"
	}
	for _, base := range discoveryParents(dir) {
		if !d.has(base, wrapper) {
			continue
		}
		runner = discoveryRelative(dir, path.Join(base, wrapper))
		if !strings.HasPrefix(runner, "../") {
			runner = "./" + runner
		}
		if d.windows() {
			runner = strings.ReplaceAll(runner, "/", `\`)
		}
		break
	}
	for _, goal := range []string{"compile", "test", "package", "verify"} {
		d.emit(source, "Maven", goal, runner+" "+goal, "suggested", dir, discoveryOptions{})
	}
	for _, module := range discoveryStrings(discoveryAt(project, "modules", "module")) {
		if strings.Contains(module, "${") {
			d.diagnostic(source, "unsupported")
			continue
		}
		if quoted := d.quote(source, module); quoted != "" {
			for _, goal := range []string{"test", "package"} {
				d.emit(source, "Maven", module+": "+goal, runner+" -pl "+quoted+" -am "+goal, "suggested", dir, discoveryOptions{})
			}
		}
	}
}

var (
	discoveryGradleMap          = regexp.MustCompile(`project\(\s*["'](:?[\w:-]+)["']\s*\)\.projectDir\s*=\s*file\(\s*["']([^"']+)["']\s*\)`)
	discoveryGradleComment      = regexp.MustCompile(`(?s)/\*.*?\*/|(?m:^\s*//[^\n]*)`)
	discoveryGradleTask         = regexp.MustCompile(`(?m)^\s*(?:tasks\.register(?:<[^>]+>)?\s*\(\s*["']([\w:-]+)["']|task\s+([\w:-]+)\s*(?:\(|\{))`)
	discoveryGradleTemplate     = regexp.MustCompile(`\$\{[^{}]*\}`)
	discoveryGradleBlock        = regexp.MustCompile(`(?m)^\s*plugins\s*\{([^{}]*)\}`)
	discoveryGradleContinuation = regexp.MustCompile(`\n\s*(version|apply)\b`)
	discoveryGradleApplyWord    = regexp.MustCompile(`\bapply\b`)
	discoveryGradleApplyTrue    = regexp.MustCompile(`\bapply\s*(?:\(\s*)?true\b`)
	discoveryGradleID           = regexp.MustCompile(`^\s*id\s*(?:\(\s*["']([^"']+)["']\s*\)|["']([^"']+)["'])`)
	discoveryGradleAlias        = regexp.MustCompile(`^\s*alias\s*\(\s*libs\.plugins\.([\w.]+)\s*\)`)
	discoveryGradleBuiltin      = regexp.MustCompile("^\\s*`?(java|java-library|application|base)`?\\s*$")
	discoveryGradleApply        = regexp.MustCompile(`(?m)^\s*apply\s*(?:plugin\s*:\s*["']([^"']+)["']|\(\s*plugin\s*=\s*["']([^"']+)["']\s*\))`)
)

func (d *scriptDiscovery) discoverGradle(source, dir string) {
	root := dir
	for _, base := range discoveryParents(dir) {
		if d.has(base, "settings.gradle") || d.has(base, "settings.gradle.kts") {
			root = base
			break
		}
	}
	runner, wrapper, local := "gradle", "gradlew", "./"
	if d.windows() {
		wrapper, local = "gradlew.bat", `.\`
	}
	if d.has(root, wrapper) {
		runner = local + wrapper
	}
	module := strings.ReplaceAll(discoveryRelative(root, dir), "/", ":")
	settings := d.gradleSettings(root)
	for _, match := range discoveryGradleMap.FindAllStringSubmatch(settings, -1) {
		if path.Join(root, match[2]) == dir {
			module = strings.TrimPrefix(match[1], ":")
		}
	}
	// Gradle task availability can depend on project code outside static declarations.
	d.diagnostic(source, "unsupported")
	if module != "" {
		if !slices.Contains(discoveryGradleMembers(settings), module) {
			return
		}
		runner += " :" + module + ":"
	} else {
		runner += " "
	}
	clean := discoveryGradleComment.ReplaceAllString(string(d.files[source]), "")
	for _, match := range discoveryGradleTask.FindAllStringSubmatch(clean, -1) {
		task := match[1]
		if task == "" {
			task = match[2]
		}
		if d.quote(source, task) != "" {
			d.emit(source, "Gradle", task, runner+task, "defined", root, discoveryOptions{})
		}
	}
	plugins := d.gradlePlugins(root, clean)
	var suggested []string
	ecosystem := "Gradle"
	switch {
	case plugins["com.android.application"] || plugins["com.android.library"]:
		ecosystem, suggested = "Android", []string{"assemble", "test", "lint"}
	case plugins["java"] || plugins["java-library"] || plugins["application"]:
		suggested = []string{"build", "test", "check"}
	case plugins["base"]:
		suggested = []string{"assemble", "build", "check"}
	}
	for _, task := range suggested {
		d.emit(source, ecosystem, task, runner+task, "suggested", root, discoveryOptions{})
	}
}

func (d *scriptDiscovery) gradlePlugins(root, text string) map[string]bool {
	plugins := make(map[string]bool)
	catalogPath := path.Join(root, "gradle/libs.versions.toml")
	if strings.Contains(text, "libs.plugins.") {
		d.read(catalogPath)
	}
	catalog := discoveryObject(d.document(catalogPath)["plugins"])
	blocks := discoveryGradleTemplate.ReplaceAllString(text, "__interpolation__")
	for _, block := range discoveryGradleBlock.FindAllStringSubmatch(blocks, -1) {
		declarations := discoveryGradleContinuation.ReplaceAllString(block[1], " $1")
		for _, line := range strings.FieldsFunc(declarations, func(char rune) bool { return char == ';' || char == '\n' }) {
			statement, _, _ := strings.Cut(line, "//")
			if discoveryGradleApplyWord.MatchString(statement) && !discoveryGradleApplyTrue.MatchString(statement) {
				continue
			}
			if id := discoveryGradleID.FindStringSubmatch(statement); id != nil {
				plugins[id[1]+id[2]] = true
				continue
			}
			if alias := discoveryGradleAlias.FindStringSubmatch(statement); alias != nil {
				for key, value := range catalog {
					if strings.NewReplacer("-", ".", "_", ".").Replace(key) != alias[1] {
						continue
					}
					id := discoveryString(discoveryAt(value, "id"))
					if version, ok := value.(string); ok {
						id, _, _ = strings.Cut(version, ":")
					}
					if id != "" {
						plugins[id] = true
					}
				}
			}
			if builtin := discoveryGradleBuiltin.FindStringSubmatch(statement); builtin != nil {
				plugins[builtin[1]] = true
			}
		}
	}
	for _, match := range discoveryGradleApply.FindAllStringSubmatch(text, -1) {
		plugins[match[1]+match[2]] = true
	}
	return plugins
}

func (d *scriptDiscovery) discoverCargo(source, dir string) {
	doc := d.document(source)
	pkg, workspace := discoveryObject(doc["package"]), discoveryObject(doc["workspace"])
	if pkg == nil && workspace == nil {
		return
	}
	for _, task := range []string{"check", "build", "test"} {
		d.emit(source, "Rust", task, "cargo "+task, "suggested", dir, discoveryOptions{})
		if workspace != nil {
			d.emit(source, "Rust", "workspace: "+task, "cargo "+task+" --workspace", "suggested", dir, discoveryOptions{})
		}
	}
	bins := make(map[string]discoveryDocument)
	explicit := discoveryArray(doc["bin"])
	pkgName := discoveryString(pkg["name"])
	for _, item := range explicit {
		bin := discoveryObject(item)
		name := discoveryString(bin["name"])
		if name == "" {
			name = pkgName
		}
		if name != "" {
			bins[name] = bin
		}
	}
	edition := pkg["edition"]
	if discoveryAt(edition, "workspace") == true {
		workspaceDir, ok := pkg["workspace"].(string)
		if ok {
			workspaceDir = path.Join(dir, workspaceDir)
		} else {
			for _, base := range discoveryParents(dir) {
				if d.document(path.Join(base, "Cargo.toml"))["workspace"] != nil {
					workspaceDir = base
					break
				}
			}
		}
		if workspaceDir != "" {
			edition = discoveryAt(d.document(path.Join(workspaceDir, "Cargo.toml")), "workspace", "package", "edition")
		}
	}
	automatic := len(explicit) == 0 || !slices.Contains([]string{"2015", ""}, discoveryString(edition))
	if value := pkg["autobins"]; value != nil {
		automatic = discoveryTruthy(value)
	}
	if pkg != nil && automatic {
		paths := append([]string{"src/main.rs"}, d.rustBins[dir]...)
		for _, relative := range paths {
			var name string
			switch {
			case relative == "src/main.rs":
				name = pkgName
			case path.Base(relative) == "main.rs":
				name = path.Base(path.Dir(relative))
			default:
				name = strings.TrimSuffix(path.Base(relative), ".rs")
			}
			if name == "" || bins[name] != nil || slices.ContainsFunc(explicit, func(bin any) bool { return discoveryAt(bin, "path") == relative }) {
				continue
			}
			if d.read(path.Join(dir, relative)) != nil {
				bins[name] = discoveryDocument{"path": relative}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(bins)) {
		bin := bins[name]
		label, command := "run", "cargo run"
		if len(bins) != 1 || len(explicit) != 0 || bin["path"] != "src/main.rs" {
			quoted := d.quote(source, name)
			if quoted == "" {
				continue
			}
			label, command = "run "+name, command+" --bin "+quoted
		}
		if features := discoveryStrings(bin["required-features"]); len(features) != 0 {
			quoted := d.quote(source, strings.Join(features, ","))
			if quoted == "" {
				continue
			}
			command += " --features " + quoted
		}
		d.emit(source, "Rust", label, command, "suggested", dir, discoveryOptions{})
	}
}
