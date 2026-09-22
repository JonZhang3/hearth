import { access, lstat, readdir, readFile, realpath } from 'node:fs/promises';
import { constants } from 'node:fs';
import { basename, delimiter, dirname, isAbsolute, join } from 'node:path';

import type {
  AvailableExternalApplication,
  ExternalApplicationCategory,
  ExternalApplicationId,
} from '@hearth/contracts';

interface ExternalApplicationDefinition {
  readonly id: ExternalApplicationId;
  readonly label: string;
  readonly category: ExternalApplicationCategory;
  readonly commands: readonly string[];
  readonly windowsExecutables?: readonly string[];
  readonly macBundleNames?: readonly string[];
  readonly baseArgs?: readonly string[];
}

interface ResolvedExternalApplication {
  readonly definition: ExternalApplicationDefinition;
  readonly commandPath?: string;
  readonly applicationPath?: string;
}

export interface ExternalApplicationHostDependencies {
  readonly platform: NodeJS.Platform;
  readonly environment: NodeJS.ProcessEnv;
  readonly homeDirectory: string;
  readonly macApplicationDirectories?: readonly string[];
  readonly windowsStartMenuDirectories?: readonly string[];
  readonly linuxDataDirectories?: readonly string[];
  runCommand(command: string, args: readonly string[]): Promise<string>;
  readShortcutTarget(shortcutPath: string): Promise<string | undefined>;
  readIconDataUrl(path: string): Promise<string | null>;
  spawnDetached(command: string, args: readonly string[]): Promise<void>;
  openPath(path: string): Promise<string>;
  showItemInFolder(path: string): void;
}

const MAX_DISCOVERED_PATHS = 5_000;
const MAX_DIRECTORY_DEPTH = 4;

export const EXTERNAL_APPLICATION_DEFINITIONS = [
  definition('cursor', 'Cursor', 'editor', ['cursor'], ['Cursor.app'], ['Cursor.exe']),
  definition('trae', 'Trae', 'editor', ['trae'], ['Trae.app'], ['Trae.exe']),
  definition('kiro', 'Kiro', 'editor', ['kiro'], ['Kiro.app'], ['Kiro.exe'], ['ide']),
  definition('vscode', 'VS Code', 'editor', ['code'], ['Visual Studio Code.app'], ['Code.exe']),
  definition(
    'vscode-insiders',
    'VS Code Insiders',
    'editor',
    ['code-insiders'],
    ['Visual Studio Code - Insiders.app'],
    ['Code - Insiders.exe'],
  ),
  definition('vscodium', 'VSCodium', 'editor', ['codium'], ['VSCodium.app'], ['VSCodium.exe']),
  definition('zed', 'Zed', 'editor', ['zed', 'zeditor'], ['Zed.app'], ['zed.exe']),
  definition(
    'android-studio',
    'Android Studio',
    'ide',
    ['studio'],
    ['Android Studio.app', 'Android Studio Preview.app'],
    ['studio64.exe', 'studio.exe'],
  ),
  definition('xcode', 'Xcode', 'ide', ['xed'], ['Xcode.app', 'Xcode-beta.app']),
  definition('warp', 'Warp', 'terminal', [], ['Warp.app']),
  definition('terminal', 'Terminal', 'terminal', [], ['Terminal.app']),
  definition('antigravity', 'Antigravity', 'editor', ['agy'], ['Antigravity.app'], ['agy.exe']),
  definition(
    'idea',
    'IntelliJ IDEA',
    'ide',
    ['idea'],
    ['IntelliJ IDEA.app', 'IntelliJ IDEA CE.app'],
    ['idea64.exe', 'idea.exe'],
  ),
  definition('aqua', 'Aqua', 'ide', ['aqua'], ['Aqua.app'], ['aqua64.exe', 'aqua.exe']),
  definition('clion', 'CLion', 'ide', ['clion'], ['CLion.app'], ['clion64.exe', 'clion.exe']),
  definition(
    'datagrip',
    'DataGrip',
    'ide',
    ['datagrip'],
    ['DataGrip.app'],
    ['datagrip64.exe', 'datagrip.exe'],
  ),
  definition(
    'dataspell',
    'DataSpell',
    'ide',
    ['dataspell'],
    ['DataSpell.app'],
    ['dataspell64.exe', 'dataspell.exe'],
  ),
  definition('goland', 'GoLand', 'ide', ['goland'], ['GoLand.app'], ['goland64.exe', 'goland.exe']),
  definition(
    'phpstorm',
    'PhpStorm',
    'ide',
    ['phpstorm'],
    ['PhpStorm.app'],
    ['phpstorm64.exe', 'phpstorm.exe'],
  ),
  definition(
    'pycharm',
    'PyCharm',
    'ide',
    ['pycharm'],
    ['PyCharm.app', 'PyCharm CE.app'],
    ['pycharm64.exe', 'pycharm.exe'],
  ),
  definition('rider', 'Rider', 'ide', ['rider'], ['Rider.app'], ['rider64.exe', 'rider.exe']),
  definition(
    'rubymine',
    'RubyMine',
    'ide',
    ['rubymine'],
    ['RubyMine.app'],
    ['rubymine64.exe', 'rubymine.exe'],
  ),
  definition(
    'rustrover',
    'RustRover',
    'ide',
    ['rustrover'],
    ['RustRover.app'],
    ['rustrover64.exe', 'rustrover.exe'],
  ),
  definition(
    'webstorm',
    'WebStorm',
    'ide',
    ['webstorm'],
    ['WebStorm.app'],
    ['webstorm64.exe', 'webstorm.exe'],
  ),
  definition('file-manager', 'File Manager', 'file-manager', [], ['Finder.app'], ['explorer.exe']),
] as const satisfies readonly ExternalApplicationDefinition[];

function definition(
  id: ExternalApplicationId,
  label: string,
  category: ExternalApplicationCategory,
  commands: readonly string[],
  macBundleNames?: readonly string[],
  windowsExecutables?: readonly string[],
  baseArgs?: readonly string[],
): ExternalApplicationDefinition {
  return { id, label, category, commands, macBundleNames, windowsExecutables, baseArgs };
}

/** Reports a stable failure when a saved application is no longer launchable. */
export class ExternalApplicationUnavailableError extends Error {
  readonly code = 'EXTERNAL_APPLICATION_UNAVAILABLE';

  constructor(readonly applicationId: ExternalApplicationId) {
    super(`${applicationId} is not available.`);
    this.name = 'ExternalApplicationUnavailableError';
  }
}

/** Owns installed-application discovery and launching behind one narrow interface. */
export class ExternalApplicationHost {
  constructor(private readonly dependencies: ExternalApplicationHostDependencies) {}

  /** Detects the allowlisted applications installed on the current desktop. */
  async listAvailable(): Promise<AvailableExternalApplication[]> {
    const resolved = await this.resolveAvailable();
    return Promise.all(
      resolved.map(async ({ definition: item, commandPath, applicationPath }) => ({
        id: item.id,
        label:
          item.id === 'file-manager' ? fileManagerLabel(this.dependencies.platform) : item.label,
        category: item.category,
        iconDataUrl: await this.dependencies
          .readIconDataUrl(applicationPath ?? commandPath ?? '')
          .catch(() => null),
      })),
    );
  }

  /** Opens one validated file or directory with an allowlisted installed application. */
  async open(
    applicationId: ExternalApplicationId,
    target: { readonly absolutePath: string; readonly kind: 'file' | 'directory' | 'symlink' },
  ): Promise<void> {
    const application = (await this.resolveAvailable()).find(
      ({ definition: item }) => item.id === applicationId,
    );
    if (!application) throw new ExternalApplicationUnavailableError(applicationId);

    const launchTarget =
      application.definition.category === 'terminal' && target.kind === 'file'
        ? dirname(target.absolutePath)
        : target.absolutePath;

    if (application.definition.id === 'file-manager') {
      if (target.kind === 'file') {
        this.dependencies.showItemInFolder(target.absolutePath);
        return;
      }
      const error = await this.dependencies.openPath(launchTarget);
      if (error) throw new Error(error);
      return;
    }

    const executablePath =
      application.commandPath ??
      (this.dependencies.platform === 'darwin' ? undefined : application.applicationPath);
    if (executablePath) {
      await this.dependencies.spawnDetached(executablePath, [
        ...(application.definition.baseArgs ?? []),
        launchTarget,
      ]);
      return;
    }

    if (this.dependencies.platform === 'darwin' && application.applicationPath) {
      await this.dependencies.spawnDetached('/usr/bin/open', [
        '-a',
        application.applicationPath,
        launchTarget,
      ]);
      return;
    }

    throw new ExternalApplicationUnavailableError(applicationId);
  }

  private async resolveAvailable(): Promise<ResolvedExternalApplication[]> {
    const [macApplications, windowsApplications, linuxApplications] = await Promise.all([
      this.dependencies.platform === 'darwin'
        ? discoverMacApplications(this.dependencies)
        : Promise.resolve(new Map<string, string>()),
      this.dependencies.platform === 'win32'
        ? discoverWindowsApplications(this.dependencies)
        : Promise.resolve(new Map<string, string>()),
      this.dependencies.platform === 'linux'
        ? discoverLinuxApplications(this.dependencies)
        : Promise.resolve(new Map<string, string>()),
    ]);

    const resolved = await Promise.all(
      EXTERNAL_APPLICATION_DEFINITIONS.map(async (item) => {
        if (item.id === 'file-manager') return resolveFileManager(item, this.dependencies);
        const commandPath = await resolveFirstCommand(item.commands, this.dependencies);
        const applicationPath =
          this.dependencies.platform === 'darwin'
            ? firstMappedPath(item.macBundleNames, macApplications)
            : this.dependencies.platform === 'win32'
              ? firstMappedPath(item.windowsExecutables, windowsApplications)
              : firstMappedPath(item.commands, linuxApplications);
        // A CLI alone does not prove that a desktop application is installed.
        return applicationPath ? { definition: item, commandPath, applicationPath } : undefined;
      }),
    );

    return resolved.filter((item): item is ResolvedExternalApplication => item !== undefined);
  }
}

function fileManagerLabel(platform: NodeJS.Platform): string {
  if (platform === 'darwin') return 'Finder';
  if (platform === 'win32') return 'Explorer';
  return 'Files';
}

async function resolveFileManager(
  item: ExternalApplicationDefinition,
  dependencies: ExternalApplicationHostDependencies,
): Promise<ResolvedExternalApplication | undefined> {
  if (dependencies.platform === 'darwin') {
    const finder = '/System/Library/CoreServices/Finder.app';
    return (await pathExists(finder, dependencies.platform))
      ? { definition: item, applicationPath: finder }
      : undefined;
  }
  if (dependencies.platform === 'win32') {
    const explorer = join(
      dependencies.environment.SystemRoot ?? dependencies.environment.WINDIR ?? 'C:\\Windows',
      'explorer.exe',
    );
    return (await pathExists(explorer, dependencies.platform))
      ? { definition: item, commandPath: explorer }
      : undefined;
  }
  const commandPath = await resolveFirstCommand(['xdg-open'], dependencies);
  return commandPath ? { definition: item, commandPath } : undefined;
}

async function resolveFirstCommand(
  commands: readonly string[],
  dependencies: ExternalApplicationHostDependencies,
): Promise<string | undefined> {
  for (const command of commands) {
    const resolved = await resolveCommand(command, dependencies);
    if (resolved) return resolved;
  }
  return undefined;
}

async function resolveCommand(
  command: string,
  dependencies: ExternalApplicationHostDependencies,
): Promise<string | undefined> {
  if (command.includes('/') || command.includes('\\')) {
    return (await pathExists(command, dependencies.platform, true))
      ? await safeRealpath(command)
      : undefined;
  }
  const pathValue =
    dependencies.environment.PATH ??
    dependencies.environment.Path ??
    dependencies.environment.path ??
    '';
  const extensions =
    dependencies.platform === 'win32'
      ? (dependencies.environment.PATHEXT ?? '.COM;.EXE;.BAT;.CMD').split(';').filter(Boolean)
      : [''];
  const hasExtension = dependencies.platform === 'win32' && /\.[^\\/.]+$/.test(command);
  for (const directory of pathValue
    .split(delimiter)
    .map((value) => value.trim().replace(/^"|"$/g, ''))
    .filter(Boolean)) {
    for (const extension of hasExtension ? [''] : extensions) {
      const candidate = join(directory, `${command}${extension}`);
      if (await pathExists(candidate, dependencies.platform, true))
        return await safeRealpath(candidate);
    }
  }
  return undefined;
}

async function discoverMacApplications(
  dependencies: ExternalApplicationHostDependencies,
): Promise<Map<string, string>> {
  const names = new Set(
    EXTERNAL_APPLICATION_DEFINITIONS.flatMap((item) => item.macBundleNames ?? []).map(
      normalizeName,
    ),
  );
  const candidates = dependencies.macApplicationDirectories ?? [
    join(dependencies.homeDirectory, 'Applications'),
    '/Applications',
    '/System/Applications',
    '/System/Applications/Utilities',
    '/System/Library/CoreServices',
  ];
  const discovered = new Map<string, string>();

  await Promise.all(
    candidates.flatMap((directory) =>
      [...names].map(async (name) => {
        const originalName = EXTERNAL_APPLICATION_DEFINITIONS.flatMap(
          (item) => item.macBundleNames ?? [],
        ).find((candidate) => normalizeName(candidate) === name);
        if (!originalName) return;
        const candidate = join(directory, originalName);
        if (await pathExists(candidate, dependencies.platform))
          discovered.set(name, await safeRealpath(candidate));
      }),
    ),
  );

  const query = [...names]
    .map((name) => `kMDItemFSName == '${escapeSpotlightLiteral(name)}'cd`)
    .join(' || ');
  const output = await dependencies.runCommand('/usr/bin/mdfind', [query]).catch(() => '');
  for (const candidate of output.split(/\r?\n/).filter(Boolean).slice(0, MAX_DISCOVERED_PATHS)) {
    const name = normalizeName(basename(candidate));
    if (
      !names.has(name) ||
      discovered.has(name) ||
      !(await pathExists(candidate, dependencies.platform))
    )
      continue;
    discovered.set(name, await safeRealpath(candidate));
  }
  return discovered;
}

async function discoverWindowsApplications(
  dependencies: ExternalApplicationHostDependencies,
): Promise<Map<string, string>> {
  const executableNames = new Set(
    EXTERNAL_APPLICATION_DEFINITIONS.flatMap((item) => item.windowsExecutables ?? []).map(
      normalizeName,
    ),
  );
  const discovered = new Map<string, string>();
  const registryRoots = [
    'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\App Paths',
    'HKLM\\Software\\Microsoft\\Windows\\CurrentVersion\\App Paths',
    'HKLM\\Software\\WOW6432Node\\Microsoft\\Windows\\CurrentVersion\\App Paths',
  ];

  await Promise.all(
    [...executableNames].flatMap((executable) =>
      registryRoots.map(async (root) => {
        const output = await dependencies
          .runCommand('reg.exe', ['query', `${root}\\${executable}`, '/ve'])
          .catch(() => '');
        const candidate = parseRegistryDefaultPath(output, dependencies.environment);
        if (
          candidate &&
          !discovered.has(executable) &&
          (await pathExists(candidate, dependencies.platform, true))
        ) {
          discovered.set(executable, await safeRealpath(candidate));
        }
      }),
    ),
  );

  const startMenuRoots =
    dependencies.windowsStartMenuDirectories ??
    [
      dependencies.environment.APPDATA &&
        join(dependencies.environment.APPDATA, 'Microsoft', 'Windows', 'Start Menu', 'Programs'),
      dependencies.environment.ProgramData &&
        join(
          dependencies.environment.ProgramData,
          'Microsoft',
          'Windows',
          'Start Menu',
          'Programs',
        ),
    ].filter((value): value is string => Boolean(value));
  const shortcuts = (await Promise.all(startMenuRoots.map((root) => collectFiles(root, '.lnk'))))
    .flat()
    .slice(0, MAX_DISCOVERED_PATHS);
  await Promise.all(
    shortcuts.map(async (shortcut) => {
      const candidate = await dependencies.readShortcutTarget(shortcut).catch(() => undefined);
      if (!candidate) return;
      const name = normalizeName(basename(candidate));
      if (
        !executableNames.has(name) ||
        discovered.has(name) ||
        !(await pathExists(candidate, dependencies.platform, true))
      )
        return;
      discovered.set(name, await safeRealpath(candidate));
    }),
  );
  return discovered;
}

async function discoverLinuxApplications(
  dependencies: ExternalApplicationHostDependencies,
): Promise<Map<string, string>> {
  const commands = new Set(
    EXTERNAL_APPLICATION_DEFINITIONS.flatMap((item) => item.commands).map(normalizeName),
  );
  const dataDirectories = dependencies.linuxDataDirectories ?? [
    dependencies.environment.XDG_DATA_HOME ?? join(dependencies.homeDirectory, '.local', 'share'),
    ...(dependencies.environment.XDG_DATA_DIRS ?? '/usr/local/share:/usr/share')
      .split(':')
      .filter(Boolean),
  ];
  const desktopFiles = (
    await Promise.all(
      dataDirectories.map((directory) => collectFiles(join(directory, 'applications'), '.desktop')),
    )
  )
    .flat()
    .slice(0, MAX_DISCOVERED_PATHS);
  const discovered = new Map<string, string>();

  await Promise.all(
    desktopFiles.map(async (desktopFile) => {
      const contents = await readFile(desktopFile, 'utf8').catch(() => '');
      const entry = parseDesktopEntry(contents);
      if (!entry || entry.hidden) return;
      const executable = entry.tryExec ?? entry.exec;
      if (!executable) return;
      const name = normalizeName(basename(executable));
      if (!commands.has(name) || discovered.has(name)) return;
      const candidate = isAbsolute(executable)
        ? executable
        : await resolveCommand(executable, dependencies);
      if (candidate && (await pathExists(candidate, dependencies.platform, true)))
        discovered.set(name, await safeRealpath(candidate));
    }),
  );
  return discovered;
}

export function parseRegistryDefaultPath(
  output: string,
  environment: NodeJS.ProcessEnv,
): string | undefined {
  const match = output.match(/REG_(?:EXPAND_)?SZ\s+([^\r\n]+)/i);
  if (!match?.[1]) return undefined;
  const unquoted = match[1].trim().replace(/^"|"$/g, '');
  return unquoted.replace(
    /%([^%]+)%/g,
    (_value, name: string) => environment[name] ?? environment[name.toUpperCase()] ?? `%${name}%`,
  );
}

export function parseDesktopEntry(
  contents: string,
): { readonly exec?: string; readonly tryExec?: string; readonly hidden: boolean } | undefined {
  let inDesktopEntry = false;
  const values = new Map<string, string>();
  for (const rawLine of contents.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (line.startsWith('[') && line.endsWith(']')) {
      inDesktopEntry = line === '[Desktop Entry]';
      continue;
    }
    if (!inDesktopEntry || !line || line.startsWith('#')) continue;
    const separator = line.indexOf('=');
    if (separator > 0) values.set(line.slice(0, separator), line.slice(separator + 1));
  }
  if (values.get('Type') !== 'Application') return undefined;
  return {
    exec: firstDesktopCommand(values.get('Exec')),
    tryExec: firstDesktopCommand(values.get('TryExec')),
    hidden: values.get('Hidden')?.toLowerCase() === 'true',
  };
}

function firstDesktopCommand(value: string | undefined): string | undefined {
  if (!value) return undefined;
  const match = value.match(/^\s*(?:"((?:\\.|[^"])*)"|'([^']*)'|(\S+))/);
  const command = match?.[1] ?? match?.[2] ?? match?.[3];
  return command?.replace(/\\([\\"`$])/g, '$1');
}

async function collectFiles(root: string, extension: string, depth = 0): Promise<string[]> {
  if (depth > MAX_DIRECTORY_DEPTH) return [];
  const entries = await readdir(root, { withFileTypes: true }).catch(() => []);
  const results: string[] = [];
  for (const entry of entries) {
    if (results.length >= MAX_DISCOVERED_PATHS) break;
    const path = join(root, entry.name);
    if (entry.isDirectory()) results.push(...(await collectFiles(path, extension, depth + 1)));
    else if (entry.isFile() && entry.name.toLowerCase().endsWith(extension)) results.push(path);
  }
  return results.slice(0, MAX_DISCOVERED_PATHS);
}

async function pathExists(
  path: string,
  platform: NodeJS.Platform,
  executable = false,
): Promise<boolean> {
  if (!path) return false;
  try {
    const metadata = await lstat(path);
    if (executable ? !metadata.isFile() : !metadata.isFile() && !metadata.isDirectory())
      return false;
    if (executable && platform !== 'win32') await access(path, constants.X_OK);
    return true;
  } catch {
    return false;
  }
}

async function safeRealpath(path: string): Promise<string> {
  return realpath(path).catch(() => path);
}

function firstMappedPath(
  names: readonly string[] | undefined,
  paths: ReadonlyMap<string, string>,
): string | undefined {
  for (const name of names ?? []) {
    const path = paths.get(normalizeName(name));
    if (path) return path;
  }
  return undefined;
}

function normalizeName(value: string): string {
  return value.trim().toLowerCase();
}

function escapeSpotlightLiteral(value: string): string {
  return value.replaceAll('\\', '\\\\').replaceAll("'", "\\'");
}
