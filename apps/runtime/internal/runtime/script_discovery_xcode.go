package runtime

import (
	"bytes"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// XcodeGen uses the first declared debug configuration when run.config is absent.
func xcodeDefaultDebugConfig(source string, data []byte, configs discoveryDocument) string {
	if len(configs) == 0 {
		return "Debug"
	}
	if strings.HasSuffix(source, ".json") {
		var spec map[string]json.RawMessage
		if json.Unmarshal(data, &spec) == nil {
			decoder := json.NewDecoder(bytes.NewReader(spec["configs"]))
			if first, err := decoder.Token(); err == nil && first == json.Delim('{') {
				for decoder.More() {
					key, err := decoder.Token()
					if err != nil {
						break
					}
					var value json.RawMessage
					if decoder.Decode(&value) != nil {
						break
					}
					if name, ok := key.(string); ok && configs[name] == "debug" {
						return name
					}
				}
			}
		}
	} else {
		var spec struct {
			Configs yaml.Node `yaml:"configs"`
		}
		if yaml.Unmarshal(data, &spec) == nil {
			mapping := &spec.Configs
			if mapping.Kind == yaml.AliasNode {
				mapping = mapping.Alias
			}
			if mapping != nil && mapping.Kind == yaml.MappingNode {
				for i := 0; i < len(mapping.Content); i += 2 {
					var key any
					if mapping.Content[i].Decode(&key) != nil {
						continue
					}
					if name, ok := discoveryYAMLKey(key); ok && configs[name] == "debug" {
						return name
					}
				}
			}
		}
	}
	return "Debug"
}

func discoveryXcodeLiteral(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(r rune) bool { return r == '$' || r < 32 || r == 127 })
}

func (d *scriptDiscovery) discoverXcodeGen() map[string]bool {
	generated := make(map[string]bool)
	for _, source := range d.fileOrder {
		if d.ctx.Err() != nil {
			return generated
		}
		name := path.Base(source)
		switch name {
		case "project.yml", "project.yaml", "project.json":
		default:
			continue
		}
		doc := d.document(source)
		project := discoveryString(doc["name"])
		targets := discoveryObject(doc["targets"])
		if !discoveryXcodeLiteral(project) || strings.ContainsAny(project, "/\\") || len(targets) == 0 {
			continue
		}
		// Includes and templates can change the effective schemes and targets.
		if discoveryTruthy(doc["include"]) || discoveryTruthy(doc["targetTemplates"]) || discoveryTruthy(doc["schemeTemplates"]) {
			continue
		}
		cwd := path.Dir(source)
		schemes := discoveryObject(doc["schemes"])
		var defaultConfig string
		for _, schemeName := range discoveryKeys(schemes) {
			if !discoveryXcodeLiteral(schemeName) {
				continue
			}
			scheme := discoveryObject(schemes[schemeName])
			if discoveryTruthy(scheme["template"]) || discoveryTruthy(scheme["templates"]) {
				continue
			}
			buildTargets := discoveryObject(discoveryAt(scheme, "build", "targets"))
			names := discoveryKeys(buildTargets)
			if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool { _, ok := targets[name]; return !ok }) {
				continue
			}
			quotedProject, quotedScheme := d.quote(source, project+".xcodeproj"), d.quote(source, schemeName)
			if quotedProject == "" || quotedScheme == "" {
				continue
			}
			ios := !slices.ContainsFunc(names, func(name string) bool { return discoveryAt(targets[name], "platform") != "iOS" })
			generator := "xcodegen generate --spec " + name
			base := "xcodebuild -project " + quotedProject + " -scheme " + quotedScheme
			destination, ecosystem := "", "XcodeGen"
			if ios {
				destination, ecosystem = " -destination 'generic/platform=iOS Simulator'", "iOS"
			}
			emit := func(action, command string, needsInput bool) {
				options := discoveryOptions{needsInput: needsInput || d.platform != "darwin"}
				if d.platform != "darwin" {
					options.notes = []string{"platform"}
				} else if needsInput {
					options.notes = []string{"parameters"}
				}
				d.emit(source, ecosystem, schemeName+": "+action, command, "suggested", cwd, options)
			}
			emit("build", generator+" && "+base+destination+" build", false)
			generated[path.Join(cwd, project+".xcodeproj", schemeName)] = true
			tests := slices.ContainsFunc(discoveryArray(discoveryAt(scheme, "test", "targets")), func(test any) bool {
				return discoveryString(test) != "" || discoveryString(discoveryAt(test, "name")) != ""
			})
			plans := slices.ContainsFunc(discoveryArray(discoveryAt(scheme, "test", "testPlans")), func(plan any) bool {
				return discoveryString(discoveryAt(plan, "path")) != ""
			})
			if tests || plans {
				emit("test", generator+" && "+base+" -destination <destination> test", true)
			}

			run := discoveryObject(scheme["run"])
			if d.platform != "darwin" || slices.ContainsFunc(discoveryKeys(run), func(key string) bool { return key != "config" && key != "executable" }) {
				continue
			}
			var runnable []string
			for _, name := range names {
				target := targets[name]
				if discoveryAt(target, "type") == "application" && discoveryAt(target, "platform") == "iOS" &&
					slices.ContainsFunc(discoveryStrings(buildTargets[name]), func(action string) bool { return action == "all" || action == "run" || action == "running" }) {
					runnable = append(runnable, name)
				}
			}
			target := discoveryString(run["executable"])
			if target == "" && len(runnable) == 1 {
				target = runnable[0]
			}
			if !slices.Contains(runnable, target) {
				continue
			}
			config := discoveryString(run["config"])
			if config == "" {
				if defaultConfig == "" {
					defaultConfig = xcodeDefaultDebugConfig(source, d.files[source], discoveryObject(doc["configs"]))
				}
				config = defaultConfig
			}
			if !discoveryXcodeLiteral(config) {
				continue
			}
			quotedTarget, quotedConfig := d.quote(source, target), d.quote(source, config)
			if quotedTarget == "" || quotedConfig == "" {
				continue
			}
			emit("run (Simulator)", discoverySimulatorCommand(generator, base, quotedTarget, quotedConfig), false)
		}
	}
	return generated
}

func (d *scriptDiscovery) discoverXcodeScheme(source string, generated map[string]bool) {
	container, _, _ := strings.Cut(source, "/xcshareddata/")
	scheme := strings.TrimSuffix(path.Base(source), ".xcscheme")
	if generated[path.Join(container, scheme)] {
		return
	}
	dir := path.Dir(container)
	target := container
	if strings.HasSuffix(container, ".xcodeproj") {
		for _, workspace := range d.xcodeWorkspaces[dir] {
			data := d.read(path.Join(workspace, "contents.xcworkspacedata"))
			if bytes.Contains(data, []byte("group:"+path.Base(container))) {
				target = workspace
				break
			}
		}
	}
	flag := "-project"
	if strings.HasSuffix(target, ".xcworkspace") {
		flag = "-workspace"
	}
	quotedTarget, quotedScheme := d.quote(source, path.Base(target)), d.quote(source, scheme)
	if quotedTarget == "" || quotedScheme == "" {
		return
	}
	base := "xcodebuild " + flag + " " + quotedTarget + " -scheme " + quotedScheme
	options := discoveryOptions{}
	if d.platform != "darwin" {
		options = discoveryOptions{needsInput: true, notes: []string{"platform"}}
	}
	d.emit(source, "iOS", scheme+": build", base+" build", "suggested", dir, options)

	testAction := discoveryAt(d.document(source), "Scheme", "TestAction")
	if discoveryAt(testAction, "Testables", "TestableReference") != nil || discoveryAt(testAction, "TestPlans", "TestPlanReference") != nil {
		options.needsInput = true
		options.notes = append(options.notes, "parameters")
		d.emit(source, "iOS", scheme+": test", base+" -destination <destination> test", "suggested", dir, options)
	}
}

// discoverySimulatorCommand returns the interactive launcher without executing it.
func discoverySimulatorCommand(generator, base, target, config string) string {
	build := base + " -configuration " + config + ` -destination "platform=iOS Simulator,id=$device"`
	script := `set -eu
stage="Select iOS Simulator"
trap 'code=$?; if [ "$code" -ne 0 ]; then printf "%s failed (exit %s).\n" "$stage" "$code" >&2; fi' 0
devices=$(xcrun simctl list devices available --json)
field() { printf '%s' "$devices" | plutil -extract "$1" raw -o - -; }
runtimes=$(field devices)
set --
booted=
count=0
menu=
for runtime in $runtimes; do
  case "$runtime" in com.apple.CoreSimulator.SimRuntime.iOS-*) ;; *) continue ;; esac
  key=$(printf '%s' "$runtime" | sed 's/\./\\./g')
  size=$(field "devices.$key")
  i=0
  while [ "$i" -lt "$size" ]; do
    entry="devices.$key.$i"
    i=$((i + 1))
    [ "$(field "$entry.isAvailable")" = true ] || continue
    id=$(field "$entry.udid")
    state=$(field "$entry.state")
    name=$(field "$entry.name")
    set -- "$@" "$id"
    menu="$menu
$#) $name [$state]"
    if [ "$state" = Booted ]; then booted=$id; count=$((count + 1)); fi
  done
done
if [ "$count" -eq 1 ]; then
  device=$booted
elif [ "$#" -eq 1 ]; then
  device=$1
elif [ "$#" -eq 0 ]; then
  echo "No available iOS Simulator. Install an iOS runtime in Xcode." >&2
  exit 1
else
  printf '%s\nSelect iOS Simulator [1-%s]: ' "$menu" "$#"
  read -r choice
  case "$choice" in ""|*[!0-9]*) echo "Invalid selection." >&2; exit 1 ;; esac
  if [ "$choice" -lt 1 ] || [ "$choice" -gt "$#" ]; then echo "Invalid selection." >&2; exit 1; fi
  shift "$((choice - 1))"
  device=$1
fi
stage="Boot iOS Simulator"
xcrun simctl bootstatus "$device" -b
stage="Generate Xcode project"
` + generator + `
stage="Build application"
` + build + ` build
stage="Resolve application"
settings=$(` + build + ` -showBuildSettings -json)
field() { printf '%s' "$settings" | plutil -extract "$1" raw -o - -; }
index=0
app=
while name=$(field "$index.target" 2>/dev/null); do
  if [ "$name" = ` + target + ` ]; then
    directory=$(field "$index.buildSettings.TARGET_BUILD_DIR")
    product=$(field "$index.buildSettings.FULL_PRODUCT_NAME")
    app="$directory/$product"
    break
  fi
  index=$((index + 1))
done
case "$app" in
  *.app) ;;
  *) echo "Unable to resolve the built application." >&2; exit 1 ;;
esac
bundle=$(plutil -extract CFBundleIdentifier raw -o - "$app/Info.plist")
stage="Install application"
xcrun simctl install "$device" "$app"
stage="Launch application"
exec xcrun simctl launch --console-pty --terminate-running-process "$device" "$bundle"`
	return "sh -c '" + strings.ReplaceAll(script, "'", "'\\''") + "'"
}
