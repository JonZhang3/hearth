import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtemp, mkdir, writeFile, rm, symlink, realpath } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { ScriptWorkingDirectorySchema } from '@hearth/contracts';
import { discoverScriptCommands, quoteArgument } from './script-discovery.ts';
import { resolveScriptWorkingDirectory } from './script-working-directory.ts';

const directories: string[] = [];
afterEach(async () => {
  await Promise.all(
    directories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })),
  );
});
async function fixture(files: Record<string, string>) {
  const root = await mkdtemp(join(tmpdir(), 'hearth-discover-'));
  directories.push(root);
  for (const [file, text] of Object.entries(files)) {
    await mkdir(dirname(join(root, file)), { recursive: true });
    await writeFile(join(root, file), text);
  }
  return root;
}
const json = JSON.stringify;

describe('static command discovery', () => {
  test('inherits Maven wrappers for nested modules on each host platform', async () => {
    const root = await fixture({
      'pom.xml': '<project><modules><module>modules/api</module></modules></project>',
      mvnw: '',
      'mvnw.cmd': '',
      'modules/api/pom.xml': '<project><artifactId>api</artifactId></project>',
    });
    for (const platform of ['darwin', 'linux', 'win32'] as const) {
      const result = await discoverScriptCommands(root, platform);
      const rootRunner = platform === 'win32' ? '.\\mvnw.cmd' : './mvnw';
      expect(
        result.candidates.find((c) => c.workingDirectory === '.' && c.name === 'test')?.command,
      ).toBe(`${rootRunner} test`);
      expect(
        result.candidates.some((c) => c.command === `${rootRunner} -pl modules/api -am test`),
      ).toBe(true);
      const commands = result.candidates.filter((c) => c.workingDirectory === 'modules/api');
      expect(commands.map((c) => c.command).sort()).toEqual(
        ['compile', 'test', 'package', 'verify']
          .map((goal) => `${platform === 'win32' ? '..\\..\\mvnw.cmd' : '../../mvnw'} ${goal}`)
          .sort(),
      );
    }
  });

  test('inherits Cargo workspace edition without disabling automatic binaries', async () => {
    for (const edition of ['2015', '2021', '2024']) {
      const root = await fixture({
        'Cargo.toml': `[workspace]\nmembers=["app"]\n[workspace.package]\nedition="${edition}"`,
        'app/Cargo.toml':
          '[package]\nname="app"\nversion="0.1.0"\nedition.workspace=true\n[[bin]]\nname="admin"\npath="admin.rs"',
        'app/admin.rs': 'fn main() {}',
        'app/src/main.rs': 'fn main() {}',
        'app/src/bin/worker.rs': 'fn main() {}',
      });
      const result = await discoverScriptCommands(root);
      expect(
        result.candidates
          .filter((c) => c.name.startsWith('run'))
          .map((c) => c.command)
          .sort(),
      ).toEqual(
        edition === '2015'
          ? ['cargo run --bin admin']
          : ['cargo run --bin admin', 'cargo run --bin app', 'cargo run --bin worker'],
      );
    }
  });

  test('recognizes shared Xcode test plans without treating empty test actions as tests', async () => {
    const root = await fixture({
      'App.xcodeproj/xcshareddata/xcschemes/Planned.xcscheme':
        '<Scheme><TestAction><TestPlans><TestPlanReference reference="container:App.xctestplan" default="YES"/></TestPlans></TestAction></Scheme>',
      'App.xcodeproj/xcshareddata/xcschemes/Empty.xcscheme':
        '<Scheme><TestAction><Testables/><TestPlans/></TestAction></Scheme>',
    });
    const result = await discoverScriptCommands(root, 'darwin');
    expect(
      result.candidates.filter((c) => c.name.endsWith(': test')).map((c) => c.command),
    ).toEqual([
      'xcodebuild -project App.xcodeproj -scheme Planned -destination <destination> test',
    ]);
  });

  test('discovers root and declared ignored workspace members, excluding dependency and excluded trees', async () => {
    const root = await fixture({
      'package.json': json({ packageManager: 'pnpm@10.0.0', scripts: { dev: 'node dev.js' } }),
      'pnpm-workspace.yaml': "packages:\n  - 'packages/*'\n  - '!packages/legacy'\n",
      '.gitignore': 'packages/\nignored/\n',
      'packages/api/package.json': json({ scripts: { test: 'node --test' } }),
      'packages/legacy/package.json': json({ scripts: { legacy: 'exit 0' } }),
      'ignored/package.json': json({ scripts: { hidden: 'exit 0' } }),
      'node_modules/package/package.json': json({ scripts: { dependency: 'exit 0' } }),
    });
    const result = await discoverScriptCommands(root);
    expect(result.candidates.map((c) => [c.command, c.workingDirectory])).toEqual([
      ['pnpm run dev', '.'],
      ['pnpm run test', 'packages/api'],
    ]);
  });

  test('keeps manager conflicts unresolved and quotes script identifiers, not bodies', async () => {
    const root = await fixture({
      'package.json': json({ scripts: { 'test; echo injected': 'touch NEVER' } }),
      'yarn.lock': '',
      'bun.lock': '',
    });
    const result = await discoverScriptCommands(root);
    expect(result.candidates[0]?.needsInput).toBe(true);
    expect(result.candidates[0]?.alternatives).toHaveLength(2);
    expect(result.candidates[0]?.command).toBe("bun run 'test; echo injected'");
    expect(result.candidates[0]?.command).not.toContain('NEVER');
    expect(() => quoteArgument('x%PATH%', 'win32')).toThrow();
    expect(() => quoteArgument('--eval', 'darwin')).toThrow();
  });

  test('handles Python entrypoints, managers, tasks and installed environments without interpreting module:function', async () => {
    for (const [manager, evidence, config] of [
      ['uv', 'uv.lock', ''],
      ['poetry', 'poetry.lock', ''],
      ['pdm', 'pdm.lock', '[tool.pdm.scripts]\nlint="ruff check ."'],
      ['pipenv', 'Pipfile', '[scripts]\nlint="ruff check ."'],
      ['venv', '.venv/bin/python', ''],
    ]) {
      const files: Record<string, string> = {
        'pyproject.toml':
          '[project]\nname="demo"\ndependencies=["pytest>=8", "ruff"]\n[project.scripts]\nhello="demo.cli:main"\n',
        [evidence!]: manager === 'pipenv' ? config! : '',
      };
      if (manager === 'pdm') files['pyproject.toml'] = files['pyproject.toml']! + config!;
      const result = await discoverScriptCommands(await fixture(files));
      const hello = result.candidates.find((c) => c.name === 'hello')!;
      expect(hello.command).toBe(manager === 'venv' ? '.venv/bin/hello' : `${manager} run hello`);
      expect(hello.command).not.toContain('demo.cli:main');
      expect(result.candidates.some((c) => c.command.includes('-m pytest'))).toBe(true);
      expect(result.candidates.some((c) => c.command.endsWith('ruff check .'))).toBe(true);
    }
  });

  test('supports Cargo, Go, Deno and Dart workspaces', async () => {
    const root = await fixture({
      'Cargo.toml': '[workspace]\nmembers=["crates/*"]\nexclude=["crates/skip"]',
      'crates/app/Cargo.toml':
        '[package]\nname="app"\nversion="0.1.0"\n[[bin]]\nname="tool"\npath="main.rs"',
      'crates/skip/Cargo.toml': '[package]\nname="skip"',
      'go.work': 'go 1.24\nuse ./services/api',
      'services/api/go.mod': 'module example/api\ngo 1.24',
      'deno.jsonc': '{// task\n"tasks":{"serve":"deno run main.ts"},"workspace":["web"]}',
      'web/deno.json': '{"tasks":{"test":"deno test"}}',
      'mobile/pubspec.yaml': 'name: app\ndependencies:\n  flutter:\n    sdk: flutter\n',
      'mobile/lib/main.dart': 'void main() {}',
      'mobile/melos.yaml': 'scripts:\n  lint: flutter analyze\n',
    });
    const result = await discoverScriptCommands(root);
    for (const command of [
      'cargo check --workspace',
      'cargo run --bin tool',
      'go test ./...',
      'deno task serve',
      'deno task test',
      'flutter analyze',
      'melos run lint',
    ])
      expect(result.candidates.some((c) => c.command === command)).toBe(true);
    expect(result.candidates.some((c) => c.workingDirectory === 'crates/skip')).toBe(false);
    const flutterRun = result.candidates.find((c) => c.name === 'run' && c.ecosystem === 'Flutter');
    expect(flutterRun).toMatchObject({
      command: 'flutter run',
      workingDirectory: 'mobile',
      needsInput: false,
    });
    expect(flutterRun?.notes).not.toContain('parameters');
  });

  test('discovers Maven modules and Gradle Android tasks without evaluating build scripts', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'pom.xml': '<project><modules><module>api</module></modules></project>',
        mvnw: 'touch NEVER',
        'android/settings.gradle.kts': 'include(":app")',
        'android/gradlew': 'touch NEVER',
        'android/app/build.gradle.kts':
          'plugins { id("com.android.application") }\ntasks.register("smoke") { println("never") }',
      }),
    );
    expect(result.candidates.some((c) => c.command === './mvnw -pl api -am test')).toBe(true);
    expect(
      result.candidates.some(
        (c) => c.command === './gradlew :app:smoke' && c.workingDirectory === 'android',
      ),
    ).toBe(true);
    expect(result.candidates.some((c) => c.command === './gradlew :app:assemble')).toBe(true);
  });

  test('distinguishes Gradle base lifecycle tasks from Java test tasks', async () => {
    for (const plugin of ['id "base"', 'base', 'id "java"', 'java']) {
      const result = await discoverScriptCommands(
        await fixture({
          [plugin.startsWith('id ') ? 'build.gradle' : 'build.gradle.kts']:
            `plugins {\n  ${plugin}\n}\n`,
        }),
      );
      expect(result.candidates.map((c) => c.command).sort()).toEqual(
        plugin.includes('base')
          ? ['gradle assemble', 'gradle build', 'gradle check']
          : ['gradle build', 'gradle check', 'gradle test'],
      );
    }
    const explicit = await discoverScriptCommands(
      await fixture({
        'build.gradle': 'plugins { id "base" }\ntasks.register("test") { }\n',
      }),
    );
    expect(explicit.candidates.find((c) => c.command === 'gradle test')?.kind).toBe('defined');
  });

  test('resolves Gradle plugin aliases and excludes unapplied plugins and string mentions', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'settings.gradle.kts': 'include(":app", ":library")',
        gradlew: '',
        'gradle/libs.versions.toml':
          '[plugins]\nandroid-application = { id = "com.android.application", version = "9.0" }',
        'build.gradle.kts':
          'plugins {\n alias(libs.plugins.android.application)\n apply false\n}\nval description = "com.android.library"',
        'app/build.gradle.kts': 'plugins { alias(libs.plugins.android.application) }',
        'library/build.gradle.kts':
          'plugins { id("com.android.library") version "9.0" apply false }',
      }),
    );
    expect(result.candidates.map((candidate) => candidate.command).sort()).toEqual([
      './gradlew :app:assemble',
      './gradlew :app:lint',
      './gradlew :app:test',
    ]);
    const direct = await discoverScriptCommands(
      await fixture({
        'build.gradle': "apply plugin: 'java'\n",
      }),
    );
    expect(direct.candidates.some((candidate) => candidate.command === 'gradle test')).toBe(true);
    const interpolated = await discoverScriptCommands(
      await fixture({
        'build.gradle.kts':
          'plugins {\n id("com.android.application") version "${agpVersion}" // apply false belongs to root only\n}',
      }),
    );
    expect(
      interpolated.candidates.some((candidate) => candidate.command === 'gradle assemble'),
    ).toBe(true);
  });

  test('only exposes executable Python entry point groups', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'setup.cfg':
          '[options.entry_points]\nconsole_scripts =\n  cli = demo:main\npytest11 =\n  extension = demo.plugin\nsome.group =\n  handler = demo:handler\ngui_scripts =\n  gui = demo:window\n',
        '.venv/bin/python': '',
      }),
    );
    expect(
      result.candidates
        .filter((candidate) => candidate.kind === 'defined')
        .map((candidate) => candidate.command),
    ).toEqual(['.venv/bin/cli', '.venv/bin/gui']);
  });

  test('requires a Flutter application entrypoint before suggesting run', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'pubspec.yaml': 'name: ui_library\ndependencies:\n  flutter:\n    sdk: flutter\n',
        'example/pubspec.yaml': 'name: demo\ndependencies:\n  flutter:\n    sdk: flutter\n',
        'example/lib/main.dart': 'void main() {}',
      }),
    );
    expect(
      result.candidates
        .filter((candidate) => candidate.command === 'flutter run')
        .map((candidate) => candidate.workingDirectory),
    ).toEqual(['example']);
  });

  test('uses the active Deno config and requires a framework for multitarget .NET run', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'deno.json': json({ tasks: { active: 'echo active' } }),
        'deno.jsonc': json({ tasks: { inactive: 'echo inactive' } }),
        'App.csproj':
          '<Project><PropertyGroup><OutputType>Exe</OutputType><TargetFrameworks>net8.0;net9.0</TargetFrameworks></PropertyGroup></Project>',
        'Web.csproj': '<Project Sdk="Microsoft.NET.Sdk.Web"/>',
        'Library.csproj':
          '<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>',
      }),
    );
    expect(
      result.candidates
        .filter((candidate) => candidate.ecosystem === 'Deno')
        .map((candidate) => candidate.command),
    ).toEqual(['deno task active']);
    expect(
      result.candidates.find((candidate) => candidate.name === 'App.csproj: run'),
    ).toMatchObject({
      command: 'dotnet run --project App.csproj --framework <framework>',
      needsInput: true,
    });
    expect(
      result.candidates.some(
        (candidate) => candidate.command === 'dotnet run --project Web.csproj',
      ),
    ).toBe(true);
    expect(result.candidates.some((candidate) => candidate.name === 'Library.csproj: run')).toBe(
      false,
    );
  });

  test('discovers Cargo automatic binaries alongside explicit binaries and supplies required features', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'Cargo.toml':
          '[package]\nname="demo"\nversion="0.1.0"\nedition="2021"\n[[bin]]\nname="admin"\npath="admin.rs"\nrequired-features=["cli"]\n[features]\ncli=[]\n',
        'admin.rs': 'fn main() {}',
        'src/main.rs': 'fn main() {}',
        'src/bin/worker.rs': 'fn main() {}',
        'src/bin/server/main.rs': 'fn main() {}',
      }),
    );
    expect(
      result.candidates
        .filter((candidate) => candidate.name.startsWith('run'))
        .map((candidate) => candidate.command)
        .sort(),
    ).toEqual([
      'cargo run --bin admin --features cli',
      'cargo run --bin demo',
      'cargo run --bin server',
      'cargo run --bin worker',
    ]);
    for (const config of ['autobins=false\n', '']) {
      const disabled = await discoverScriptCommands(
        await fixture({
          'Cargo.toml': `[package]\nname="demo"\nversion="0.1.0"\n${config}[[bin]]\nname="admin"\npath="admin.rs"\n`,
          'admin.rs': 'fn main() {}',
          'src/main.rs': 'fn main() {}',
        }),
      );
      expect(
        disabled.candidates
          .filter((candidate) => candidate.name.startsWith('run'))
          .map((candidate) => candidate.command),
      ).toEqual(['cargo run --bin admin']);
    }
  });

  test('reads .NET, Composer and Rake declarations, keeping namespace scopes correct', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'dotnet/App.csproj':
          '<Project><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>',
        'dotnet/App.Tests.csproj':
          '<Project><PropertyGroup><IsTestProject>true</IsTestProject></PropertyGroup></Project>',
        'php/composer.json': json({ scripts: { test: ['Handler::test', 'php test.php'] } }),
        'ruby/Gemfile': 'gem "rspec"',
        'ruby/Rakefile':
          'namespace :db do\n task :check do\n  puts "hello"\n end\n task :lint\nend\n',
      }),
    );
    for (const command of [
      'dotnet run --project App.csproj',
      'dotnet test App.Tests.csproj',
      'composer run-script test',
      'bundle exec rspec',
      'bundle exec rake db:check',
      'bundle exec rake db:lint',
    ])
      expect(result.candidates.some((c) => c.command === command)).toBe(true);
  });

  test('requires confirmation for rake files whose loading cannot be established', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'ruby/Rakefile': 'task :hello\ntask :greet, [:name]\n',
        'ruby/unused.rake': 'task :isolated\n',
        'standalone/tasks.rake': 'task :standalone\n',
      }),
    );
    expect(result.candidates.find((c) => c.command === 'rake hello')?.needsInput).toBe(false);
    expect(result.candidates.find((c) => c.command === 'rake greet')?.needsInput).toBe(true);
    for (const command of ['rake isolated', 'rake standalone']) {
      const candidate = result.candidates.find((c) => c.command === command);
      expect(candidate?.needsInput).toBe(true);
      expect(candidate?.notes).toContain('dynamic');
    }
  });

  test('supports literal task includes, private tasks and required arguments', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        Makefile: '.PHONY: test\ntest:\n\t@echo test\n%.o: %.c\ninclude tools.mk\n',
        'tools.mk': 'lint:\n\t@echo lint\ninclude Makefile',
        justfile:
          '[private]\nsecret:\n  echo hi\nserve port:\n  echo {{port}}\nimport "common.just"\n',
        'common.just': 'check:\n  echo ok\nimport "justfile"',
        'Taskfile.yml':
          'version: "3"\ntasks:\n  test:\n    cmds: [echo test]\n  hidden:\n    internal: true\n  deploy:\n    requires:\n      vars: [STAGE]\nincludes:\n  api: ./tasks.yml\n',
        'tasks.yml': 'version: "3"\ntasks:\n  check:\n    cmds: [echo check]\n',
      }),
    );
    for (const command of ['make test', 'make lint', 'just check', 'task test', 'task api:check'])
      expect(result.candidates.some((c) => c.command === command)).toBe(true);
    expect(
      result.candidates.some(
        (c) => c.name === 'secret' || c.name === 'hidden' || c.name === '.PHONY',
      ),
    ).toBe(false);
    expect(result.candidates.find((c) => c.name === 'serve')?.needsInput).toBe(true);
    expect(result.candidates.find((c) => c.name === 'deploy')?.needsInput).toBe(true);
  });

  test('uses Task entrypoint precedence and retains explicitly included distribution tasks', async () => {
    const taskfile = (name: string) =>
      `version: "3"\ntasks:\n  ${name}:\n    cmds: [echo ${name}]\n`;
    for (const entry of [
      'Taskfile.yml',
      'taskfile.yml',
      'Taskfile.yaml',
      'taskfile.yaml',
      'Taskfile.dist.yml',
      'taskfile.dist.yml',
      'Taskfile.dist.yaml',
      'taskfile.dist.yaml',
    ]) {
      const result = await discoverScriptCommands(await fixture({ [entry]: taskfile('actual') }));
      expect(result.candidates.map((c) => c.command)).toEqual(['task actual']);
    }
    const files = {
      'Taskfile.yml': taskfile('actual'),
      'Taskfile.yaml': taskfile('alternate'),
      'Taskfile.dist.yml': taskfile('fallback'),
    };
    const result = await discoverScriptCommands(await fixture(files));
    expect(result.candidates.map((c) => c.command)).toEqual(['task actual']);
    const included = await discoverScriptCommands(
      await fixture({
        ...files,
        'Taskfile.yml': `${files['Taskfile.yml']}includes:\n  dist: ./Taskfile.dist.yml\n`,
      }),
    );
    expect(included.candidates.map((c) => c.command).sort()).toEqual([
      'task actual',
      'task dist:fallback',
    ]);
  });

  test('excludes internal Task includes and their descendants while retaining public includes', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'Taskfile.yml':
          'version: "3"\nincludes:\n  hidden:\n    taskfile: ./helpers.yml\n    internal: true\n  public: ./helpers.yml\n',
        'helpers.yml':
          'version: "3"\nincludes:\n  nested: ./nested.yml\ntasks:\n  helper:\n    cmds: [echo helper]\n  private:\n    internal: true\n    cmds: [echo private]\n',
        'nested.yml': 'version: "3"\ntasks:\n  child:\n    cmds: [echo child]\n',
      }),
    );
    expect(result.candidates.map((c) => c.command).sort()).toEqual([
      'task public:helper',
      'task public:nested:child',
    ]);
  });

  test('uses Make entrypoint precedence while retaining explicitly included targets', async () => {
    for (const entrypoint of ['GNUmakefile', 'makefile', 'Makefile']) {
      const files: Record<string, string> = {
        Makefile: 'from_upper:\n\t@echo upper\n',
        'shared.mk': 'shared:\n\t@echo shared\n',
      };
      if (entrypoint !== 'Makefile') files.makefile = 'from_lower:\n\t@echo lower\n';
      if (entrypoint === 'GNUmakefile') files.GNUmakefile = 'from_gnu:\n\t@echo gnu\n';
      files[entrypoint] += '\ninclude shared.mk\n';
      const result = await discoverScriptCommands(await fixture(files));
      const expected =
        entrypoint === 'GNUmakefile'
          ? 'from_gnu'
          : entrypoint === 'makefile'
            ? 'from_lower'
            : 'from_upper';
      expect(result.candidates.map((candidate) => candidate.command).sort()).toEqual(
        [`make ${expected}`, 'make shared'].sort(),
      );
    }
    const included = await discoverScriptCommands(
      await fixture({
        GNUmakefile: 'include Makefile\n',
        Makefile: 'included:\n\t@echo included\n',
      }),
    );
    expect(included.candidates.map((candidate) => candidate.command)).toEqual(['make included']);
  });

  test('recognizes Just defaults without turning quoted values into required arguments', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        justfile: [
          'greet name="world":',
          '  echo {{name}}',
          'welcome name="hello world":',
          '  echo {{name}}',
          "serve host='http://localhost:3000':",
          '  echo {{host}}',
          'deploy target env="production":',
          '  echo {{target}} {{env}}',
          'count number=2:',
          '  echo {{number}}',
          'dynamic value=env("VALUE"):',
          '  echo {{value}}',
        ].join('\n'),
      }),
    );
    for (const name of ['greet', 'welcome', 'serve', 'count'])
      expect(result.candidates.find((candidate) => candidate.name === name)).toMatchObject({
        command: `just ${name}`,
        needsInput: false,
      });
    expect(result.candidates.find((candidate) => candidate.name === 'deploy')).toMatchObject({
      command: 'just deploy <target>',
      needsInput: true,
    });
    expect(result.candidates.some((candidate) => candidate.name === 'dynamic')).toBe(false);
    expect(result.diagnostics).toContainEqual({ path: 'justfile', code: 'unsupported' });
  });

  test('resolves CMake inheritance and Xcode shared schemes without guessing unrelated workspaces', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'CMakeLists.txt': 'message(FATAL_ERROR "never")',
        'CMakePresets.json': json({
          version: 6,
          include: ['presets/common.json'],
          configurePresets: [
            { name: 'debug', inherits: 'base' },
            { name: 'off', condition: false },
          ],
        }),
        'presets/common.json': json({
          configurePresets: [
            {
              name: 'base',
              hidden: true,
              condition: { type: 'equals', lhs: '${hostSystemName}', rhs: 'Darwin' },
            },
          ],
        }),
        'ios/App.xcodeproj/xcshareddata/xcschemes/App.xcscheme':
          '<Scheme><TestAction><Testables><TestableReference/></Testables></TestAction></Scheme>',
        'ios/Other.xcworkspace/contents.xcworkspacedata':
          '<Workspace><FileRef location="group:Other.xcodeproj"/></Workspace>',
      }),
      'darwin',
    );
    expect(result.candidates.find((c) => c.command === 'cmake --preset debug')?.needsInput).toBe(
      true,
    );
    expect(result.candidates.some((c) => c.name === 'base' || c.name === 'off')).toBe(false);
    expect(
      result.candidates.some(
        (c) => c.command === 'xcodebuild -project App.xcodeproj -scheme App build',
      ),
    ).toBe(true);
    expect(result.candidates.find((c) => c.name === 'App: test')?.needsInput).toBe(true);
  });

  test('discards partially parsed JSON while preserving valid JSONC support', async () => {
    const result = await discoverScriptCommands(
      await fixture({
        'package.json': '{"scripts":{"test":"echo test"},}',
        'php/composer.json': '{"scripts":{"broken":"echo broken"}} trailing',
        'deno.jsonc': '{// supported comment\n"tasks":{"check":"deno check main.ts"},}',
        'broken/pubspec.yaml': 'name: [unterminated',
        'broken/Broken.csproj': '<Project>',
      }),
    );
    expect(result.candidates.map((c) => c.command)).toEqual(['deno task check']);
    expect(
      result.diagnostics
        .filter((d) => d.code === 'parse')
        .map((d) => d.path)
        .sort(),
    ).toEqual(['broken/Broken.csproj', 'broken/pubspec.yaml', 'package.json', 'php/composer.json']);
  });

  test('bounds reads, rejects XML entities, malformed configuration and escaping symlinks', async () => {
    const outside = await fixture({ 'package.json': json({ scripts: { outside: 'exit 0' } }) });
    const root = await fixture({
      'package.json': '{broken',
      'pom.xml':
        '<!DOCTYPE x [<!ENTITY secret SYSTEM "file:///etc/passwd">]><project>&secret;</project>',
      'large/pyproject.toml': 'x'.repeat(1024 * 1024 + 1),
    });
    await symlink(outside, join(root, 'external'));
    await symlink(join(outside, 'package.json'), join(root, 'deno.json'));
    const result = await discoverScriptCommands(root);
    expect(result.candidates).toEqual([]);
    expect(result.truncated).toBe(true);
    expect(result.diagnostics.map((d) => d.code)).toContain('outside');
    expect(result.diagnostics.filter((d) => d.code === 'parse')).toHaveLength(2);
  });

  test('keeps identifiers stable across scans and merges repeated suggestions', async () => {
    const root = await fixture({
      'pyproject.toml': '[project]\ndependencies=["pytest"]',
      'requirements.txt': 'pytest',
    });
    const first = await discoverScriptCommands(root);
    const second = await discoverScriptCommands(root);
    expect(first).toEqual(second);
    expect(first.candidates).toHaveLength(1);
    expect(first.candidates[0]?.sources).toHaveLength(2);
  });
});

test('resolves command cwd within each Workspace and rejects unavailable or escaping directories', async () => {
  const root = await fixture({ 'packages/app/package.json': '{}' });
  const outside = await fixture({ file: '' });
  await symlink(outside, join(root, 'escape'));
  expect(await resolveScriptWorkingDirectory(root, 'packages/app')).toBe(
    await realpath(join(root, 'packages/app')),
  );
  for (const cwd of [
    '../escape',
    '/tmp',
    'C:\\temp',
    'escape',
    'missing',
    'packages/app/package.json',
  ])
    await expect(resolveScriptWorkingDirectory(root, cwd)).rejects.toThrow();
  expect(ScriptWorkingDirectorySchema.parse('./packages//app/')).toBe('packages/app');
});
