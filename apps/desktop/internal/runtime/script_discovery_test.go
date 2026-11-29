package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Discovery must return launchers with the correct Worktree-relative ownership,
// without evaluating project scripts or shell expressions during inspection.
func TestScriptDiscoveryKeepsCommandsAsData(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string]string{
		"package.json":              `{"packageManager":"bun@1.3.0","workspaces":["packages/*"],"scripts":{"build":"touch MUST_NOT_RUN"}}`,
		"packages/app/package.json": `{"scripts":{"test":"touch MUST_NOT_RUN"}}`,
		"go.mod":                    "module example.com/test\n",
	}
	for name, contents := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := DiscoverScriptCommands(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, candidate := range result.Candidates {
		seen[candidate.WorkingDirectory+":"+candidate.Command] = true
	}
	for _, key := range []string{".:bun run build", "packages/app:bun run test", ".:go build ./...", ".:go test ./...", ".:go vet ./..."} {
		if !seen[key] {
			t.Fatalf("wrong launcher or cwd for %q: %#v", key, result)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "MUST_NOT_RUN")); !os.IsNotExist(err) {
		t.Fatal("discovery executed project code")
	}
}

// A project cannot use configuration discovery to read outside its Worktree or
// expand XML entities; overlarge documents must be reported rather than parsed.
func TestScriptDiscoveryPreservesReadBoundaries(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "package.json"), []byte(`{"scripts":{"outside":"echo secret"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"package.json": "{broken", "pom.xml": `<!DOCTYPE x [<!ENTITY secret SYSTEM "file:///etc/passwd">]><project>&secret;</project>`, "pyproject.toml": strings.Repeat("x", 1024*1024+1)}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "package.json"), filepath.Join(root, "deno.json")); err != nil {
		t.Fatal(err)
	}
	result, err := DiscoverScriptCommands(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for _, diagnostic := range result.Diagnostics {
		codes[diagnostic.Code]++
	}
	if len(result.Candidates) != 0 || !result.Truncated || codes["outside"] == 0 || codes["parse"] != 2 {
		t.Fatalf("read boundary or failure reporting lost: %#v", result)
	}
}

func TestScriptDiscoveryPreservesDirectoryGlobstarRules(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, dir := range []string{"generated", "generated/nested", "other"} {
		folder := filepath.Join(root, dir)
		if err := os.MkdirAll(folder, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "package.json"), []byte(`{"scripts":{"build":"echo build"}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		rules string
		want  []string
	}{
		{"generated/**/\n", []string{"other"}},
		{"generated/**/\n!generated/package.json\n", []string{"other"}},
		{"generated/**\n!generated/package.json\n", []string{"generated", "other"}},
	} {
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(test.rules), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := DiscoverScriptCommands(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, candidate := range result.Candidates {
			got = append(got, candidate.WorkingDirectory)
		}
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("rules %q yielded commands in %v, want %v", test.rules, got, test.want)
		}
	}
}

// Tool-specific launchers must keep their working directory and required input
// when users select and save a command in the Add Command dialog.
func TestScriptDiscoveryPreservesEcosystemLaunchers(t *testing.T) {
	t.Parallel()
	root := scriptDiscoveryEcosystemFixture(t)
	for _, platform := range []string{"darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			result, err := discoverScriptCommands(t.Context(), root, platform)
			if err != nil {
				t.Fatal(err)
			}
			byCommand := make(map[string]c.ScriptDiscoveryCandidate)
			for _, candidate := range result.Candidates {
				byCommand[candidate.WorkingDirectory+":"+candidate.Command] = candidate
			}
			maven, gradle := "../mvnw verify", "./gradlew :app:assemble"
			if platform == "windows" {
				maven, gradle = `..\mvnw.cmd verify`, `.\gradlew.bat :app:assemble`
			}
			for _, key := range []string{
				"node/packages/visible:pnpm run test", "node/nested/team/2:pnpm run lint", "deno:deno task check",
				"maven/module:" + maven, "gradle:" + gradle, "gradle:" + strings.Replace(gradle, "assemble", "custom", 1),
				"cargo:cargo build --workspace", "cargo/member:cargo run --bin cli --features extra", "cargo/member:cargo run --bin other",
				"python:uv run hello", "python:uv run python -m pytest", "python:uv run python -m ruff check .",
				"go/sub:go vet ./...", "dotnet:dotnet test app.csproj", "dotnet:dotnet run --project app.csproj --framework <framework>",
				"php:composer run-script static", "php:php artisan serve", "php:vendor/bin/phpunit",
				"ruby:bundle exec rake db:seed", "ruby:bundle exec rails server", "ruby:bundle exec rspec",
				"flutter:flutter run", "flutter:melos run lint", "swift:swift test",
				"xcode:xcodebuild -workspace Sample.xcworkspace -scheme Main -destination <destination> test",
				"make:make clean", "make:make included", "just:just greet <name>", "just:just imported",
				"task:task sub:deploy ENV=<value>", "task:task 123", "task:task test", "cmake:cmake --preset development", "cmake:ctest --preset tests",
			} {
				if _, ok := byCommand[key]; !ok {
					t.Errorf("missing %q", key)
				}
			}
			for _, key := range []string{"node/packages/excluded:pnpm run test", "node/private:pnpm run secret", "task:task hidden:deploy", "cmake:cmake --preset disabled", "make:make wrong"} {
				if _, ok := byCommand[key]; ok {
					t.Errorf("offered unavailable command %q", key)
				}
			}
			task := byCommand["task:task sub:deploy ENV=<value>"]
			if !task.NeedsInput || !slices.Equal(task.Notes, []string{"parameters"}) || !slices.Equal(task.Sources, []string{"task/tools/tasks.yml"}) {
				t.Errorf("Task include should retain root, source and parameter prompt: %+v", task)
			}
			python := byCommand["python:uv run hello"]
			if len(python.Alternatives) != 2 || python.Alternatives[1].Command != "poetry run hello" || !python.NeedsInput {
				t.Errorf("Python should require a choice when multiple managers apply: %+v", python)
			}
			xcode := byCommand["xcode:xcodebuild -workspace Sample.xcworkspace -scheme Main -destination <destination> test"]
			if !xcode.NeedsInput || slices.Contains(xcode.Notes, "platform") != (platform == "windows") {
				t.Errorf("Xcode test needs a destination and reports unsupported platforms: %+v", xcode)
			}
			found := make(map[string]bool)
			for _, candidate := range result.Candidates {
				if (candidate.WorkingDirectory == "generated" || candidate.WorkingDirectory == "generated-json") && strings.HasPrefix(candidate.Name, "App: run") {
					found[candidate.WorkingDirectory] = true
					if !strings.Contains(candidate.Command, "xcrun simctl launch") || !strings.Contains(candidate.Command, "-configuration Staging") {
						t.Errorf("XcodeGen launcher must use the first declared debug configuration: %q", candidate.Name)
					}
				}
			}
			for _, directory := range []string{"generated", "generated-json"} {
				if found[directory] != (platform == "darwin") {
					t.Errorf("XcodeGen Simulator run must be offered only on macOS: %s", directory)
				}
			}
		})
	}
}

func scriptDiscoveryEcosystemFixture(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"node/.gitignore":                     "\ufeff/private/\npackages/\nnested/\n",
		"node/package.json":                   `{"packageManager":"pnpm@10","workspaces":["packages/@(visible|excluded)","{nested/team,nested/other}/{1..2}","!packages/excluded"]}`,
		"node/packages/visible/package.json":  `{"scripts":{"test":"exit 1"}}`,
		"node/packages/excluded/package.json": `{"scripts":{"test":"exit 1"}}`,
		"node/private/package.json":           `{"scripts":{"secret":"exit 1"}}`,
		"node/nested/team/2/package.json":     `{"scripts":{"lint":"exit 1"}}`,
		"deno/deno.jsonc":                     "{ // Comment\n \"tasks\": { \"check\": { \"command\": \"echo //value\" }, }, }",
		"maven/pom.xml":                       "<project><modules><module>module</module></modules></project>",
		"maven/module/pom.xml":                "<project><artifactId>module</artifactId></project>",
		"maven/mvnw":                          "", "maven/mvnw.cmd": "",
		"gradle/settings.gradle.kts": "include(\":app\")\nproject(\":app\").projectDir = file(\"actual\")",
		"gradle/gradlew":             "", "gradle/gradlew.bat": "",
		"gradle/actual/build.gradle.kts":   "plugins {\n alias(libs.plugins.android.app)\n id(\"java\") apply false\n}\ntasks.register(\"custom\") {}",
		"gradle/gradle/libs.versions.toml": "[plugins]\nandroid-app = { id = \"com.android.application\", version = \"8.0.0\" }",
		"cargo/Cargo.toml":                 "[workspace]\nmembers = [\"member\"]\n[workspace.package]\nedition = \"2024\"",
		"cargo/member/Cargo.toml":          "[package]\nname = \"member\"\nedition.workspace = true\n[[bin]]\nname = \"cli\"\npath = \"src/cli.rs\"\nrequired-features = [\"extra\"]",
		"cargo/member/src/bin/other.rs":    "",
		"python/pyproject.toml":            "[project]\ndependencies = ['pytest>=8','ruff']\n[project.scripts]\nhello = 'app:main'\n[tool.uv]\n[tool.poetry]",
		"go/.gitignore":                    "sub/\n", "go/go.work": "go 1.22\nuse (\n ./sub\n)",
		"go/sub/go.mod":     "module sample.test\n",
		"dotnet/app.csproj": "\ufeff" + `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><TargetFrameworks>net8.0;net9.0</TargetFrameworks></PropertyGroup><ItemGroup><PackageReference Include="xunit"/></ItemGroup></Project>`,
		"php/composer.json": `{"scripts":{"static":"exit 1"},"require":{"laravel/framework":"*"},"require-dev":{"phpunit/phpunit":"*"}}`,
		"php/artisan":       "", "php/phpunit.xml": "",
		"ruby/Gemfile": "gem 'rails'\ngem 'rspec'\n", "ruby/bin/rails": "",
		"ruby/Rakefile":         "namespace :db do\n  task :seed, [:value] do\n  end\nend",
		"flutter/pubspec.yaml":  "name: sample\ndependencies:\n  flutter:\n    sdk: flutter\nmelos:\n  scripts:\n    lint: flutter analyze",
		"flutter/lib/main.dart": "",
		"swift/Package.swift":   "",
		"xcode/Sample.xcodeproj/xcshareddata/xcschemes/Main.xcscheme": `<Scheme><TestAction><TestPlans><TestPlanReference reference="container:Main.xctestplan"/></TestPlans></TestAction></Scheme>`,
		"xcode/Sample.xcworkspace/contents.xcworkspacedata":           `<Workspace><FileRef location="group:Sample.xcodeproj"/></Workspace>`,
		"generated/project.yml":                                       "name: App\nconfigs:\n  Staging: debug\n  Development: debug\ntargets:\n  App:\n    type: application\n    platform: iOS\nschemes:\n  App:\n    build:\n      targets:\n        App: all\n    test:\n      testPlans:\n        - path: Main.xctestplan",
		"generated-json/project.json":                                 `{"name":"App","configs":{"Staging":"debug","Development":"debug"},"targets":{"App":{"type":"application","platform":"iOS"}},"schemes":{"App":{"build":{"targets":{"App":"all"}}}}}`,
		"make/Makefile":                                               "wrong:\n",
		"make/GNUmakefile":                                            "clean:\ninclude local.mk\n",
		"make/local.mk":                                               "included:\n",
		"just/justfile":                                               "[private]\nhidden:\n  true\ngreet name greeting=\"hello world\":\n  true\nimport 'extra.just'\n",
		"just/extra.just":                                             "imported:\n  true\n",
		"task/Taskfile.yml":                                           "tasks:\n  123: echo one\n  test: echo two\nincludes:\n  sub: tools/tasks.yml\n  hidden:\n    taskfile: tools/tasks.yml\n    internal: true\n",
		"task/tools/tasks.yml":                                        "tasks:\n  deploy:\n    requires:\n      vars: [ENV]\n",
		"cmake/CMakePresets.json":                                     `{"version": 4, "include": ["common.json"],"configurePresets":[{"name":"development","inherits":"base"},{"name":"disabled","condition":false}],"testPresets":[{"name":"tests"}]}`,
		"cmake/common.json":                                           `{"version":4,"configurePresets":[{"name":"base","hidden":true}]}`,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// An abandoned scan must not publish candidates for a Worktree the user left.
func TestScriptDiscoveryCancellationReturnsNoResult(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := DiscoverScriptCommands(ctx, t.TempDir())
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled scan returned a result or wrong error: %v, %v", result, err)
	}
}
