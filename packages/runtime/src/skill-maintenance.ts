import { createHash } from 'node:crypto';
import { existsSync, lstatSync, readFileSync, realpathSync, statSync, readdirSync } from 'node:fs';
import { homedir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import type {
  DiscoveredProviderSkill,
  ProviderSkillInventory,
  ProviderSkillUpdate,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';

export interface SkillCliResult {
  code: number;
  stdout: string;
  stderr: string;
}
export type SkillCliRunner = (args: string[]) => Promise<SkillCliResult>;
interface LockEntry {
  source: string;
  sourceType: string;
  sourceUrl?: string;
  skillPath?: string;
  skillFolderHash?: string;
  ref?: string;
  installedAt?: string;
  updatedAt?: string;
}
interface SkillBinding {
  name: string;
  lockName: string;
  entry: LockEntry;
  fingerprint: string;
  path: string;
  tracked: boolean;
}
interface CachedUpdate {
  fingerprint: string;
  value: ProviderSkillUpdate;
  expires: number;
}
const CACHE_MS = 15 * 60_000;
const MAX_LOCK_BYTES = 2 * 1024 * 1024;
const GITHUB_REPOSITORY = /^[a-zA-Z0-9][a-zA-Z0-9-]*\/(?!\.{1,2}$)[a-zA-Z0-9_.-]+$/;

/** Matches skills@1.7.2 install-directory normalization; lock keys retain the original name. */
function installName(name: string): string {
  return (
    name
      .toLowerCase()
      .replace(/[^a-z0-9._]+/g, '-')
      .replace(/^[.\-]+|[.\-]+$/g, '')
      .substring(0, 255) || 'unnamed-skill'
  );
}

/** The official CLI parses leading dashes as options and '*' as a multi-Skill selector. */
function safeSkillSelector(name: string): boolean {
  return (
    Boolean(name.trim()) &&
    !name.trimStart().startsWith('-') &&
    !name.includes('*') &&
    !/[\x00-\x1f\x7f]/.test(name)
  );
}

function date(value: unknown): string | undefined {
  return typeof value === 'string' && Number.isFinite(Date.parse(value))
    ? new Date(value).toISOString()
    : undefined;
}
function canonical(path: string): string | undefined {
  try {
    return realpathSync(path);
  } catch {
    return undefined;
  }
}
function validPath(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    value.endsWith('SKILL.md') &&
    !value.startsWith('/') &&
    !/[\\#?\x00-\x1f]/.test(value) &&
    value.split('/').every((part) => part && part !== '..' && part !== '.')
  );
}

/** Independent copies are attributable only when every file still matches the canonical installation. */
function directorySignature(directory: string): string | undefined {
  try {
    const hash = createHash('sha256');
    let count = 0;
    let bytes = 0;
    const visit = (path: string, relative: string, depth: number): void => {
      if (depth > 20) throw new Error('Skill tree is too deep.');
      for (const name of readdirSync(path).sort()) {
        const child = join(path, name);
        const stats = lstatSync(child);
        if (++count > 1000 || stats.isSymbolicLink()) throw new Error('Unsupported Skill tree.');
        const key = `${relative}/${name}`;
        hash.update(JSON.stringify([key, stats.isDirectory() ? 'directory' : stats.mode & 0o111]));
        if (stats.isDirectory()) visit(child, key, depth + 1);
        else if (stats.isFile()) {
          bytes += stats.size;
          if (bytes > 25 * 1024 * 1024) throw new Error('Skill tree is too large.');
          hash.update(readFileSync(child));
        } else throw new Error('Unsupported Skill file.');
      }
    };
    visit(directory, '', 0);
    return hash.digest('hex');
  } catch {
    return undefined;
  }
}

/** Diagnostics may contain authenticated URLs or explicit environment tokens. */
export function redactCliDiagnostic(text: string): string {
  let redacted = text.replace(/\x1b\[[0-9;]*m/g, '').replace(/https?:\/\/[^\s]+/g, (value) => {
    try {
      const url = new URL(value);
      url.username = '';
      url.password = '';
      url.search = '';
      url.hash = '';
      return url.href;
    } catch {
      return '[URL]';
    }
  });
  for (const token of [process.env.GITHUB_TOKEN, process.env.GH_TOKEN])
    if (token) redacted = redacted.split(token).join('[redacted]');
  return redacted.slice(-10240);
}

/** Reads official provenance without migrating or repairing the CLI's lock file. */
export function readSkillLock(
  home: string,
  stateHome = process.env.XDG_STATE_HOME,
): Record<string, LockEntry> {
  const path = stateHome
    ? join(stateHome, 'skills', '.skill-lock.json')
    : join(home, '.agents', '.skill-lock.json');
  try {
    if (statSync(path).size > MAX_LOCK_BYTES) return {};
    const data = JSON.parse(readFileSync(path, 'utf8'));
    if (
      typeof data.version !== 'number' ||
      data.version < 3 ||
      !data.skills ||
      typeof data.skills !== 'object' ||
      Array.isArray(data.skills)
    )
      return {};
    return Object.fromEntries(
      Object.entries(data.skills).filter(([name, entry]) => {
        const candidate = entry as LockEntry | null;
        return (
          name !== '.' &&
          name !== '..' &&
          !name.includes('/') &&
          !name.includes('\\') &&
          candidate &&
          typeof candidate.source === 'string' &&
          typeof candidate.sourceType === 'string'
        );
      }),
    ) as Record<string, LockEntry>;
  } catch {
    return {};
  }
}

/** Mirrors skills@1.7.2 buildUpdateInstallSource for GitHub path-targeted updates. */
export function githubUpdateSource(entry: LockEntry): string {
  if (!GITHUB_REPOSITORY.test(entry.source) || !validPath(entry.skillPath))
    throw new Error('Invalid Skill source.');
  const folder = entry.skillPath.slice(0, -'SKILL.md'.length).replace(/\/$/, '');
  return `${entry.source}${folder ? `/${folder}` : ''}${entry.ref ? `#${entry.ref}` : ''}`;
}

/** Runtime owns provenance and task state; the injected runner is Main-owned and isolated. */
export class SkillMaintenance {
  private readonly bindings = new Map<string, SkillBinding>();
  private readonly results = new Map<string, CachedUpdate>();
  private readonly updating = new Set<string>();
  private checking?: Promise<void>;
  private tail: Promise<unknown> = Promise.resolve();
  private runner?: SkillCliRunner;
  private closed = false;

  constructor(
    private readonly resolvePath: (id: string) => Promise<string>,
    private readonly changed: () => void,
    private readonly home = homedir(),
    private readonly fetcher: typeof fetch = globalThis.fetch,
    private readonly now = Date.now,
    private readonly stateHome = process.env.XDG_STATE_HOME,
    private readonly configHome = process.env.XDG_CONFIG_HOME || join(home, '.config'),
  ) {}

  setRunner(runner: SkillCliRunner): void {
    this.runner = runner;
  }
  close(): void {
    this.closed = true;
  }

  async decorate(inventory: ProviderSkillInventory): Promise<ProviderSkillInventory> {
    const lock = readSkillLock(this.home, this.stateHome);
    const bindings = new Map<string, SkillBinding>();
    for (const skill of inventory.skills) {
      if (skill.scope === 'builtin') {
        delete skill.update;
        this.results.delete(skill.id);
        continue;
      }
      if (!skill.revealable || skill.scope === 'plugin' || skill.scope === 'managed') {
        skill.update = { status: 'unsupported', reason: 'providerManaged' };
        continue;
      }
      const path = await this.resolvePath(skill.id).catch(() => undefined);
      if (!path) continue;
      // Resolve the official lock key by its install directory, without guessing from frontmatter.
      const name = basename(dirname(path));
      const matches = Object.entries(lock).filter(([key]) => installName(key) === name);
      const [lockName, entry] = matches.length === 1 ? matches[0]! : [];

      const roots = [
        join(this.home, '.agents', 'skills'),
        ...this.agentRoots().map(({ root }) => root),
      ];
      if (
        !lockName ||
        !entry ||
        !roots.some((root) => canonical(join(root, name, 'SKILL.md')) === path)
      ) {
        skill.update = { status: 'unsupported', reason: 'unknownSource' };
        continue;
      }
      const fingerprint = JSON.stringify(entry);
      const anchor = join(this.home, '.agents', 'skills', name);
      const anchorPath = canonical(join(anchor, 'SKILL.md'));
      const signature = anchorPath === path ? undefined : directorySignature(anchor);
      const tracked =
        anchorPath === path ||
        (signature !== undefined && signature === directorySignature(dirname(path)));
      const binding = { name, lockName, entry, fingerprint, path, tracked };
      bindings.set(skill.id, binding);
      const github = entry.sourceType === 'github' && GITHUB_REPOSITORY.test(entry.source);
      skill.sourceName = github ? entry.source : entry.sourceType;
      skill.source = {
        repository: github ? entry.source : entry.sourceType,
        ...(github ? { url: `https://github.com/${entry.source}` } : {}),
        ...(date(entry.installedAt) ? { installedAt: date(entry.installedAt) } : {}),
        ...(date(entry.updatedAt) ? { updatedAt: date(entry.updatedAt) } : {}),
      };
      const cached = this.results.get(skill.id);
      if (cached && cached.fingerprint !== fingerprint && !this.updating.has(skill.id))
        this.results.delete(skill.id);
      skill.update = this.updating.has(skill.id)
        ? { status: 'updating' }
        : (this.results.get(skill.id)?.value ?? { status: 'idle' });
      const unsupported = !safeSkillSelector(lockName)
        ? 'unsupportedName'
        : !github
          ? 'unsupportedSource'
          : !validPath(entry.skillPath) || !/^[0-9a-f]{40}$/i.test(entry.skillFolderHash ?? '')
            ? 'missingVersion'
            : !binding.tracked || !this.installationLayout(binding)
              ? 'independentCopy'
              : undefined;
      if (unsupported && !this.updating.has(skill.id))
        skill.update = { status: 'unsupported', reason: unsupported };
    }
    this.bindings.clear();
    for (const [id, binding] of bindings) this.bindings.set(id, binding);
    return inventory;
  }

  /** Mirrors the official CLI's current global destinations, retaining legacy aliases safely. */
  private agentRoots(): Array<{ agent: string; root: string; supportsCopy: boolean }> {
    const defaultConfig = join(this.home, '.config');
    return [
      { agent: 'codex', root: join(this.home, '.codex', 'skills'), supportsCopy: false },
      { agent: 'claude-code', root: join(this.home, '.claude', 'skills'), supportsCopy: true },
      { agent: 'opencode', root: join(this.configHome, 'opencode', 'skills'), supportsCopy: true },
      ...(this.configHome !== defaultConfig
        ? [
            {
              agent: 'opencode',
              root: join(defaultConfig, 'opencode', 'skills'),
              supportsCopy: false,
            },
          ]
        : []),
      { agent: 'pi', root: join(this.home, '.pi', 'agent', 'skills'), supportsCopy: false },
    ];
  }

  private installationLayout(
    binding: SkillBinding,
  ): { agents: string[]; copy: boolean } | undefined {
    try {
      const anchor = join(this.home, '.agents', 'skills', binding.name);
      if (!existsSync(anchor) || lstatSync(anchor).isSymbolicLink()) return undefined;
      const anchorPath = canonical(join(anchor, 'SKILL.md'));
      const agents = ['codex'];
      let hasCopy = false;
      let hasLink = false;
      let signature: string | undefined;
      for (const { agent, root, supportsCopy } of this.agentRoots()) {
        const target = join(root, binding.name);
        if (!existsSync(target)) continue;
        if (lstatSync(target).isSymbolicLink()) {
          if (canonical(join(target, 'SKILL.md')) !== anchorPath) return undefined;
          hasLink = true;
        } else {
          // The current CLI cannot recreate independent copies in legacy destinations.
          if (!supportsCopy) return undefined;
          signature ??= directorySignature(anchor);
          if (!signature || directorySignature(target) !== signature) return undefined;
          hasCopy = true;
        }
        if (supportsCopy && !agents.includes(agent)) agents.push(agent);
      }
      // The official CLI has one installation mode per invocation, so mixed layouts are not restorable.
      return hasCopy && hasLink ? undefined : { agents, copy: hasCopy };
    } catch {
      return undefined;
    }
  }

  async check(skills: DiscoveredProviderSkill[], force: boolean): Promise<void> {
    if (this.checking) {
      await this.checking;
      // Share completed checks, but still check a Skill invalidated by an overlapping installation.
      return this.check(skills, false);
    }
    this.checking = this.performCheck(skills, force).finally(() => {
      this.checking = undefined;
    });
    return this.checking;
  }

  private save(id: string, binding: SkillBinding, value: ProviderSkillUpdate): void {
    if (
      this.closed ||
      this.bindings.get(id)?.fingerprint !== binding.fingerprint ||
      this.updating.has(id)
    )
      return;
    this.results.set(id, {
      fingerprint: binding.fingerprint,
      value,
      expires: this.now() + CACHE_MS,
    });
  }

  private async performCheck(skills: DiscoveredProviderSkill[], force: boolean): Promise<void> {
    const groups = new Map<string, Array<[string, SkillBinding]>>();
    for (const skill of skills) {
      const binding = this.bindings.get(skill.id);
      if (
        skill.scope === 'builtin' ||
        !binding ||
        skill.update?.status === 'unsupported' ||
        this.updating.has(skill.id)
      )
        continue;
      const cached = this.results.get(skill.id);
      if (!force && cached && cached.expires > this.now()) continue;
      const key = `${binding.entry.source}\0${binding.entry.ref ?? ''}`;
      groups.set(key, [...(groups.get(key) ?? []), [skill.id, binding]]);
      this.save(skill.id, binding, { status: 'checking' });
    }
    if (!groups.size) return;
    this.changed();
    const queue = [...groups.values()];
    await Promise.all(
      Array.from({ length: Math.min(3, queue.length) }, async () => {
        for (let group = queue.shift(); group && !this.closed; group = queue.shift()) {
          const entry = group[0]![1].entry;
          try {
            const tree = await this.fetchTree(entry.source, entry.ref);
            for (const [id, binding] of group) {
              const skillPath = binding.entry.skillPath!;
              const exists = tree.tree.some(
                (item) => item.type === 'blob' && item.path === skillPath,
              );
              const folder = skillPath.replace(/\/?SKILL.md$/, '');
              const hash = folder
                ? tree.tree.find((item) => item.type === 'tree' && item.path === folder)?.sha
                : tree.sha;
              this.save(id, binding, {
                status:
                  !exists || !hash
                    ? 'error'
                    : hash.toLowerCase() === binding.entry.skillFolderHash?.toLowerCase()
                      ? 'current'
                      : 'available',
                ...(!exists || !hash ? { reason: 'remotePathMissing' } : {}),
                checkedAt: new Date(this.now()).toISOString(),
              });
            }
          } catch (error) {
            const reason =
              error instanceof Error &&
              [
                'rateLimitedOrDenied',
                'repositoryUnavailable',
                'network',
                'incompleteResponse',
              ].includes(error.message)
                ? error.message
                : 'network';
            for (const [id, binding] of group)
              this.save(id, binding, {
                status: 'error',
                reason,
                checkedAt: new Date(this.now()).toISOString(),
              });
          }
          if (!this.closed) this.changed();
        }
      }),
    );
  }

  private async fetchTree(
    repository: string,
    ref?: string,
  ): Promise<{ sha: string; tree: Array<{ path: string; type: string; sha: string }> }> {
    // Official default-ref order. Checks stay read-only and never clone into the user's skills.
    for (const branch of ref ? [ref] : ['HEAD', 'main', 'master']) {
      const url = `https://api.github.com/repos/${repository}/git/trees/${encodeURIComponent(branch)}?recursive=1`;
      const token = process.env.GITHUB_TOKEN ?? process.env.GH_TOKEN;
      const response = await this.fetcher(url, {
        headers: {
          Accept: 'application/vnd.github+json',
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
        },
        signal: AbortSignal.timeout(20_000),
      });
      if (response.status === 404 && !ref && branch !== 'master') continue;
      if (!response.ok)
        throw new Error(
          response.status === 403 || response.status === 429
            ? 'rateLimitedOrDenied'
            : response.status === 404
              ? 'repositoryUnavailable'
              : 'network',
        );
      const reader = response.body?.getReader();
      if (!reader) throw new Error('incompleteResponse');
      const chunks: Uint8Array[] = [];
      let bytes = 0;
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        bytes += value.length;
        if (bytes > 16 * 1024 * 1024) {
          await reader.cancel();
          throw new Error('incompleteResponse');
        }
        chunks.push(value);
      }
      const tree = JSON.parse(Buffer.concat(chunks).toString('utf8')) as {
        sha: string;
        truncated?: boolean;
        tree: Array<{ path: string; type: string; sha: string }>;
      };
      if (
        !tree ||
        tree.truncated ||
        !/^[0-9a-f]{40}$/i.test(tree.sha) ||
        !Array.isArray(tree.tree) ||
        tree.tree.some(
          (item) =>
            !item ||
            typeof item.path !== 'string' ||
            typeof item.type !== 'string' ||
            !/^[0-9a-f]{40}$/i.test(item.sha),
        )
      )
        throw new Error('incompleteResponse');
      return tree;
    }
    throw new Error('repositoryUnavailable');
  }

  private async verifyInstalledAgents(binding: SkillBinding): Promise<void> {
    const result = await this.runner!(['list', '-g', '--json']);
    if (result.code !== 0) throw new Error('installationFailed');
    const entries: unknown = JSON.parse(result.stdout);
    if (!Array.isArray(entries)) throw new Error('installationFailed');
    const anchor = canonical(join(this.home, '.agents', 'skills', binding.name));
    const installed = entries.find(
      (entry) =>
        entry &&
        typeof entry.path === 'string' &&
        entry.scope === 'global' &&
        canonical(entry.path) === anchor,
    );
    if (!anchor || !installed || !Array.isArray(installed.agents))
      throw new Error('independentCopy');
    // These names either share .agents globally or have roots maintained by installationLayout.
    // Other official targets may hold copies; do not update their shared lock while leaving them stale.
    const maintained = new Set([
      'Codex',
      'Pi',
      'Cline',
      'Dexto',
      'Kimi Code CLI',
      'Loaf',
      'Sarvam Code',
      'Claude Code',
      'OpenCode',
    ]);
    const matching = entries.filter(
      (entry) =>
        entry &&
        typeof entry.path === 'string' &&
        entry.scope === 'global' &&
        basename(entry.path) === binding.name,
    );
    const supportedPaths = [
      join(this.home, '.agents', 'skills', binding.name),
      ...this.agentRoots().map(({ root }) => join(root, binding.name)),
    ];
    for (const entry of matching) {
      if (
        !Array.isArray(entry.agents) ||
        entry.agents.some((agent: unknown) => typeof agent !== 'string' || !maintained.has(agent))
      )
        throw new Error('independentCopy');
      if (!supportedPaths.some((path) => canonical(path) === canonical(entry.path)))
        throw new Error('independentCopy');
    }
  }

  update(skill: DiscoveredProviderSkill): Promise<void> {
    if (this.updating.has(skill.id))
      throw new HearthRuntimeError('SKILL_UPDATE_BUSY', 'This Skill is already updating.');
    const binding = this.bindings.get(skill.id);
    if (
      skill.scope === 'builtin' ||
      !binding ||
      !safeSkillSelector(binding.lockName) ||
      !binding.tracked ||
      skill.update?.status !== 'available' ||
      !this.runner
    )
      throw new HearthRuntimeError(
        'SKILL_UPDATE_UNAVAILABLE',
        'This Skill cannot be updated automatically.',
      );
    this.updating.add(skill.id);
    this.changed();
    const operation = this.tail
      .catch(() => undefined)
      .then(async () => {
        let detail: string | undefined;
        try {
          if (this.closed) throw new Error('interrupted');
          await this.verifyInstalledAgents(binding);
          if (this.closed) throw new Error('interrupted');
          const latest = readSkillLock(this.home, this.stateHome)[binding.lockName];
          if (
            JSON.stringify(latest) !== binding.fingerprint ||
            (await this.resolvePath(skill.id)) !== binding.path
          )
            throw new Error('sourceChanged');
          const layout = this.installationLayout(binding);
          if (!layout) throw new Error('independentCopy');
          const result = await this.runner!([
            'add',
            githubUpdateSource(binding.entry),
            '--skill',
            binding.lockName,
            '-g',
            '-y',
            '--json',
            ...(layout.copy ? ['--copy'] : []),
            '-a',
            ...layout.agents,
          ]);
          detail = redactCliDiagnostic(result.stderr);
          const entries: unknown = JSON.parse(result.stdout);
          const installed =
            Array.isArray(entries) &&
            entries.some(
              (item) =>
                item.name === binding.lockName &&
                item.status === 'installed' &&
                item.scope === 'global',
            );
          const updated = readSkillLock(this.home, this.stateHome)[binding.lockName];
          if (
            result.code !== 0 ||
            !installed ||
            !updated ||
            updated.source !== binding.entry.source ||
            updated.ref !== binding.entry.ref ||
            !validPath(updated.skillPath) ||
            !/^[0-9a-f]{40}$/i.test(updated.skillFolderHash ?? '') ||
            (updated.skillFolderHash === binding.entry.skillFolderHash &&
              updated.updatedAt === binding.entry.updatedAt)
          )
            throw new Error('installationFailed');
          this.results.delete(skill.id);
        } catch (error) {
          // Failure invalidates the check; retry must revalidate the recorded source.
          this.results.set(skill.id, {
            fingerprint: binding.fingerprint,
            expires: 0,
            value: {
              status: 'error',
              reason:
                error instanceof Error &&
                ['independentCopy', 'sourceChanged', 'interrupted'].includes(error.message)
                  ? error.message
                  : 'installationFailed',
              ...(detail ? { detail } : {}),
            },
          });
          throw new HearthRuntimeError(
            'SKILL_UPDATE_FAILED',
            'Skill update failed. Refresh its update status and try again.',
          );
        } finally {
          this.updating.delete(skill.id);
          if (!this.closed) this.changed();
        }
      });
    this.tail = operation;
    return operation;
  }
}
