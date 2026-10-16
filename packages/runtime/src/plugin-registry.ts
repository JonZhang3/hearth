import { AsyncLocalStorage } from 'node:async_hooks';
import { createHash, randomUUID } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { z } from 'zod';
import {
  PluginCategorySchema,
  type ChatResource,
  type PluginDetail,
  type PluginPolicy,
  type PluginSummary,
} from '@hearth/contracts';
import { bundledPluginFiles } from './bundled-plugins.ts';
import { HearthRuntimeError } from './errors.ts';

const Manifest = z
  .object({
    name: z.string().regex(/^[a-z0-9-]+$/),
    displayName: z.string().trim().min(1).optional(),
    category: PluginCategorySchema.optional(),
    icon: z.literal('./icon.png').optional(),
    version: z.string().regex(/^\d+\.\d+\.\d+(?:[-+][a-zA-Z0-9.-]+)?$/),
    description: z.string(),
    license: z.string().optional(),
    skills: z.literal('./skills/'),
    hearth: z.object({
      id: z.string().regex(/^[a-z0-9.-]+$/),
      invocation: z.string().regex(/^[a-z0-9-]+$/),
      quickAction: z.literal('simplify').optional(),
    }),
  })
  .strict();
const TOKEN = /(^|\s)([/$][a-z0-9-]+(?::[a-z0-9-]+)?)(?=\s|$)/g;

/** Explicit spellings owned by one bundled component across supported Providers. */
export function pluginInvocationTokens(pluginName: string, invocation: string): string[] {
  return [
    `/${invocation}`,
    `/skill:${invocation}`,
    `/hearth-${pluginName}:${invocation}`,
    `$${pluginName}:${invocation}`,
  ];
}

/** Owns bundled components and per-desktop policy, independent of native Provider skills. */
export class PluginRegistry {
  private readonly context = new AsyncLocalStorage<string>();
  private readonly policies = new Map<string, PluginPolicy>();
  private readonly owner = randomUUID();
  private revision = 0;
  private readonly invocationOwners = new Map<string, string>();
  private readonly entries: Omit<PluginDetail, 'enabled'>[];

  constructor(
    private readonly disabled: () => readonly string[],
    private readonly save: (ids: string[]) => void,
    private readonly changed: () => void = () => {},
    private readonly files = bundledPluginFiles,
    private readonly requiresPolicy = process.env.HEARTH_REMOTE_RELAY === '1',
  ) {
    for (const path of Object.keys(files)) {
      if (
        path.startsWith('/') ||
        /^[a-zA-Z]:/.test(path) ||
        path.includes('\0') ||
        path.includes('\\') ||
        path.split('/').some((part) => !part || part === '.' || part === '..')
      )
        throw new Error('Invalid bundled plugin path.');
      if (!/^[^/]+\/(?:plugin\.json|icon\.png|LICENSE|UPSTREAM\.md|skills\/.+)$/.test(path))
        throw new Error('Unsupported bundled plugin component.');
    }
    this.entries = Object.entries(files)
      .filter(([path]) => /^[^/]+\/plugin.json$/.test(path))
      .map(([path, source]) => {
        const manifest = Manifest.parse(JSON.parse(source));
        const prefix = path.slice(0, path.lastIndexOf('/'));
        if (prefix !== manifest.name) throw new Error('Plugin directory must match its name.');
        const required = (name: string) => {
          const value = files[`${prefix}/${name}`];
          if (!value) throw new Error(`Missing plugin resource: ${name}`);
          return value;
        };
        return {
          id: manifest.hearth.id,
          name: manifest.name,
          displayName: manifest.displayName ?? manifest.name,
          category: manifest.category ?? 'other',
          icon: manifest.icon ? `data:image/png;base64,${required('icon.png')}` : undefined,
          description: manifest.description,
          version: manifest.version,
          license: manifest.license,
          origin: 'bundled',
          components: [
            {
              id: `${manifest.hearth.id}/skills/${manifest.hearth.invocation}`,
              kind: 'skill',
              invocation: manifest.hearth.invocation,
              quickAction: manifest.hearth.quickAction,
            },
          ],
          markdown: required(`skills/${manifest.hearth.invocation}/SKILL.md`),
          licenseText: files[`${prefix}/LICENSE`],
          upstream: files[`${prefix}/UPSTREAM.md`],
        };
      });
    if (
      new Set(this.entries.map((entry) => entry.id)).size !== this.entries.length ||
      new Set(
        this.entries.flatMap((entry) => entry.components.map((component) => component.invocation)),
      ).size !== this.entries.length
    )
      throw new Error('Duplicate bundled plugin identity.');
  }

  snapshot(): PluginPolicy {
    return { owner: this.owner, revision: this.revision, disabled: [...this.disabled()] };
  }
  sync(policy: PluginPolicy): void {
    const current = this.policies.get(policy.owner);
    if (!current || current.revision < policy.revision) this.policies.set(policy.owner, policy);
  }
  run<T>(policy: PluginPolicy, operation: () => T): T {
    this.sync(policy);
    return this.context.run(policy.owner, operation);
  }
  bindInvocation(id: string): void {
    const owner = this.context.getStore();
    if (owner) this.invocationOwners.set(id, owner);
  }
  runForInvocation<T>(id: string, operation: () => T): T {
    const owner = this.invocationOwners.get(id);
    // Unknown or restored work must not inherit the client that happens to drain the queue.
    return owner ? this.context.run(owner, operation) : this.context.exit(operation);
  }
  releaseInvocation(id: string): void {
    this.invocationOwners.delete(id);
  }
  private disabledIds(): readonly string[] {
    const owner = this.context.getStore();
    if (owner) return this.policies.get(owner)?.disabled ?? this.entries.map((entry) => entry.id);
    // A restarted relay must not guess the policy of a disconnected desktop's queued work.
    return this.requiresPolicy ? this.entries.map((entry) => entry.id) : this.disabled();
  }
  list(): PluginSummary[] {
    return this.entries.map(({ markdown, licenseText, upstream, ...entry }) => ({
      ...entry,
      enabled: !this.disabledIds().includes(entry.id),
    }));
  }
  read(id: string): PluginDetail {
    const entry = this.entries.find((entry) => entry.id === id);
    if (!entry) throw new HearthRuntimeError('PLUGIN_NOT_FOUND', 'This plugin is unavailable.');
    return { ...entry, enabled: !this.disabledIds().includes(id) };
  }
  setEnabled(id: string, enabled: boolean): PluginSummary[] {
    this.read(id);
    const ids = new Set(this.disabled());
    if (enabled) ids.delete(id);
    else ids.add(id);
    this.save([...ids]);
    this.revision++;
    this.changed();
    return this.list();
  }
  resources(): ChatResource[] {
    return this.list()
      .filter((entry) => entry.enabled)
      .flatMap((entry) =>
        entry.components.map((component) => ({
          kind: 'skill' as const,
          name: component.invocation,
          displayName: entry.displayName,
          icon: entry.icon,
          description: entry.description,
          scope: 'builtin' as const,
          execution: 'file' as const,
          invocation: component.invocation,
          pluginOwner: { pluginId: entry.id, componentId: component.id },
          quickAction: component.quickAction,
        })),
      );
  }
  private selected(prompt: string): string[] {
    const selected = new Set<string>();
    const invocations = new Map(
      this.entries.flatMap((entry) =>
        entry.components.flatMap((component) =>
          pluginInvocationTokens(entry.name, component.invocation).map(
            (token) => [token, component.invocation] as const,
          ),
        ),
      ),
    );
    let fence: string | undefined;
    for (const line of prompt.split(/\r?\n/)) {
      const marker = line.trimStart().match(/^(`{3,}|~{3,})/);
      if (marker) {
        if (!fence) fence = marker[1]![0];
        else if (fence === marker[1]![0]) fence = undefined;
        continue;
      }
      if (fence || line.trimStart().startsWith('>')) continue;
      for (const match of line.replace(/`[^`]*`/g, '').matchAll(TOKEN)) {
        const invocation = invocations.get(match[2]!);
        if (invocation) selected.add(invocation);
      }
    }
    return [...selected];
  }
  /** Resolves explicit invocations to stable identities, never host paths. */
  calls(prompt: string) {
    const selected = this.selected(prompt);
    return this.entries.flatMap((entry) =>
      entry.components
        .filter((component) => selected.includes(component.invocation))
        .map((component) => ({ pluginId: entry.id, componentId: component.id })),
    );
  }

  assertAvailable(prompt: string): void {
    for (const name of this.selected(prompt)) {
      const entry = this.list().find((entry) =>
        entry.components.some((component) => component.invocation === name),
      );
      if (!entry?.enabled)
        throw new HearthRuntimeError(
          'PLUGIN_DISABLED',
          `/${name} is unavailable. Enable its plugin in Settings → Plugins or remove it from your message.`,
        );
    }
  }
  expand(prompt: string, expandedPrompt = prompt): string {
    this.assertAvailable(prompt);
    const selected = this.selected(prompt);
    const blocks = this.entries
      .filter((entry) =>
        entry.components.some((component) => selected.includes(component.invocation)),
      )
      .map((entry) => entry.markdown);
    return blocks.length
      ? `The user explicitly invoked the following Hearth skills. Follow their instructions.\n\n${blocks.join('\n\n')}\n\n---\n\n${expandedPrompt}`
      : expandedPrompt;
  }
  /** Content-addressed host-local files survive existing CLI sessions and never use ASAR paths. */
  materialize(base = join(homedir(), '.hearth', 'plugin-snapshots')): string {
    const digest = createHash('sha256').update(JSON.stringify(this.files)).digest('hex');
    const root = join(base, digest);
    for (const [path, content] of Object.entries(this.files)) {
      const target = join(root, path);
      const bytes = Buffer.from(content, path.endsWith('/icon.png') ? 'base64' : 'utf8');
      mkdirSync(dirname(target), { recursive: true, mode: 0o700 });
      if (existsSync(target)) {
        if (!readFileSync(target).equals(bytes))
          throw new HearthRuntimeError(
            'PLUGIN_RESOURCE_CHANGED',
            'A bundled plugin snapshot was modified. Remove the snapshot and retry.',
          );
      } else writeFileSync(target, bytes, { flag: 'wx', mode: 0o600 });
    }
    return root;
  }
}
