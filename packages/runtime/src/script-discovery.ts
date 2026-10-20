import { createHash } from 'node:crypto';
import { lstat, open, readdir, realpath } from 'node:fs/promises';
import { posix, resolve } from 'node:path';
import ignore from 'ignore';
import { minimatch } from 'minimatch';
import { parse as parseJson, type ParseError } from 'jsonc-parser';
import { parse as parseToml } from 'smol-toml';
import { parseDocument } from 'yaml';
import { XMLParser, XMLValidator } from 'fast-xml-parser';
import {
  ScriptDiscoveryCandidateSchema,
  type ScriptDiscoverResult,
  type ScriptDiscoveryCandidate,
} from '@hearth/contracts';
import { assertContainedPath, resolveContainedPath } from './workspace-path.ts';
import { shouldExcludeFromFileSearch } from './file-system-ignore-policy.ts';
import { detectCommands } from './script-discovery-adapters.ts';

export type Document = Record<string, unknown>;
export const object = (value: unknown): Document =>
  value && typeof value === 'object' && !Array.isArray(value) ? (value as Document) : {};
export const array = (value: unknown): unknown[] =>
  Array.isArray(value) ? value : value == null ? [] : [value];
export const string = (value: unknown): string => (typeof value === 'string' ? value : '');
export const strings = (value: unknown): string[] =>
  array(value).filter((item): item is string => typeof item === 'string');
export const at = (value: unknown, ...keys: string[]): unknown =>
  keys.reduce((current, key) => object(current)[key], value);
const MAX_BYTES = 1024 * 1024;
const MAX_ENTRIES = 20_000;
const EXTRA_IGNORES = new Set([
  'vendor',
  'Pods',
  'DerivedData',
  '.gradle',
  '.dart_tool',
  '.build',
  '.bundle',
  'venv',
  '.tox',
  '.mypy_cache',
  '.ruff_cache',
  'obj',
  '.idea',
]);
const CONFIG =
  /^(?:package\.json|project\.(?:ya?ml|json)|pnpm-workspace\.yaml|deno\.jsonc?|pom\.xml|(?:settings|build)\.gradle(?:\.kts)?|Cargo\.toml|pyproject\.toml|Pipfile|setup\.cfg|requirements[^/]*\.txt|Gemfile|Rakefile|.*\.rake|composer\.json|pubspec\.yaml|melos\.yaml|(?:GNUmakefile|Makefile|makefile)|(?:\.?justfile|Justfile)|[Tt]askfile(?:\.dist)?\.ya?ml|CMake(?:User)?Presets\.json|CMakeLists\.txt|Package\.swift|.*\.(?:xcscheme|csproj|fsproj|vbproj|sln|slnx)|go\.(?:mod|work)|\.gitignore)$/u;
const EVIDENCE =
  /^(?:bun\.lockb?|package-lock\.json|npm-shrinkwrap\.json|pnpm-lock\.yaml|yarn\.lock|uv\.lock|poetry\.lock|pdm\.lock|Pipfile\.lock|Gemfile\.lock|gradlew(?:\.bat)?|mvnw(?:\.cmd)?|artisan|pytest\.ini|ruff\.toml|\.ruff\.toml|\.rspec)$/u;

/** A bounded, read-only view shared by ecosystem adapters. No project code is evaluated. */
export class DiscoveryContext {
  readonly files = new Map<string, string>();
  readonly entries = new Set<string>();
  readonly result: ScriptDiscoverResult = { candidates: [], diagnostics: [], truncated: false };
  private readonly parsed = new Map<string, Document>();
  private readonly candidateKeys = new Map<string, ScriptDiscoveryCandidate>();
  private reads = 0;
  private bytesRead = 0;
  constructor(
    readonly root: string,
    readonly platform: NodeJS.Platform = process.platform,
  ) {}

  diagnostic(path: string, code: ScriptDiscoverResult['diagnostics'][number]['code']) {
    if (
      this.result.diagnostics.length < 100 &&
      !this.result.diagnostics.some((d) => d.path === path && d.code === code)
    )
      this.result.diagnostics.push({ path, code });
  }

  async read(path: string): Promise<string | undefined> {
    const normalized = posix.normalize(path);
    if (this.files.has(normalized)) return this.files.get(normalized);
    if (++this.reads > 2000 || this.bytesRead >= 16 * MAX_BYTES) {
      this.limit(path);
      return;
    }
    try {
      const entry = resolveContainedPath(this.root, normalized);
      const canonical = await realpath(entry);
      assertContainedPath(this.root, canonical);
      // Open only regular files; bounded reads also protect against concurrently growing files.
      if (!(await lstat(canonical)).isFile()) return;
      const handle = await open(canonical, 'r');
      try {
        const size = (await handle.stat()).size;
        if (size > MAX_BYTES) {
          this.limit(path);
          return;
        }
        const buffer = Buffer.alloc(size + 1);
        const { bytesRead } = await handle.read(buffer, 0, buffer.length, 0);
        if (bytesRead > MAX_BYTES) {
          this.limit(path);
          return;
        }
        if (bytesRead > size) {
          this.diagnostic(path, 'unreadable');
          return;
        }
        this.bytesRead += bytesRead;
        const text = buffer.subarray(0, bytesRead).toString('utf8');
        this.files.set(normalized, text);
        return text;
      } finally {
        await handle.close();
      }
    } catch (error) {
      const code = (error as NodeJS.ErrnoException).code;
      if (code !== 'ENOENT') this.diagnostic(path, code ? 'unreadable' : 'outside');
      return;
    }
  }

  document(path: string): Document {
    if (this.parsed.has(path)) return this.parsed.get(path)!;
    const text = this.files.get(path);
    if (text === undefined) return {};
    let value: Document = {};
    try {
      if (/\.toml$|(?:^|\/)Pipfile$/u.test(path)) value = object(parseToml(text));
      else if (/\.ya?ml$/u.test(path)) {
        const doc = parseDocument(text, { uniqueKeys: true });
        if (doc.errors.length) throw doc.errors[0];
        value = object(doc.toJS({ maxAliasCount: 50 }));
      } else if (/\.xml$|\.xcscheme$|\.(?:cs|fs|vb)proj$|\.slnx$/u.test(path)) {
        if (/<!DOCTYPE|<!ENTITY/iu.test(text) || XMLValidator.validate(text) !== true)
          throw new Error('Invalid XML');
        value = object(
          new XMLParser({ ignoreAttributes: false, processEntities: false }).parse(text),
        );
      } else {
        const errors: ParseError[] = [];
        value = object(
          parseJson(text, errors, {
            allowTrailingComma: path.endsWith('.jsonc'),
            disallowComments: !path.endsWith('.jsonc'),
          }),
        );
        if (errors.length) throw new Error('Invalid JSON');
      }
    } catch {
      // Parsers may return partial documents before reporting a syntax error.
      value = {};
      this.diagnostic(path, 'parse');
    }
    this.parsed.set(path, value);
    return value;
  }

  has(directory: string, name: string) {
    return this.entries.has(posix.join(directory, name));
  }
  limit(path: string) {
    this.result.truncated = true;
    this.diagnostic(path, 'limit');
  }

  add(
    input: Omit<ScriptDiscoveryCandidate, 'id' | 'notes' | 'needsInput'> &
      Partial<Pick<ScriptDiscoveryCandidate, 'notes' | 'needsInput'>>,
  ) {
    const key = `${input.workingDirectory}\0${input.command}`;
    const previous = this.candidateKeys.get(key);
    if (previous) {
      previous.sources = [...new Set([...previous.sources, ...input.sources])];
      if (input.kind === 'defined') previous.kind = 'defined';
      return;
    }
    if (this.result.candidates.length >= 1000) {
      this.limit(input.sources[0] ?? '.');
      return;
    }
    const parsed = ScriptDiscoveryCandidateSchema.safeParse({
      ...input,
      name: [...input.name].slice(0, 80).join(''),
      notes: input.notes ?? [],
      needsInput: input.needsInput ?? false,
      id: createHash('sha256').update(key).digest('hex').slice(0, 24),
    });
    if (!parsed.success) {
      this.diagnostic(input.sources[0] ?? '.', 'unsupported');
      return;
    }
    this.candidateKeys.set(key, parsed.data);
    this.result.candidates.push(parsed.data);
  }
}

/** Quote literal task identifiers. Never interpolate the task body into the launcher. */
export function quoteArgument(value: string, platform: NodeJS.Platform): string {
  if (!value || value.startsWith('-') || /[\x00-\x1f\x7f]/u.test(value))
    throw new Error('Unsupported task identifier');
  if (/^[a-zA-Z0-9_./:@+=,-]+$/u.test(value)) return value;
  if (platform === 'win32') {
    // Such identifiers cannot be represented consistently in both cmd and PowerShell.
    if (/["%!`$\r\n]/u.test(value)) throw new Error('Unsupported shell argument');
    return `"${value}"`;
  }
  return `'${value.replaceAll("'", "'\\''")}'`;
}

function declaredMembers(ctx: DiscoveryContext, directory: string): string[] {
  const json = ctx.document(posix.join(directory, 'package.json'));
  const workspace = json.workspaces;
  const pnpm = ctx.document(posix.join(directory, 'pnpm-workspace.yaml'));
  const cargo = ctx.document(posix.join(directory, 'Cargo.toml'));
  const python = ctx.document(posix.join(directory, 'pyproject.toml'));
  const dart = ctx.document(posix.join(directory, 'pubspec.yaml'));
  const deno = ctx.document(
    posix.join(directory, ctx.has(directory, 'deno.json') ? 'deno.json' : 'deno.jsonc'),
  );
  const goWork = ctx.files.get(posix.join(directory, 'go.work')) ?? '';
  const goMembers = [...goWork.matchAll(/^\s*use\s+([^()\s]+)|^\s*(\.?\.?\/[^\s]+)\s*$/gmu)].map(
    (m) => (m[1] ?? m[2]!).replace(/^"|"$/gu, ''),
  );
  const settings =
    ctx.files.get(posix.join(directory, 'settings.gradle')) ??
    ctx.files.get(posix.join(directory, 'settings.gradle.kts')) ??
    '';
  const gradleMembers = [...settings.matchAll(/^\s*include\s*\(?([^\n]+)/gmu)].flatMap((m) =>
    [...m[1]!.matchAll(/["'](:?[\w:-]+)["']/gu)].map((n) =>
      n[1]!.replace(/^:/u, '').replaceAll(':', '/'),
    ),
  );
  const pom = ctx.document(posix.join(directory, 'pom.xml'));
  const patterns = [
    ...strings(
      pnpm.packages ?? (Array.isArray(workspace) ? workspace : object(workspace).packages),
    ),
    ...strings(at(cargo, 'workspace', 'members')),
    ...strings(at(cargo, 'workspace', 'exclude')).map((p) => `!${p}`),
    ...strings(at(python, 'tool', 'uv', 'workspace', 'members')),
    ...strings(at(python, 'tool', 'uv', 'workspace', 'exclude')).map((p) => `!${p}`),
    ...strings(dart.workspace),
    ...strings(deno.workspace),
    ...goMembers,
    ...gradleMembers,
    ...strings(at(pom, 'project', 'modules', 'module')),
  ];
  return patterns.map(
    (p) => `${p.startsWith('!') ? '!' : ''}${posix.join(directory, p.replace(/^!/u, ''))}`,
  );
}

export async function discoverScriptCommands(
  rootPath: string,
  platform: NodeJS.Platform = process.platform,
): Promise<ScriptDiscoverResult> {
  const ctx = new DiscoveryContext(await realpath(rootPath), platform);
  let visited = 0;
  const declarations: string[] = [];
  type IgnoreRule = { directory: string; matcher: ReturnType<typeof ignore> };
  async function walk(directory: string, depth: number, inherited: IgnoreRule[]) {
    if (depth > 12) {
      ctx.limit(directory);
      return;
    }
    let entries;
    try {
      entries = await readdir(resolve(ctx.root, directory), { withFileTypes: true });
    } catch {
      ctx.diagnostic(directory, 'unreadable');
      return;
    }
    entries.sort((a, b) => a.name.localeCompare(b.name));
    let rules = inherited;
    const ownIgnore = entries.some((entry) => entry.name === '.gitignore')
      ? await ctx.read(posix.join(directory, '.gitignore'))
      : undefined;
    if (ownIgnore) rules = [...rules, { directory, matcher: ignore().add(ownIgnore) }];
    for (const entry of entries) {
      if (++visited > MAX_ENTRIES) {
        ctx.limit(directory);
        return;
      }
      const path = posix.join(directory, entry.name);
      ctx.entries.add(path);
      if (entry.isDirectory()) continue;
      const ignoredFile =
        entry.name !== '.gitignore' &&
        rules.some(({ directory: base, matcher }) => matcher.ignores(posix.relative(base, path)));
      const declaredFile = declarations.some((p) => !p.startsWith('!') && minimatch(directory, p));
      if (CONFIG.test(entry.name) && (!ignoredFile || declaredFile)) await ctx.read(path);
    }

    declarations.push(...declaredMembers(ctx, directory));
    for (const entry of entries) {
      if (visited > MAX_ENTRIES) return;
      if (
        !entry.isDirectory() ||
        shouldExcludeFromFileSearch(entry.name) ||
        EXTRA_IGNORES.has(entry.name)
      )
        continue;
      const path = posix.join(directory, entry.name);
      const excluded = declarations.some((p) => p.startsWith('!') && minimatch(path, p.slice(1)));
      const declared =
        !excluded &&
        declarations.some(
          (p) =>
            !p.startsWith('!') &&
            (minimatch(path, p, { partial: true }) || minimatch(path, `${p}/**`)),
        );
      const ignored = rules.some(({ directory: base, matcher }) =>
        matcher.ignores(`${posix.relative(base, path)}/`),
      );
      if (excluded || (ignored && !declared)) continue;
      await walk(path, depth + 1, rules);
    }
    // Lockfiles and wrappers are evidence only: they do not need to be read.
    for (const entry of entries)
      if (EVIDENCE.test(entry.name)) ctx.entries.add(posix.join(directory, entry.name));
  }
  await walk('.', 0, []);
  await detectCommands(ctx);
  ctx.result.candidates.sort((a, b) => {
    if (a.workingDirectory !== b.workingDirectory) {
      if (a.workingDirectory === '.') return -1;
      if (b.workingDirectory === '.') return 1;
      return a.workingDirectory.localeCompare(b.workingDirectory);
    }
    return (a.kind === b.kind ? 0 : a.kind === 'defined' ? -1 : 1) || a.name.localeCompare(b.name);
  });
  return ctx.result;
}
