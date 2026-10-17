import { pluginInvocation } from '@hearth/core';
import { basename, join } from 'node:path';
import { readFileSync } from 'node:fs';
import type { ProviderKind, SendTurnInput } from '@hearth/contracts';
import type { PluginRegistry } from './plugin-registry.ts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import { prepareTerminalPlugins } from './terminal-plugins.ts';
import { HearthRuntimeError } from './errors.ts';

export interface NativePluginCall {
  name: string;
  path: string;
  command: string;
  pluginId?: string;
}

/** Host-local registration and pre-dispatch selection. Never retries a submitted model request. */
export class ChatPlugins {
  private readonly sessions = new Map<string, { root: string; components: Set<string> }>();
  constructor(
    private readonly registry: PluginRegistry,
    private readonly kind: ProviderKind,
    private readonly prepareResources = prepareTerminalPlugins,
  ) {}

  forget(threadId: string) {
    this.sessions.delete(threadId);
  }

  async prepare(
    threadId: string,
    launch: Omit<ProviderTerminalLaunch, 'environment'> & { environment: NodeJS.ProcessEnv },
    cwd: string,
  ) {
    this.forget(threadId);
    const normalized = {
      ...launch,
      environment: Object.fromEntries(
        Object.entries(launch.environment).filter(
          (entry): entry is [string, string] => typeof entry[1] === 'string',
        ),
      ),
    };
    try {
      const prepared = await this.prepareResources(this.registry, normalized, cwd);
      const enabled = this.registry.list().filter((entry) => entry.enabled);
      if (enabled.length)
        this.sessions.set(threadId, {
          root: this.registry.materialize(),
          components: new Set(
            enabled.flatMap((entry) => entry.components.map((component) => component.id)),
          ),
        });
      return prepared;
    } catch (error) {
      if (!(error instanceof HearthRuntimeError) || error.code !== 'PLUGIN_CLI_UNAVAILABLE')
        throw error;
      console.info('[chat-plugin]', this.kind, 'fallback', 'registration-unavailable');
      return normalized;
    }
  }

  assertEnabled(calls: SendTurnInput['pluginCalls']) {
    for (const call of calls ?? []) {
      const entry = this.registry.read(call.pluginId);
      if (!entry.enabled)
        throw new HearthRuntimeError('PLUGIN_DISABLED', 'Enable its plugin in Settings → Plugins.');
      if (!entry.components.some((component) => component.id === call.componentId))
        throw new Error('Unknown plugin component.');
    }
  }

  /** Checks only public plugin names, never Provider-native aliases. */
  ownsInvocation(name: string): boolean {
    return this.registry.calls(`/${name}`).length > 0;
  }

  /** Retains explicit references and recognizes commands sent directly to an adapter. */
  calls(input: SendTurnInput): NonNullable<SendTurnInput['pluginCalls']> {
    const leading = input.input.match(/^\s*([/$][^\s]+)/)?.[1] ?? '';
    const calls = new Map(
      [...(input.pluginCalls ?? []), ...this.registry.calls(leading)].map(
        (call) => [`${call.pluginId}\0${call.componentId}`, call] as const,
      ),
    );
    return [...calls.values()];
  }

  async resolve(
    input: SendTurnInput,
    available: (call: NativePluginCall) => Promise<boolean>,
  ): Promise<{ input: SendTurnInput; skill?: NativePluginCall }> {
    if (!input.pluginCalls?.length) return { input };
    const entries = input.pluginCalls.map((call) => {
      const entry = this.registry.read(call.pluginId);
      if (!entry.enabled)
        throw new HearthRuntimeError('PLUGIN_DISABLED', 'Enable its plugin in Settings → Plugins.');
      const component = entry.components.find((component) => component.id === call.componentId);
      if (!component) throw new Error('Unknown plugin component.');
      return { entry, component };
    });
    const fallback = (reason: string) => {
      console.info('[chat-plugin]', this.kind, 'fallback', reason);
      return {
        input: {
          ...input,
          pluginCalls: undefined,
          input: this.registry.expandCalls(input.pluginCalls!, input.input),
        },
      };
    };
    if (entries.length !== 1 || input.command) return fallback('message-composition');
    const { entry, component } = entries[0]!;
    const session = this.sessions.get(input.threadId);
    if (!session?.components.has(component.id)) return fallback('session-resource-unavailable');
    // Validate immutable resources again before handing a native file reference to the Provider.
    if (session.root !== this.registry.materialize()) return fallback('resource-version-changed');
    const spelling = `/${pluginInvocation(entry.name, component.invocation)}`.replace(
      /[.*+?^${}()|[\]\\]/g,
      '\\$&',
    );
    const token = new RegExp(`(^|\\s)(?:${spelling})(?=\\s|$)`, 'g');
    if ([...input.input.matchAll(token)].length !== 1) return fallback('message-composition');
    const args = input.input.replace(token, '$1').trim();
    // Leading commands in arguments could acquire different semantics in a native parser.
    if (args.startsWith('/')) return fallback('message-composition');
    const call: NativePluginCall = {
      ...(this.kind === 'codex'
        ? { pluginId: `${entry.name}@hearth-bundled-${basename(session.root).slice(0, 16)}` }
        : {}),
      name: this.kind === 'codex' ? `${entry.name}:${component.invocation}` : component.invocation,
      path: join(session.root, entry.name, 'skills', component.invocation, 'SKILL.md'),
      command:
        this.kind === 'claude'
          ? `hearth-${entry.name}:${component.invocation}`
          : this.kind === 'pi'
            ? `skill:${component.invocation}`
            : pluginInvocation(entry.name, component.invocation),
    };
    let supported: boolean;
    try {
      supported = await available(call);
    } catch (error) {
      if (this.sessions.get(input.threadId) !== session)
        throw new HearthRuntimeError(
          'TURN_CANCELLED',
          'The plugin session changed before dispatch.',
        );
      // Only a definite unsupported discovery API is a compatibility signal; transport failures propagate.
      if (/method not found|unknown method|not implemented/i.test(String(error)))
        return fallback('discovery-unsupported');
      throw error;
    }
    if (this.sessions.get(input.threadId) !== session)
      throw new HearthRuntimeError('TURN_CANCELLED', 'The plugin session changed before dispatch.');
    if (!supported) return fallback('native-entry-unavailable');
    if (readFileSync(call.path, 'utf8') !== entry.markdown)
      throw new HearthRuntimeError(
        'PLUGIN_RESOURCE_CHANGED',
        'A native plugin resource was modified.',
      );
    // Policy may change while native discovery is in flight.
    for (const { entry } of entries)
      if (!this.registry.read(entry.id).enabled)
        throw new HearthRuntimeError('PLUGIN_DISABLED', 'Enable its plugin in Settings → Plugins.');
    console.info('[chat-plugin]', this.kind, 'native');
    return {
      input: {
        ...input,
        pluginCalls: undefined,
        input: `${this.kind === 'codex' ? '$' + call.name : '/' + call.command}${args ? ' ' + args : ''}`,
        ...(this.kind === 'opencode' ? { command: call.command } : {}),
      },
      ...(this.kind === 'codex' ? { skill: call } : {}),
    };
  }
}
