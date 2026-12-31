package runtime

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	discoveryPythonFile  = regexp.MustCompile(`^(?:pyproject\.toml|Pipfile|setup\.cfg|requirements.*\.txt)$`)
	discoveryPythonGroup = regexp.MustCompile(`^\s*([A-Za-z_][\w.]*)\s*=\s*(?:[#;].*)?$`)
	discoveryPythonEntry = regexp.MustCompile(`^\s+([\w.-]+)\s*=\s*[\w.:]+`)
	discoveryPytest      = regexp.MustCompile(`(?m)(?:^|["'\s])pytest(?:["'\s<>=\[]|$)`)
	discoveryRuff        = regexp.MustCompile(`(?m)(?:^|["'\s])ruff(?:["'\s<>=\[]|$)`)
)

func (d *scriptDiscovery) pythonManagers(dir string) []string {
	for _, base := range discoveryParents(dir) {
		tool := discoveryObject(d.document(path.Join(base, "pyproject.toml"))["tool"])
		var managers []string
		for _, manager := range []string{"uv", "poetry", "pdm"} {
			if d.has(base, manager+".lock") || discoveryTruthy(tool[manager]) {
				managers = append(managers, manager)
			}
		}
		if d.has(base, "Pipfile") {
			managers = append(managers, "pipenv")
		}
		if len(managers) > 0 {
			return managers
		}
	}
	return []string{"venv"}
}

func (d *scriptDiscovery) pythonCommand(source, dir, manager, task, quoted string, module bool) string {
	if manager != "venv" {
		if module {
			return manager + " run python -m " + quoted
		}
		return manager + " run " + quoted
	}
	venv := ""
	if d.has(dir, ".venv") {
		venv = ".venv"
	} else if d.has(dir, "venv") {
		venv = "venv"
	}
	if venv == "" {
		if !module {
			return quoted
		}
		if d.windows() {
			return "python -m " + quoted
		}
		return "python3 -m " + quoted
	}
	bin := venv + "/bin/"
	if d.windows() {
		bin = venv + "/Scripts/"
	}
	if module {
		return bin + "python -m " + quoted
	}
	return d.quote(source, bin+task)
}

func (d *scriptDiscovery) discoverPython(source, dir string) {
	doc := d.document(path.Join(dir, "pyproject.toml"))
	managers := d.pythonManagers(dir)
	python := func(task, name, kind string, module bool, suffix string) {
		quoted := d.quote(source, task)
		if quoted == "" {
			return
		}
		command, options := discoveryAlternatives(managers, []string{"environment"}, func(manager string) string {
			return d.pythonCommand(source, dir, manager, task, quoted, module) + suffix
		})
		d.emit(source, "Python", name, command, kind, dir, options)
	}
	switch path.Base(source) {
	case "pyproject.toml":
		for _, task := range discoveryKeys(discoveryAt(doc, "project", "scripts")) {
			python(task, task, "defined", false, "")
		}
		poetry := discoveryObject(discoveryAt(doc, "tool", "poetry", "scripts"))
		for _, task := range discoveryKeys(poetry) {
			if _, script := poetry[task].(string); script || discoveryAt(poetry[task], "type") == "console" {
				python(task, task, "defined", false, "")
			}
		}
		for _, task := range discoveryKeys(discoveryAt(doc, "tool", "pdm", "scripts")) {
			if !strings.HasPrefix(task, "_") {
				if quoted := d.quote(source, task); quoted != "" {
					d.emit(source, "Python", task, "pdm run "+quoted, "defined", dir, discoveryOptions{notes: []string{"environment"}})
				}
			}
		}
	case "Pipfile":
		for _, task := range discoveryKeys(d.document(source)["scripts"]) {
			if quoted := d.quote(source, task); quoted != "" {
				d.emit(source, "Python", task, "pipenv run "+quoted, "defined", dir, discoveryOptions{notes: []string{"environment"}})
			}
		}
	case "setup.cfg":
		entries, executable := false, false
		for line := range strings.SplitSeq(string(d.files[source]), "\n") {
			if strings.HasPrefix(line, "[") {
				if entries {
					break
				}
				entries = strings.TrimSpace(line) == "[options.entry_points]"
				continue
			}
			if !entries {
				continue
			}
			if group := discoveryPythonGroup.FindStringSubmatch(line); group != nil {
				executable = group[1] == "console_scripts" || group[1] == "gui_scripts"
			}
			if entry := discoveryPythonEntry.FindStringSubmatch(line); executable && entry != nil {
				python(entry[1], entry[1], "defined", false, "")
			}
		}
	}
	suggestions, ok := d.pythonEvidence[dir]
	if !ok {
		suggestions.pytest = d.has(dir, "pytest.ini")
		suggestions.ruff = d.has(dir, "ruff.toml") || d.has(dir, ".ruff.toml")
		for _, file := range d.directories[dir] {
			if !discoveryPythonFile.MatchString(path.Base(file)) {
				continue
			}
			suggestions.pytest = suggestions.pytest || discoveryPytest.Match(d.files[file])
			suggestions.ruff = suggestions.ruff || discoveryRuff.Match(d.files[file])
		}
		d.pythonEvidence[dir] = suggestions
	}
	if suggestions.pytest {
		python("pytest", "pytest", "suggested", true, "")
	}
	if suggestions.ruff {
		python("ruff", "ruff check", "suggested", true, " check .")
	}
}

type discoveryPythonEvidence struct{ pytest, ruff bool }

var discoveryDotNetTest = regexp.MustCompile(`^(?:Microsoft\.NET\.Test\.Sdk|MSTest|xunit|NUnit)(?:$|\.)`)

func (d *scriptDiscovery) discoverDotNet(source, dir, name string) {
	projectFile := strings.HasSuffix(name, "proj")
	var project any
	if projectFile {
		project = d.document(source)["Project"]
		if !discoveryTruthy(project) {
			return
		}
	}
	quoted := d.quote(source, name)
	if quoted == "" {
		return
	}
	d.emit(source, ".NET", name+": build", "dotnet build "+quoted, "suggested", dir, discoveryOptions{})
	if !projectFile {
		return
	}
	test, output, frameworks := false, "", ""
	for _, group := range discoveryArray(discoveryAt(project, "PropertyGroup")) {
		doc := discoveryObject(group)
		if discoveryTruthy(doc["@_Condition"]) {
			continue
		}
		test = test || doc["IsTestProject"] == true || doc["IsTestProject"] == "true"
		if value := discoveryString(doc["OutputType"]); value != "" {
			output = value
		}
		if value := discoveryString(doc["TargetFrameworks"]); value != "" {
			frameworks = value
		}
	}
	for _, group := range discoveryArray(discoveryAt(project, "ItemGroup")) {
		doc := discoveryObject(group)
		if discoveryTruthy(doc["@_Condition"]) {
			continue
		}
		for _, item := range discoveryArray(doc["PackageReference"]) {
			if !discoveryTruthy(discoveryAt(item, "@_Condition")) &&
				discoveryDotNetTest.MatchString(discoveryString(discoveryAt(item, "@_Include"))) {
				test = true
			}
		}
	}
	if test {
		d.emit(source, ".NET", name+": test", "dotnet test "+quoted, "suggested", dir, discoveryOptions{})
	}
	web := slices.ContainsFunc(strings.Split(discoveryString(discoveryAt(project, "@_Sdk")), ";"), func(sdk string) bool {
		return strings.TrimSpace(sdk) == "Microsoft.NET.Sdk.Web"
	})
	if output == "Exe" || output == "WinExe" || (output == "" && web) {
		command, options := "dotnet run --project "+quoted, discoveryOptions{}
		if frameworks != "" {
			command += " --framework <framework>"
			options = discoveryOptions{needsInput: true, notes: []string{"parameters"}}
		}
		d.emit(source, ".NET", name+": run", command, "suggested", dir, options)
	}
}

func (d *scriptDiscovery) discoverPHP(source, dir string) {
	doc := d.document(source)
	for _, task := range discoveryKeys(doc["scripts"]) {
		if quoted := d.quote(source, task); quoted != "" {
			d.emit(source, "PHP", task, "composer run-script "+quoted, "defined", dir, discoveryOptions{})
		}
	}
	if discoveryTruthy(discoveryAt(doc, "require", "laravel/framework")) && d.has(dir, "artisan") {
		d.emit(source, "PHP", "serve", "php artisan serve", "suggested", dir, discoveryOptions{})
	}
	if discoveryTruthy(discoveryAt(doc, "require-dev", "phpunit/phpunit")) && (d.has(dir, "phpunit.xml") || d.has(dir, "phpunit.xml.dist")) {
		d.emit(source, "PHP", "test", "vendor/bin/phpunit", "suggested", dir, discoveryOptions{notes: []string{"environment"}})
	}
}

var (
	discoveryGemRSpec       = regexp.MustCompile(`(?m)^\s*gem\s+["']rspec(?:-rails)?["']`)
	discoveryGemRails       = regexp.MustCompile(`(?m)^\s*gem\s+["']rails["']`)
	discoveryRakeNamespace  = regexp.MustCompile(`^\s*namespace\s+(?::([\w]+)|["']([\w]+)["'])\s+do\s*$`)
	discoveryRakeTask       = regexp.MustCompile(`^\s*task\s+(?::([\w]+)|["']([\w:.-]+)["'])\s*(.*)$`)
	discoveryRakeBlock      = regexp.MustCompile(`\bdo(?:\s*\|[^|]*\|)?\s*$|^\s*(?:def|class|module|if|unless|case|begin)\b`)
	discoveryRakeParameters = regexp.MustCompile(`\[.*?\]`)
)

func (d *scriptDiscovery) discoverGemfile(source, dir string) {
	options := discoveryOptions{notes: []string{"environment"}}
	if discoveryGemRSpec.Match(d.files[source]) {
		d.emit(source, "Ruby", "spec", "bundle exec rspec", "suggested", dir, options)
	}
	if discoveryGemRails.Match(d.files[source]) && d.read(path.Join(dir, "bin/rails")) != nil {
		d.emit(source, "Ruby", "server", "bundle exec rails server", "suggested", dir, options)
	}
}

func (d *scriptDiscovery) discoverRake(source, dir, name string) {
	root := dir
	for _, parent := range discoveryParents(dir) {
		if d.has(parent, "Rakefile") {
			root = parent
			break
		}
	}
	prefix := "rake"
	if d.has(root, "Gemfile") {
		prefix = "bundle exec rake"
	}
	var blocks []string
	for line := range strings.SplitSeq(string(d.files[source]), "\n") {
		if d.ctx.Err() != nil {
			return
		}
		if namespace := discoveryRakeNamespace.FindStringSubmatch(line); namespace != nil {
			blocks = append(blocks, namespace[1]+namespace[2])
			continue
		}
		if strings.TrimSpace(line) == "end" {
			if len(blocks) != 0 {
				blocks = blocks[:len(blocks)-1]
			}
			continue
		}
		if task := discoveryRakeTask.FindStringSubmatch(line); task != nil && !slices.Contains(blocks, "") {
			id := task[1] + task[2]
			if len(blocks) != 0 {
				id = strings.Join(blocks, ":") + ":" + id
			}
			if quoted := d.quote(source, id); quoted != "" {
				d.emit(source, "Ruby", id, prefix+" "+quoted, "defined", root, discoveryOptions{
					needsInput: name != "Rakefile" || discoveryRakeParameters.MatchString(task[3]), notes: []string{"dynamic"},
				})
			}
		}
		if discoveryRakeBlock.MatchString(line) {
			blocks = append(blocks, "")
		}
	}
	d.diagnostic(source, "unsupported")
}

func (d *scriptDiscovery) discoverDart(source, dir, name string) {
	doc := d.document(source)
	scripts := doc["scripts"]
	if name == "pubspec.yaml" {
		if discoveryString(doc["name"]) == "" {
			return
		}
		ecosystem, runner := "Dart", "dart"
		if discoveryAt(doc, "dependencies", "flutter", "sdk") == "flutter" {
			ecosystem, runner = "Flutter", "flutter"
		}
		for _, task := range []string{"analyze", "test"} {
			d.emit(source, ecosystem, task, runner+" "+task, "suggested", dir, discoveryOptions{})
		}
		if runner == "flutter" && d.read(path.Join(dir, "lib/main.dart")) != nil {
			d.emit(source, ecosystem, "run", "flutter run", "suggested", dir, discoveryOptions{})
		}
		scripts = discoveryAt(doc, "melos", "scripts")
	}
	for _, task := range discoveryKeys(scripts) {
		if quoted := d.quote(source, task); quoted != "" {
			d.emit(source, "Dart", task, "melos run "+quoted, "defined", dir, discoveryOptions{})
		}
	}
}
