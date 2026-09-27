import { createHash } from 'node:crypto';
import {
  existsSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import type {
  ChatResource,
  DiscoveredProviderSkill,
  ProviderInstanceId,
  ProviderSkillInventory,
  ProviderSkillScope,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import type {
  ProviderAdapter,
  ProviderDiscoveredSkill,
  ProviderSkillDiscoveryInput,
} from './provider-adapter.ts';
import { scanProviderSkillRoots } from './provider-skill-discovery.ts';

const MAX_SKILL_FILE_BYTES = 256 * 1024;
const SKILL_DISCOVERY_TIMEOUT_MS = 20_000;
const NATIVE_CACHE_TTL_MS = 30_000;
const NATIVE_RETRY_MS = 5_000;
const SKILL_TOKEN_RE = /(^|\s)\/([a-z0-9]+(?:-[a-z0-9]+)*(?::[a-z0-9]+(?:-[a-z0-9]+)*)?)(?=\s|$)/g;
const SCOPE_PRIORITY: Record<ProviderSkillScope, number> = {
  project: 0,
  personal: 1,
  plugin: 2,
  builtin: 3,
  managed: 4,
};

type CatalogSkill = DiscoveredProviderSkill & { nativePath?: string };

function pathIdentity(path: string): string {
  return `path\0${path}`;
}

function nativeIdentity(instanceId: ProviderInstanceId, scope: ProviderSkillScope, name: string) {
  return `native\0${instanceId}\0${scope}\0${name.trim().toLowerCase()}`;
}

function opaqueId(identity: string): string {
  return createHash('sha256').update(identity).digest('base64url');
}

function canonicalSkillPath(path: string | undefined): string | undefined {
  if (!path) return undefined;
  try {
    const canonical = realpathSync(resolve(path));
    const stats = statSync(canonical);
    return stats.isFile() && stats.size <= MAX_SKILL_FILE_BYTES ? canonical : undefined;
  } catch {
    return undefined;
  }
}

function skillNameKey(name: string): string {
  return name.trim().toLocaleLowerCase();
}

/** Lets an Adapter's explicit state replace synthesized metadata for the same file. */
function overlayDiscoveredSkills(
  fallback: readonly ProviderDiscoveredSkill[],
  authoritative: readonly ProviderDiscoveredSkill[],
): ProviderDiscoveredSkill[] {
  const authoritativePaths = new Set(
    authoritative
      .map((skill) => canonicalSkillPath(skill.path))
      .filter((path): path is string => Boolean(path)),
  );
  return [
    ...fallback.filter((skill) => {
      const path = canonicalSkillPath(skill.path);
      return !path || !authoritativePaths.has(path);
    }),
    ...authoritative,
  ];
}

function skillTitle(name: string): string {
  return name
    .split('-')
    .filter(Boolean)
    .map((part) => part.slice(0, 1).toUpperCase() + part.slice(1))
    .join(' ');
}

async function discover(
  adapter: ProviderAdapter,
  signal: AbortSignal,
  input: ProviderSkillDiscoveryInput,
): Promise<ProviderDiscoveredSkill[]> {
  if (!adapter.discoverSkills) return [];
  if (signal.aborted) throw signal.reason;
  let handleAbort: (() => void) | undefined;
  const aborted = new Promise<never>((_resolve, reject) => {
    handleAbort = () => reject(signal.reason ?? new Error('Skill discovery was cancelled.'));
    signal.addEventListener('abort', handleAbort, { once: true });
  });
  try {
    return await Promise.race([adapter.discoverSkills(signal, input), aborted]);
  } finally {
    if (handleAbort) signal.removeEventListener('abort', handleAbort);
  }
}

/** Owns Skill discovery, precedence, opaque paths, enablement, and prompt expansion. */
export class SkillCatalog {
  private readonly nativePaths = new Map<string, string>();
  private readonly manageableIds = new Set<string>();
  private readonly composerPaths = new Map<string, string>();
  private readonly nativeCache = new WeakMap<
    ProviderAdapter,
    Map<string, { skills: ProviderDiscoveredSkill[]; expiresAt: number; retryAt: number }>
  >();

  constructor(
    private readonly adapters: () => ProviderAdapter[],
    private readonly disabledIds: () => readonly string[],
    private readonly saveDisabledIds: (ids: string[]) => void,
    private readonly userHome = homedir(),
  ) {}

  async listGlobal(forceReload = false): Promise<ProviderSkillInventory> {
    const adapters = this.adapters();
    const sharedOwner =
      adapters.find((adapter) => adapter.skillCatalogMode === 'file') ??
      adapters.find((adapter) => adapter.skillCatalogMode === 'native');
    const controller = new AbortController();
    const timer = setTimeout(
      () => controller.abort(new Error('Skill discovery timed out.')),
      SKILL_DISCOVERY_TIMEOUT_MS,
    );
    timer.unref();
    const results = await Promise.all(
      adapters.map(async (adapter) => {
        const sharedSkills =
          adapter === sharedOwner
            ? scanProviderSkillRoots([
                { path: join(this.userHome, '.agents', 'skills'), scope: 'personal' },
              ])
            : [];
        try {
          const providerSkills = await discover(adapter, controller.signal, {
            cwd: this.userHome,
            includeProject: false,
            forceReload,
          });
          return {
            status: 'fulfilled' as const,
            adapter,
            skills: overlayDiscoveredSkills(sharedSkills, providerSkills),
          };
        } catch (error) {
          return { status: 'rejected' as const, adapter, error, skills: sharedSkills };
        }
      }),
    ).finally(() => clearTimeout(timer));

    const merged = new Map<string, CatalogSkill>();
    const failures: ProviderSkillInventory['failures'] = [];
    const disabled = new Set(this.disabledIds());
    for (const result of results) {
      const { adapter } = result;
      if (result.status === 'rejected') {
        failures.push({
          instanceId: adapter.config.instanceId,
          displayName: adapter.config.displayName,
          message: result.error instanceof Error ? result.error.message : String(result.error),
        });
      }
      for (const skill of result.skills) {
        if (skill.scope === 'project') continue;
        const nativePath = canonicalSkillPath(skill.path);
        const identity = nativePath
          ? pathIdentity(nativePath)
          : nativeIdentity(adapter.config.instanceId, skill.scope, skill.name);
        const id = opaqueId(identity);
        const availability = {
          instanceId: adapter.config.instanceId,
          kind: adapter.kind,
          displayName: adapter.config.displayName,
          enabled: skill.enabled && !disabled.has(id),
        };
        const current = merged.get(identity);
        if (!current) {
          const enabled = skill.enabled && !disabled.has(id);
          merged.set(identity, {
            id,
            name: skill.name,
            description: skill.description,
            scope: skill.scope,
            ...(skill.sourceName ? { sourceName: skill.sourceName } : {}),
            revealable: Boolean(nativePath),
            enabled,
            manageable: Boolean(nativePath) && skill.execution !== 'native',
            providers: [availability],
            execution:
              skill.execution === 'native' || !nativePath
                ? {
                    kind: 'native' as const,
                    invocation: skill.invocation ?? skill.name,
                    aliases: skill.aliases ?? [],
                  }
                : { kind: 'file' as const, invocation: skill.name },
            ...(nativePath ? { nativePath } : {}),
          });
          continue;
        }
        if (!current.providers.some(({ instanceId }) => instanceId === availability.instanceId))
          current.providers.push(availability);
        current.enabled ||= availability.enabled;
        if (!current.description && skill.description) current.description = skill.description;
        if (!current.sourceName && skill.sourceName) current.sourceName = skill.sourceName;
        if (SCOPE_PRIORITY[skill.scope] > SCOPE_PRIORITY[current.scope])
          current.scope = skill.scope;
      }
    }
    this.nativePaths.clear();
    this.manageableIds.clear();
    const candidates = [...merged.values()]
      .map(({ nativePath, ...skill }) => {
        if (nativePath) this.nativePaths.set(skill.id, nativePath);
        if (skill.manageable) this.manageableIds.add(skill.id);
        skill.providers.sort((left, right) => left.displayName.localeCompare(right.displayName));
        return skill;
      })
      .sort(
        (left, right) =>
          SCOPE_PRIORITY[left.scope] - SCOPE_PRIORITY[right.scope] ||
          left.name.localeCompare(right.name, undefined, { sensitivity: 'base' }),
      );
    const byName = new Map<string, DiscoveredProviderSkill>();
    for (const skill of candidates) {
      const key = skillNameKey(skill.name);
      if (!byName.has(key)) byName.set(key, skill);
    }
    const skills = [...byName.values()];
    return { skills, failures };
  }

  async listComposer(adapter: ProviderAdapter, cwd: string): Promise<ChatResource[]> {
    let discovered: ProviderDiscoveredSkill[];
    if (adapter.skillCatalogMode === 'native') {
      discovered = await this.listNativeComposer(adapter, cwd);
    } else {
      const fallback = scanProviderSkillRoots([
        { path: join(cwd, '.agents', 'skills'), scope: 'project' },
        { path: join(this.userHome, '.agents', 'skills'), scope: 'personal' },
      ]);
      const discoveries = await Promise.all(
        this.adapters().map(async (candidate) => ({
          candidate,
          skills: await discover(candidate, new AbortController().signal, {
            cwd,
            includeProject: true,
            forceReload: true,
          }).catch(() => []),
        })),
      );
      const current = discoveries.find(({ candidate }) => candidate === adapter)?.skills ?? [];
      const others = discoveries
        .filter(({ candidate }) => candidate !== adapter)
        .flatMap(({ skills }) => skills);
      discovered = overlayDiscoveredSkills([...fallback, ...others], current);
    }
    const disabled = new Set(this.disabledIds());
    const resources = new Map<string, ChatResource>();
    const workspacePrefix = `${resolve(cwd)}\0`;
    for (const key of this.composerPaths.keys())
      if (key.startsWith(workspacePrefix)) this.composerPaths.delete(key);
    for (const skill of discovered) {
      const nativePath = canonicalSkillPath(skill.path);
      if (adapter.skillCatalogMode !== 'native' && !nativePath) continue;
      const identity = nativePath
        ? pathIdentity(nativePath)
        : nativeIdentity(adapter.config.instanceId, skill.scope, skill.name);
      if (!skill.enabled || disabled.has(opaqueId(identity))) continue;
      const key = skillNameKey(skill.name);
      if (resources.has(key)) continue;
      resources.set(key, {
        kind: 'skill',
        name: skill.name,
        description: skill.description,
        scope: skill.scope,
        execution: adapter.skillCatalogMode === 'native' ? 'native' : 'file',
        invocation: skill.invocation ?? skill.name,
        ...(skill.aliases?.length ? { aliases: skill.aliases } : {}),
      });
      if (nativePath) {
        this.nativePaths.set(opaqueId(identity), nativePath);
        this.composerPaths.set(`${workspacePrefix}${key}`, nativePath);
      }
    }
    return [...resources.values()];
  }

  private async listNativeComposer(
    adapter: ProviderAdapter,
    cwd: string,
  ): Promise<ProviderDiscoveredSkill[]> {
    let cache = this.nativeCache.get(adapter);
    if (!cache) {
      cache = new Map();
      this.nativeCache.set(adapter, cache);
    }
    const key = resolve(cwd);
    const now = Date.now();
    const current = cache.get(key);
    if (current && (now < current.expiresAt || now < current.retryAt)) return current.skills;
    try {
      const skills = await discover(adapter, new AbortController().signal, {
        cwd,
        includeProject: true,
        forceReload: false,
      });
      cache.set(key, { skills, expiresAt: now + NATIVE_CACHE_TTL_MS, retryAt: 0 });
      return skills;
    } catch {
      const skills = current?.skills ?? [];
      cache.set(key, { skills, expiresAt: 0, retryAt: now + NATIVE_RETRY_MS });
      return skills;
    }
  }

  async resolvePath(skillId: string): Promise<string> {
    let path = this.nativePaths.get(skillId);
    if (!path) {
      await this.listGlobal(true);
      path = this.nativePaths.get(skillId);
    }
    if (!path || !existsSync(path))
      throw new HearthRuntimeError('SKILL_NOT_FOUND', 'This Skill is no longer available.');
    return realpathSync(path);
  }

  async read(skillId: string): Promise<string> {
    const path = await this.resolvePath(skillId);
    const stats = statSync(path);
    if (!stats.isFile() || stats.size > MAX_SKILL_FILE_BYTES)
      throw new HearthRuntimeError('SKILL_NOT_READABLE', 'This Skill cannot be previewed.');
    return readFileSync(path, 'utf8');
  }

  async setEnabled(skillId: string, enabled: boolean): Promise<ProviderSkillInventory> {
    await this.resolvePath(skillId);
    if (!this.manageableIds.has(skillId))
      throw new HearthRuntimeError(
        'SKILL_NOT_MANAGEABLE',
        'This Skill cannot be enabled or disabled.',
      );
    const disabled = new Set(this.disabledIds());
    if (enabled) disabled.delete(skillId);
    else disabled.add(skillId);
    this.saveDisabledIds([...disabled]);
    return this.listGlobal(true);
  }

  async createPersonal(name: string): Promise<DiscoveredProviderSkill> {
    const slug = name
      .trim()
      .toLocaleLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 64)
      .replace(/-+$/g, '');
    if (!slug)
      throw new HearthRuntimeError(
        'INVALID_SKILL_NAME',
        'Skill names must contain at least one letter or number.',
      );
    const directory = join(this.userHome, '.agents', 'skills', slug);
    const path = join(directory, 'SKILL.md');
    if (existsSync(path))
      throw new HearthRuntimeError('SKILL_ALREADY_EXISTS', `A Skill named ${slug} already exists.`);
    mkdirSync(dirname(path), { recursive: true });
    const title = skillTitle(slug);
    const description = `${title}. Use when the user asks to ${slug.replace(/-/g, ' ')}.`;
    writeFileSync(
      path,
      `---\nname: ${slug}\ndescription: ${description}\n---\n\n# ${title}\n\n## Instructions\n\n`,
      { encoding: 'utf8', flag: 'wx' },
    );
    const inventory = await this.listGlobal(true);
    const created = inventory.skills.find(
      (skill) => skill.id === opaqueId(pathIdentity(realpathSync(path))),
    );
    if (!created)
      throw new HearthRuntimeError('SKILL_NOT_FOUND', 'The new Skill could not be discovered.');
    return created;
  }

  async expandPrompt(adapter: ProviderAdapter, cwd: string, prompt: string): Promise<string> {
    if (adapter.skillCatalogMode === 'native') return prompt;
    const resources = await this.listComposer(adapter, cwd);
    const files = new Map(
      resources
        .filter((resource) => resource.kind === 'skill' && resource.execution === 'file')
        .map((resource) => [skillNameKey(resource.name), resource]),
    );
    const selected: ChatResource[] = [];
    const seen = new Set<string>();
    for (const line of prompt.split(/\r?\n/)) {
      if (line.trimStart().startsWith('>')) continue;
      for (const match of line.matchAll(SKILL_TOKEN_RE)) {
        const key = skillNameKey(match[2]!);
        const skill = files.get(key);
        if (skill && !seen.has(key)) {
          seen.add(key);
          selected.push(skill);
        }
      }
    }
    if (!selected.length) return prompt;
    const blocks: string[] = [];
    for (const resource of selected) {
      const path = this.composerPaths.get(`${resolve(cwd)}\0${skillNameKey(resource.name)}`);
      if (!path)
        throw new HearthRuntimeError('SKILL_NOT_FOUND', `Skill ${resource.name} is unavailable.`);
      const stats = statSync(path);
      if (!stats.isFile() || stats.size > MAX_SKILL_FILE_BYTES)
        throw new HearthRuntimeError('SKILL_NOT_READABLE', `Skill ${resource.name} is unreadable.`);
      const body = readFileSync(path, 'utf8').trim();
      if (body) blocks.push(`## /${resource.name}\n\n${body}`);
    }
    if (!blocks.length) return prompt;
    return [
      'The user invoked skill(s) with /name. Follow every instruction in each skill body.',
      '',
      blocks.join('\n\n'),
      '',
      '---',
      '',
      prompt,
    ].join('\n');
  }
}
