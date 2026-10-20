import { posix } from 'node:path';
import { detectXcodeGen } from './script-discovery-xcodegen.ts';
import type { ScriptDiscoveryCandidate } from '@hearth/contracts';
import {
  array,
  at,
  object,
  quoteArgument,
  string,
  strings,
  type DiscoveryContext,
  type Document,
} from './script-discovery.ts';

type Options = Partial<Pick<ScriptDiscoveryCandidate, 'notes' | 'needsInput' | 'alternatives'>>;
const parents = (directory: string): string[] =>
  directory === '.' ? ['.'] : [directory, ...parents(posix.dirname(directory))];
const literal = /^[\w./:@+-]+$/u;
const TASKFILE_NAMES = [
  'Taskfile.yml',
  'taskfile.yml',
  'Taskfile.yaml',
  'taskfile.yaml',
  'Taskfile.dist.yml',
  'taskfile.dist.yml',
  'Taskfile.dist.yaml',
  'taskfile.dist.yaml',
];

/** Adapt configuration data into launchers; never evaluate executable project configuration. */
export async function detectCommands(ctx: DiscoveryContext): Promise<void> {
  const generatedProjects = detectXcodeGen(ctx);
  const q = (text: string) => quoteArgument(text, ctx.platform);
  function emit(
    source: string,
    ecosystem: string,
    name: string,
    command: string,
    kind: 'defined' | 'suggested' = 'defined',
    options: Options = {},
    cwd = posix.dirname(source),
  ) {
    ctx.add({
      sources: [source],
      ecosystem,
      name,
      command,
      kind,
      workingDirectory: cwd,
      ...options,
    });
  }
  const wrapper = (dir: string, name: string, fallback: string) => {
    const executable =
      ctx.platform === 'win32' ? `${name}.${name === 'mvnw' ? 'cmd' : 'bat'}` : name;
    return ctx.has(dir, executable)
      ? `${ctx.platform === 'win32' ? '.\\' : './'}${executable}`
      : fallback;
  };
  function nodeManagers(dir: string): { managers: string[]; inferred: boolean } {
    for (const base of parents(dir)) {
      const declared = string(ctx.document(posix.join(base, 'package.json')).packageManager).split(
        '@',
      )[0];
      if (['npm', 'pnpm', 'yarn', 'bun'].includes(declared!))
        return { managers: [declared!], inferred: false };
      const locks: [string, string[]][] = [
        ['bun', ['bun.lock', 'bun.lockb']],
        ['pnpm', ['pnpm-lock.yaml']],
        ['yarn', ['yarn.lock']],
        ['npm', ['package-lock.json', 'npm-shrinkwrap.json']],
      ];
      const managers = locks
        .filter(([, files]) => files.some((f) => ctx.has(base, f)))
        .map(([manager]) => manager);
      if (managers.length) return { managers, inferred: false };
    }
    return { managers: ['npm'], inferred: true };
  }
  function pythonManagers(dir: string, doc: Document): string[] {
    for (const base of parents(dir)) {
      const config = base === dir ? doc : ctx.document(posix.join(base, 'pyproject.toml'));
      const managers = [
        ...(ctx.has(base, 'uv.lock') || at(config, 'tool', 'uv') ? ['uv'] : []),
        ...(ctx.has(base, 'poetry.lock') || at(config, 'tool', 'poetry') ? ['poetry'] : []),
        ...(ctx.has(base, 'pdm.lock') || at(config, 'tool', 'pdm') ? ['pdm'] : []),
        ...(ctx.has(base, 'Pipfile') ? ['pipenv'] : []),
      ];
      if (managers.length) return managers;
    }
    return ['venv'];
  }
  function pythonCommand(dir: string, manager: string, task: string, module = false) {
    if (manager !== 'venv') return `${manager} run ${module ? 'python -m ' : ''}${q(task)}`;
    const venv = ctx.has(dir, '.venv') ? '.venv' : ctx.has(dir, 'venv') ? 'venv' : undefined;
    if (!venv)
      return `${module ? (ctx.platform === 'win32' ? 'python -m ' : 'python3 -m ') : ''}${q(task)}`;
    const bin = ctx.platform === 'win32' ? `${venv}/Scripts` : `${venv}/bin`;
    return module ? `${q(`${bin}/python`)} -m ${q(task)}` : `${q(`${bin}/${task}`)}`;
  }

  for (const [source, text] of [...ctx.files]) {
    const name = posix.basename(source);
    const dir = posix.dirname(source);
    try {
      if (name === 'package.json') {
        const doc = ctx.document(source);
        const { managers, inferred } = nodeManagers(dir);
        for (const [task, body] of Object.entries(object(doc.scripts))) {
          if (typeof body !== 'string' || !body.trim()) continue;
          const alternatives = managers.map((manager) => ({
            label: manager,
            command: `${manager} run ${q(task)}`,
          }));
          emit(source, 'Node.js', task, alternatives[0]!.command, 'defined', {
            notes: inferred ? ['inferred'] : [],
            needsInput: managers.length > 1,
            ...(managers.length > 1 ? { alternatives } : {}),
          });
        }
      } else if (/^deno\.jsonc?$/u.test(name)) {
        if (name === 'deno.jsonc' && ctx.has(dir, 'deno.json')) continue;
        for (const [task, body] of Object.entries(object(ctx.document(source).tasks)))
          if (typeof body === 'string' || typeof object(body).command === 'string')
            emit(source, 'Deno', task, `deno task ${q(task)}`);
      } else if (name === 'pom.xml') {
        if (!ctx.document(source).project) continue;
        const wrapperName = ctx.platform === 'win32' ? 'mvnw.cmd' : 'mvnw';
        const wrapperRoot = parents(dir).find((base) => ctx.has(base, wrapperName));
        const wrapperPath =
          wrapperRoot && posix.relative(dir, posix.join(wrapperRoot, wrapperName));
        const launcher = wrapperPath
          ? q(wrapperPath.startsWith('../') ? wrapperPath : `./${wrapperPath}`)
          : 'mvn';
        // Ancestor wrapper paths contain only parent segments and the fixed executable name.
        // Convert after quoting so backslashes do not turn a PowerShell invocation into a string.
        const runner = ctx.platform === 'win32' ? launcher.replaceAll('/', '\\') : launcher;
        for (const goal of ['compile', 'test', 'package', 'verify'])
          emit(source, 'Maven', goal, `${runner} ${goal}`, 'suggested');
        for (const module of strings(at(ctx.document(source), 'project', 'modules', 'module'))) {
          if (module.includes('${')) {
            ctx.diagnostic(source, 'unsupported');
            continue;
          }
          for (const goal of ['test', 'package'])
            emit(
              source,
              'Maven',
              `${module}: ${goal}`,
              `${runner} -pl ${q(module)} -am ${goal}`,
              'suggested',
            );
        }
      } else if (/^build\.gradle(?:\.kts)?$/u.test(name)) {
        const root =
          parents(dir).find(
            (base) => ctx.has(base, 'settings.gradle') || ctx.has(base, 'settings.gradle.kts'),
          ) ?? dir;
        const runner = wrapper(root, 'gradlew', 'gradle');
        let module = posix.relative(root, dir).replaceAll('/', ':');
        const settings =
          ctx.files.get(posix.join(root, 'settings.gradle')) ??
          ctx.files.get(posix.join(root, 'settings.gradle.kts')) ??
          '';
        for (const mapping of settings.matchAll(
          /project\(\s*["'](:?[\w:-]+)["']\s*\)\.projectDir\s*=\s*file\(\s*["']([^"']+)["']\s*\)/gu,
        ))
          if (posix.normalize(posix.join(root, mapping[2]!)) === dir)
            module = mapping[1]!.replace(/^:/u, '');
        const declared =
          !module ||
          [...settings.matchAll(/^\s*include\s*\(?([^\n]+)/gmu)].some((match) =>
            [...match[1]!.matchAll(/["'](:?[\w:-]+)["']/gu)].some(
              (item) => item[1]!.replace(/^:/u, '') === module,
            ),
          );
        if (!declared) {
          ctx.diagnostic(source, 'unsupported');
          continue;
        }
        const target = (task: string) => `${runner} ${q(`${module ? `:${module}:` : ''}${task}`)}`;
        const clean = text.replace(/\/\*[\s\S]*?\*\//gu, '').replace(/^\s*\/\/.*$/gmu, '');
        for (const match of clean.matchAll(
          /^\s*(?:tasks\.register(?:<[^>]+>)?\s*\(\s*["']([\w:-]+)["']|task\s+([\w:-]+)\s*(?:\(|\{))/gmu,
        )) {
          const task = match[1] ?? match[2]!;
          emit(source, 'Gradle', task, target(task), 'defined', {}, root);
        }
        const plugins = await gradlePlugins(ctx, root, clean);
        const android = ['com.android.application', 'com.android.library'].some((id) =>
          plugins.has(id),
        );
        const java = ['java', 'java-library', 'application'].some((id) => plugins.has(id));
        const base = plugins.has('base');
        const tasks = android
          ? ['assemble', 'test', 'lint']
          : java
            ? ['build', 'test', 'check']
            : base
              ? ['assemble', 'build', 'check']
              : [];
        for (const task of tasks)
          emit(source, android ? 'Android' : 'Gradle', task, target(task), 'suggested', {}, root);
        ctx.diagnostic(source, 'unsupported');
      } else if (name === 'Cargo.toml') {
        const doc = ctx.document(source);
        if (!doc.package && !doc.workspace) continue;
        for (const task of ['check', 'build', 'test'])
          emit(source, 'Rust', task, `cargo ${task}`, 'suggested');
        if (doc.workspace)
          for (const task of ['check', 'build', 'test'])
            emit(source, 'Rust', `workspace: ${task}`, `cargo ${task} --workspace`, 'suggested');
        const bins = new Map<string, Document>();
        const explicit = array(doc.bin).map(object);
        for (const bin of explicit) {
          const name = string(bin.name) || string(at(doc, 'package', 'name'));
          if (name) bins.set(name, bin);
        }
        const declaredEdition = at(doc, 'package', 'edition');
        const workspaceRoot = at(doc, 'package', 'workspace');
        const workspaceDirectory =
          typeof workspaceRoot === 'string'
            ? posix.normalize(posix.join(dir, workspaceRoot))
            : parents(dir).find((base) => ctx.document(posix.join(base, 'Cargo.toml')).workspace);
        const edition =
          object(declaredEdition).workspace === true && workspaceDirectory
            ? at(
                ctx.document(posix.join(workspaceDirectory, 'Cargo.toml')),
                'workspace',
                'package',
                'edition',
              )
            : declaredEdition;
        const automatic =
          at(doc, 'package', 'autobins') ??
          !(explicit.length && ['2015', ''].includes(string(edition)));
        if (doc.package && automatic) {
          const paths = [
            posix.join(dir, 'src/main.rs'),
            ...[...ctx.entries].filter((path) =>
              /^src\/bin\/(?:[^/]+\.rs|[^/]+\/main\.rs)$/u.test(posix.relative(dir, path)),
            ),
          ];
          for (const path of paths) {
            const relative = posix.relative(dir, path);
            const binName =
              relative === 'src/main.rs'
                ? string(at(doc, 'package', 'name'))
                : posix.basename(path) === 'main.rs'
                  ? posix.basename(posix.dirname(path))
                  : posix.basename(path, '.rs');
            if (!binName || bins.has(binName) || explicit.some((bin) => bin.path === relative))
              continue;
            if (await existsRead(ctx, path)) bins.set(binName, { path: relative });
          }
        }
        for (const [binName, bin] of bins) {
          const features = strings(bin['required-features']);
          const simpleMain = bins.size === 1 && !explicit.length && bin.path === 'src/main.rs';
          emit(
            source,
            'Rust',
            simpleMain ? 'run' : `run ${binName}`,
            `cargo run${simpleMain ? '' : ` --bin ${q(binName)}`}${features.length ? ` --features ${q(features.join(','))}` : ''}`,
            'suggested',
          );
        }
      } else if (
        name === 'pyproject.toml' ||
        name === 'Pipfile' ||
        name === 'setup.cfg' ||
        /^requirements.*\.txt$/u.test(name)
      ) {
        const doc = ctx.document(posix.join(dir, 'pyproject.toml'));
        const managers = pythonManagers(dir, doc);
        function python(task: string, kind: 'defined' | 'suggested', module = false) {
          const alternatives = managers.map((manager) => ({
            label: manager,
            command: pythonCommand(dir, manager, task, module),
          }));
          emit(source, 'Python', task, alternatives[0]!.command, kind, {
            notes: ['environment'],
            needsInput: alternatives.length > 1,
            ...(alternatives.length > 1 ? { alternatives } : {}),
          });
        }
        if (name === 'pyproject.toml') {
          for (const task of Object.keys(object(at(doc, 'project', 'scripts'))))
            python(task, 'defined');
          for (const [task, definition] of Object.entries(
            object(at(doc, 'tool', 'poetry', 'scripts')),
          ))
            if (typeof definition === 'string' || object(definition).type === 'console')
              python(task, 'defined');
          for (const task of Object.keys(object(at(doc, 'tool', 'pdm', 'scripts'))))
            if (!task.startsWith('_'))
              emit(source, 'Python', task, `pdm run ${q(task)}`, 'defined', {
                notes: ['environment'],
              });
        }
        if (name === 'Pipfile')
          for (const task of Object.keys(object(ctx.document(source).scripts)))
            emit(source, 'Python', task, `pipenv run ${q(task)}`, 'defined', {
              notes: ['environment'],
            });
        if (name === 'setup.cfg') {
          const block =
            /^\[options\.entry_points\]\s*\n([\s\S]*?)(?=^\[|$(?![\s\S]))/mu.exec(text)?.[1] ?? '';
          let executableGroup = false;
          for (const line of block.split('\n')) {
            const group = /^\s*([A-Za-z_][\w.]*)\s*=\s*(?:[#;].*)?$/u.exec(line);
            if (group) executableGroup = ['console_scripts', 'gui_scripts'].includes(group[1]!);
            const entry = /^\s+([\w.-]+)\s*=\s*[\w.:]+/u.exec(line);
            if (executableGroup && entry) python(entry[1]!, 'defined');
          }
        }
        const all = [...ctx.files]
          .filter(
            ([file]) =>
              posix.dirname(file) === dir &&
              /pyproject\.toml|Pipfile|requirements.*\.txt|setup\.cfg/u.test(posix.basename(file)),
          )
          .map(([, body]) => body)
          .join('\n');
        if (/(?:^|["'\s])pytest(?:["'\s<>=\[]|$)/mu.test(all) || ctx.has(dir, 'pytest.ini'))
          python('pytest', 'suggested', true);
        if (
          /(?:^|["'\s])ruff(?:["'\s<>=\[]|$)/mu.test(all) ||
          ctx.has(dir, 'ruff.toml') ||
          ctx.has(dir, '.ruff.toml')
        ) {
          const alternatives = managers.map((manager) => ({
            label: manager,
            command: `${pythonCommand(dir, manager, 'ruff', true)} check .`,
          }));
          emit(source, 'Python', 'ruff check', alternatives[0]!.command, 'suggested', {
            notes: ['environment'],
            needsInput: alternatives.length > 1,
            ...(alternatives.length > 1 ? { alternatives } : {}),
          });
        }
      } else if (name === 'go.mod') {
        if (!/^\s*module\s+\S+/mu.test(text)) continue;
        for (const task of ['build', 'test', 'vet'])
          emit(source, 'Go', task, `go ${task} ./...`, 'suggested');
      } else if (/\.(?:sln|slnx|csproj|fsproj|vbproj)$/u.test(name)) {
        if (/proj$/u.test(name) && !ctx.document(source).Project) continue;
        emit(source, '.NET', `${name}: build`, `dotnet build ${q(name)}`, 'suggested');
        if (/proj$/u.test(name)) {
          const doc = ctx.document(source);
          const groups = array(at(doc, 'Project', 'PropertyGroup')).filter(
            (group) => !object(group)['@_Condition'],
          );
          const references = array(at(doc, 'Project', 'ItemGroup'))
            .filter((group) => !object(group)['@_Condition'])
            .flatMap((group) => array(object(group).PackageReference))
            .filter((item) => !object(item)['@_Condition']);
          if (
            groups.some(
              (g) => object(g).IsTestProject === true || string(object(g).IsTestProject) === 'true',
            ) ||
            references.some((item) =>
              /^(?:Microsoft\.NET\.Test\.Sdk|MSTest|xunit|NUnit)(?:$|\.)/u.test(
                string(object(item)['@_Include']),
              ),
            )
          )
            emit(source, '.NET', `${name}: test`, `dotnet test ${q(name)}`, 'suggested');
          const outputType = groups
            .map((g) => string(object(g).OutputType))
            .filter(Boolean)
            .at(-1);
          const web = string(at(doc, 'Project', '@_Sdk'))
            .split(';')
            .map((sdk) => sdk.trim())
            .includes('Microsoft.NET.Sdk.Web');
          if (['Exe', 'WinExe'].includes(outputType ?? '') || (!outputType && web)) {
            const frameworks = groups
              .map((g) => string(object(g).TargetFrameworks))
              .filter(Boolean)
              .at(-1);
            emit(
              source,
              '.NET',
              `${name}: run`,
              `dotnet run --project ${q(name)}${frameworks ? ' --framework <framework>' : ''}`,
              'suggested',
              frameworks ? { needsInput: true, notes: ['parameters'] } : {},
            );
          }
        }
      } else if (name === 'composer.json') {
        const doc = ctx.document(source);
        for (const task of Object.keys(object(doc.scripts)))
          emit(source, 'PHP', task, `composer run-script ${q(task)}`);
        if (at(doc, 'require', 'laravel/framework') && ctx.has(dir, 'artisan'))
          emit(source, 'PHP', 'serve', 'php artisan serve', 'suggested');
        if (
          at(doc, 'require-dev', 'phpunit/phpunit') &&
          (ctx.has(dir, 'phpunit.xml') || ctx.has(dir, 'phpunit.xml.dist'))
        )
          emit(source, 'PHP', 'test', 'vendor/bin/phpunit', 'suggested', {
            notes: ['environment'],
          });
      } else if (name === 'Gemfile') {
        if (/^\s*gem\s+["']rspec(?:-rails)?["']/mu.test(text))
          emit(source, 'Ruby', 'spec', 'bundle exec rspec', 'suggested', {
            notes: ['environment'],
          });
        if (
          /^\s*gem\s+["']rails["']/mu.test(text) &&
          (await existsRead(ctx, posix.join(dir, 'bin/rails')))
        )
          emit(source, 'Ruby', 'server', 'bundle exec rails server', 'suggested', {
            notes: ['environment'],
          });
      } else if (name === 'Rakefile' || name.endsWith('.rake')) {
        const root = parents(dir).find((p) => ctx.has(p, 'Rakefile')) ?? dir;
        const prefix = ctx.has(root, 'Gemfile') ? 'bundle exec rake' : 'rake';
        const blocks: Array<string | null> = [];
        for (const line of text.split('\n')) {
          const namespace = /^\s*namespace\s+(?::([\w]+)|["']([\w]+)["'])\s+do\s*$/u.exec(line);
          if (namespace) {
            blocks.push(namespace[1] ?? namespace[2]!);
            continue;
          }
          if (/^\s*end\s*$/u.test(line)) {
            blocks.pop();
            continue;
          }
          const task = /^\s*task\s+(?::([\w]+)|["']([\w:.-]+)["'])\s*(.*)$/u.exec(line);
          if (task && blocks.every((block) => block !== null)) {
            const id = [
              ...blocks.filter((block): block is string => block !== null),
              task[1] ?? task[2]!,
            ].join(':');
            emit(
              source,
              'Ruby',
              id,
              `${prefix} ${q(id)}`,
              'defined',
              {
                // Ruby loading is dynamic; a nearby Rakefile does not prove it loads this file.
                needsInput: name !== 'Rakefile' || /\[.*?\]/u.test(task[3] ?? ''),
                notes: ['dynamic'],
              },
              root,
            );
          }
          if (
            /\bdo(?:\s*\|[^|]*\|)?\s*$|^\s*(?:def|class|module|if|unless|case|begin)\b/u.test(line)
          )
            blocks.push(null);
        }
        ctx.diagnostic(source, 'unsupported');
      } else if (name === 'pubspec.yaml') {
        const doc = ctx.document(source);
        if (!string(doc.name)) continue;
        const flutter = at(doc, 'dependencies', 'flutter', 'sdk') === 'flutter';
        for (const task of ['analyze', 'test'])
          emit(
            source,
            flutter ? 'Flutter' : 'Dart',
            task,
            `${flutter ? 'flutter' : 'dart'} ${task}`,
            'suggested',
          );
        if (flutter && (await existsRead(ctx, posix.join(dir, 'lib/main.dart'))))
          emit(source, 'Flutter', 'run', 'flutter run', 'suggested');
        for (const task of Object.keys(object(at(doc, 'melos', 'scripts'))))
          emit(source, 'Dart', task, `melos run ${q(task)}`);
      } else if (name === 'melos.yaml') {
        for (const task of Object.keys(object(ctx.document(source).scripts)))
          emit(source, 'Dart', task, `melos run ${q(task)}`);
      } else if (name === 'Package.swift') {
        for (const task of ['build', 'test'])
          emit(source, 'Swift', task, `swift ${task}`, 'suggested');
      } else if (name.endsWith('.xcscheme') && source.includes('/xcshareddata/xcschemes/')) {
        const scheme = name.slice(0, -9);
        const container = source.split('/xcshareddata/')[0]!;
        if (generatedProjects.has(posix.join(container, scheme))) continue;
        const projectDir = posix.dirname(container);
        let workspace: string | undefined;
        if (container.endsWith('.xcodeproj'))
          for (const file of ctx.entries) {
            if (posix.dirname(file) !== projectDir || !file.endsWith('.xcworkspace')) continue;
            const contents = await ctx.read(posix.join(file, 'contents.xcworkspacedata'));
            if (contents?.includes(`group:${posix.basename(container)}`)) {
              workspace = file;
              break;
            }
          }
        const target = workspace ?? container;
        const base = `xcodebuild ${target.endsWith('.xcworkspace') ? '-workspace' : '-project'} ${q(posix.basename(target))} -scheme ${q(scheme)}`;
        const notes: ScriptDiscoveryCandidate['notes'] =
          ctx.platform === 'darwin' ? [] : ['platform'];
        emit(
          source,
          'iOS',
          `${scheme}: build`,
          `${base} build`,
          'suggested',
          { notes, needsInput: ctx.platform !== 'darwin' },
          projectDir,
        );
        const testAction = at(ctx.document(source), 'Scheme', 'TestAction');
        if (
          at(testAction, 'Testables', 'TestableReference') != null ||
          at(testAction, 'TestPlans', 'TestPlanReference') != null
        )
          emit(
            source,
            'iOS',
            `${scheme}: test`,
            `${base} -destination <destination> test`,
            'suggested',
            { notes: [...notes, 'parameters'], needsInput: true },
            projectDir,
          );
      }
    } catch {
      ctx.diagnostic(source, 'unsupported');
    }
  }
  await detectTaskFiles(ctx, emit);
  await detectCmake(ctx, emit);
}

type Emit = (
  source: string,
  ecosystem: string,
  name: string,
  command: string,
  kind?: 'defined' | 'suggested',
  options?: Options,
  cwd?: string,
) => void;
async function existsRead(ctx: DiscoveryContext, path: string) {
  return (await ctx.read(path)) !== undefined;
}

/** Read literal plugin declarations without mistaking version-only declarations for application. */
async function gradlePlugins(ctx: DiscoveryContext, root: string, text: string) {
  const plugins = new Set<string>();
  const catalogPath = posix.join(root, 'gradle/libs.versions.toml');
  if (text.includes('libs.plugins.')) await ctx.read(catalogPath);
  const catalog = object(ctx.document(catalogPath).plugins);
  const blocks = text.replace(/\$\{[^{}]*\}/gu, '__interpolation__');
  for (const block of blocks.matchAll(/^\s*plugins\s*\{([^{}]*)\}/gmu)) {
    // Gradle permits version/apply modifiers on the following line.
    const declarations = block[1]!.replace(/\n\s*(version|apply)\b/gu, ' $1');
    for (const line of declarations.split(/[;\n]/u)) {
      const statement = line.replace(/\/\/.*$/u, '');
      if (/\bapply\b/u.test(statement) && !/\bapply\s*(?:\(\s*)?true\b/u.test(statement)) continue;
      const id = /^\s*id\s*(?:\(\s*["']([^"']+)["']\s*\)|["']([^"']+)["'])/u.exec(statement);
      if (id) {
        plugins.add(id[1] ?? id[2]!);
        continue;
      }
      const alias = /^\s*alias\s*\(\s*libs\.plugins\.([\w.]+)\s*\)/u.exec(statement)?.[1];
      if (alias) {
        for (const [key, value] of Object.entries(catalog))
          if (key.replace(/[-_]/gu, '.') === alias) {
            const id = typeof value === 'string' ? value.split(':')[0] : string(object(value).id);
            if (id) plugins.add(id);
          }
      }
      const builtin = /^\s*`?(java|java-library|application|base)`?\s*$/u.exec(statement)?.[1];
      if (builtin) plugins.add(builtin);
    }
  }
  for (const match of text.matchAll(
    /^\s*apply\s*(?:plugin\s*:\s*["']([^"']+)["']|\(\s*plugin\s*=\s*["']([^"']+)["']\s*\))/gmu,
  ))
    plugins.add(match[1] ?? match[2]!);
  return plugins;
}

async function detectTaskFiles(ctx: DiscoveryContext, emit: Emit) {
  const q = (text: string) => quoteArgument(text, ctx.platform);
  const taskEntrypoint = (directory: string) =>
    TASKFILE_NAMES.find((name) => ctx.has(directory, name));
  const visited = new Set<string>();
  async function parse(
    source: string,
    kind: 'Make' | 'Just' | 'Task',
    root: string,
    namespace = '',
    depth = 0,
  ) {
    const key = `${root}\0${source}\0${namespace}`;
    if (visited.has(key)) return;
    if (depth > 12) {
      ctx.limit(source);
      return;
    }
    visited.add(key);
    const text = await ctx.read(source);
    if (text === undefined) return;
    if (kind === 'Task') {
      const doc = ctx.document(source);
      for (const [name, value] of Object.entries(object(doc.tasks))) {
        const task = object(value);
        if (task.internal) continue;
        const id = `${namespace}${name}`;
        const required = strings(at(task, 'requires', 'vars'));
        emit(
          source,
          kind,
          id,
          `task ${q(id)}${required.map((v) => ` ${v}=<value>`).join('')}`,
          'defined',
          { needsInput: required.length > 0, notes: required.length ? ['parameters'] : [] },
          root,
        );
      }
      for (const [name, value] of Object.entries(object(doc.includes))) {
        // An internal include makes its entire task tree unavailable to CLI callers.
        if (object(value).internal) continue;
        const file = typeof value === 'string' ? value : string(object(value).taskfile);
        if (!file || /[{}$]|:\/\//u.test(file)) {
          ctx.diagnostic(source, 'unsupported');
          continue;
        }
        let path = posix.join(posix.dirname(source), file);
        if (!/\.ya?ml$/u.test(path))
          path = posix.join(path, taskEntrypoint(path) ?? 'Taskfile.yml');
        await parse(
          path,
          'Task',
          root,
          object(value).flatten ? namespace : `${namespace}${name}:`,
          depth + 1,
        );
      }
    } else if (kind === 'Make') {
      for (const line of text.split('\n')) {
        if (/^\t/u.test(line)) continue;
        const target = /^([A-Za-z0-9_./ -]+)\s*:(?![=])/u.exec(line);
        if (target)
          for (const name of target[1]!.trim().split(/\s+/u))
            if (name && !name.startsWith('.') && !name.includes('/'))
              emit(
                source,
                kind,
                name,
                `make ${q(name)}`,
                'defined',
                /^\s*(?:ifeq|ifneq|ifdef|ifndef|define)\b/mu.test(text)
                  ? { needsInput: true, notes: ['dynamic'] }
                  : {},
                root,
              );
        const include = /^-?include\s+([^#]+)$/u.exec(line);
        if (include)
          for (const file of include[1]!.trim().split(/\s+/u)) {
            if (!literal.test(file)) {
              ctx.diagnostic(source, 'unsupported');
              continue;
            }
            await parse(posix.join(root, file), kind, root, '', depth + 1);
          }
      }
      if (/\$\(|^\s*(?:ifeq|ifneq|ifdef|ifndef|define)\b/mu.test(text))
        ctx.diagnostic(source, 'unsupported');
    } else {
      let privateRecipe = false;
      for (const line of text.split('\n')) {
        if (/^\[private\]/u.test(line)) {
          privateRecipe = true;
          continue;
        }
        const recipe = /^(@?)([\w-]+)((?:[^:'"\n]|"(?:\\.|[^"\\])*"|'[^']*')*):(?!=)/u.exec(line);
        if (recipe) {
          const privateValue = privateRecipe || recipe[2]!.startsWith('_');
          privateRecipe = false;
          if (privateValue) continue;
          // Keep quoted defaults together; expressions need evaluation and are not inferred.
          const tokens = (recipe[3] ?? '').match(/(?:[^\s"']|"(?:\\.|[^"\\])*"|'[^']*')+/gu) ?? [];
          if (
            tokens.some(
              (token) =>
                !/^[+*]?\$?[\w-]+(?:=(?:"(?:\\.|[^"\\])*"|'[^']*'|[\w.-]+))?$/u.test(token),
            )
          ) {
            ctx.diagnostic(source, 'unsupported');
            continue;
          }
          const parameters = tokens
            .filter((parameter) => !parameter.includes('=') && !parameter.startsWith('*'))
            .map((parameter) => parameter.replace(/^[+*]?\$?/u, ''));
          const id = `${namespace}${recipe[2]}`;
          emit(
            source,
            kind,
            id,
            `just ${q(id)}${parameters.map((p) => ` <${p.replace(/^\+/u, '')}>`).join('')}`,
            'defined',
            { needsInput: parameters.length > 0, notes: parameters.length ? ['parameters'] : [] },
            root,
          );
        }
        const include = /^import\??\s+["']([^"']+)["']/u.exec(line);
        if (include)
          await parse(
            posix.join(posix.dirname(source), include[1]!),
            kind,
            root,
            namespace,
            depth + 1,
          );
      }
    }
  }
  for (const file of [...ctx.files.keys()]) {
    const name = posix.basename(file);
    const kind = /^(?:GNUmakefile|[Mm]akefile)$/u.test(name)
      ? 'Make'
      : /^(?:\.?justfile|Justfile)$/u.test(name)
        ? 'Just'
        : TASKFILE_NAMES.includes(name)
          ? 'Task'
          : undefined;
    if (kind === 'Make') {
      // Match make's default entrypoint precedence; includes are still parsed recursively.
      const entrypoint = ['GNUmakefile', 'makefile', 'Makefile'].find((entry) =>
        ctx.has(posix.dirname(file), entry),
      );
      if (name !== entrypoint) continue;
    }
    // Bare `task` uses only the highest-priority file; explicit includes remain available.
    if (kind === 'Task' && name !== taskEntrypoint(posix.dirname(file))) continue;
    if (kind)
      try {
        await parse(file, kind, posix.dirname(file));
      } catch {
        ctx.diagnostic(file, 'unsupported');
      }
  }
}

async function detectCmake(ctx: DiscoveryContext, emit: Emit) {
  for (const source of [...ctx.files.keys()].filter(
    (p) => posix.basename(p) === 'CMakeLists.txt' || /CMake(?:User)?Presets\.json$/u.test(p),
  )) {
    const dir = posix.dirname(source);
    if (posix.basename(source) === 'CMakeLists.txt') {
      if (!ctx.has(dir, 'CMakePresets.json') && !ctx.has(dir, 'CMakeUserPresets.json')) {
        emit(source, 'CMake', 'configure', 'cmake -S . -B <build-directory>', 'suggested', {
          needsInput: true,
          notes: ['parameters'],
        });
        emit(source, 'CMake', 'build', 'cmake --build <build-directory>', 'suggested', {
          needsInput: true,
          notes: ['parameters'],
        });
      }
      continue;
    }
    const documents: { file: string; doc: Document }[] = [];
    const seen = new Set<string>();
    async function load(file: string, depth = 0) {
      if (seen.has(file)) return;
      if (depth > 12) {
        ctx.limit(file);
        return;
      }
      seen.add(file);
      if ((await ctx.read(file)) === undefined) return;
      const doc = ctx.document(file);
      documents.push({ file, doc });
      for (const include of strings(doc.include)) {
        if (include.includes('$')) {
          ctx.diagnostic(file, 'unsupported');
          continue;
        }
        await load(posix.join(posix.dirname(file), include), depth + 1);
      }
    }
    await load(source);
    if (source.endsWith('CMakeUserPresets.json')) await load(posix.join(dir, 'CMakePresets.json'));
    for (const [field, prefix] of [
      ['configurePresets', 'cmake --preset'],
      ['buildPresets', 'cmake --build --preset'],
      ['testPresets', 'ctest --preset'],
    ] as const) {
      const presets = new Map<string, { file: string; value: Document }>();
      for (const { file, doc } of documents)
        for (const item of array(doc[field])) {
          const value = object(item);
          const name = string(value.name);
          if (name && !presets.has(name)) presets.set(name, { file, value });
        }
      function inheritedCondition(name: string, ancestors = new Set<string>()): unknown {
        if (ancestors.has(name)) return 'unknown';
        ancestors.add(name);
        const value = presets.get(name)?.value;
        if (!value) return 'unknown';
        if ('condition' in value) return value.condition;
        for (const parent of strings(value.inherits)) {
          const condition = inheritedCondition(parent, new Set(ancestors));
          if (condition !== undefined) return condition;
        }
        return undefined;
      }
      for (const [name, { file, value }] of presets) {
        if (value.hidden) continue;
        const condition = inheritedCondition(name);
        if (condition === false) continue;
        const unknown = condition != null && condition !== true;
        try {
          emit(
            file,
            'CMake',
            name,
            `${prefix} ${quoteArgument(name, ctx.platform)}`,
            'defined',
            { needsInput: unknown, notes: unknown ? ['dynamic'] : [] },
            dir,
          );
        } catch {
          ctx.diagnostic(file, 'unsupported');
        }
      }
    }
  }
}
