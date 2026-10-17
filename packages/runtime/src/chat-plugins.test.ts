import { describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ChatPlugins } from './chat-plugins.ts';
import { PluginRegistry } from './plugin-registry.ts';
import { HearthRuntimeError } from './errors.ts';
import type { ProviderKind, SendTurnInput } from '@hearth/contracts';

function fixture(kind: ProviderKind, unsupported = false) {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-chat-plugin-'));
  let disabled: string[] = [];
  const registry = new PluginRegistry(
    () => disabled,
    (ids) => {
      disabled = ids;
    },
  );
  const materialize = registry.materialize.bind(registry);
  registry.materialize = () => materialize(directory);
  const helper = new ChatPlugins(registry, kind, async (_registry, launch) => {
    if (unsupported) throw new HearthRuntimeError('PLUGIN_CLI_UNAVAILABLE', 'Old CLI');
    return launch;
  });
  const input = {
    threadId: 'thread',
    input: '/hearth-code-simplifier:code-simplifier focus on parser',
    pluginCalls: registry.calls('/hearth-code-simplifier:code-simplifier'),
    images: [{ mimeType: 'image/png', data: 'image' }],
  } as SendTurnInput;
  const prepare = () =>
    helper.prepare(
      input.threadId,
      {
        agent: kind,
        accountId: null,
        executable: kind,
        args: [],
        environment: {},
      },
      directory,
    );
  return {
    registry,
    helper,
    input,
    prepare,
    dispose: () => rmSync(directory, { recursive: true, force: true }),
  };
}

describe('native chat plugins', () => {
  test('normalizes native spellings without duplicating command text or parsing injected bodies', async () => {
    const f = fixture('pi');
    try {
      await f.prepare();
      for (const token of [
        '/hearth-code-simplifier:code-simplifier',
        '/hearth-code-simplifier:code-simplifier',
      ]) {
        const input: SendTurnInput = { ...f.input, input: `${token} src`, pluginCalls: [] };
        input.pluginCalls = f.helper.calls(input);
        expect(input.pluginCalls).toEqual(
          f.registry.calls('/hearth-code-simplifier:code-simplifier'),
        );
        const result = await f.helper.resolve(input, async () => true);
        expect(result.input.input).toBe('/skill:code-simplifier src');
      }
      expect(
        f.helper.calls({
          ...f.input,
          pluginCalls: [],
          input: 'Other Skill instructions mention /hearth-code-simplifier:code-simplifier',
        }),
      ).toEqual([]);
    } finally {
      f.dispose();
    }
  });
  for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
    test(`${kind} sends a native reference without duplicating instructions or losing attachments`, async () => {
      const f = fixture(kind);
      try {
        await f.prepare();
        const result = await f.helper.resolve(f.input, async () => true);
        expect(result.input.input).not.toContain('Establish the scope');
        expect(result.input.input).toContain('focus on parser');
        expect(result.input.images).toEqual(f.input.images);
        expect(result.input.pluginCalls).toBeUndefined();
        if (kind === 'codex') {
          expect(result.skill?.name).toBe('code-simplifier:code-simplifier');
          expect(result.skill?.path).toEndWith('/skills/code-simplifier/SKILL.md');
          expect(result.input.input).toStartWith('$code-simplifier:code-simplifier');
        } else {
          const command =
            kind === 'claude'
              ? 'hearth-code-simplifier:code-simplifier'
              : kind === 'pi'
                ? 'skill:code-simplifier'
                : 'hearth-code-simplifier:code-simplifier';
          expect(result.input.input).toBe(`/${command} focus on parser`);
          expect(result.input.command).toBe(kind === 'opencode' ? command : undefined);
        }
        // Plain turns must not probe discovery or add plugin instructions.
        const plain = { ...f.input, input: 'hello', pluginCalls: [] };
        expect(
          (
            await f.helper.resolve(plain, async () => {
              throw new Error('unexpected');
            })
          ).input,
        ).toBe(plain);
      } finally {
        f.dispose();
      }
    });
  }
  test('falls back before dispatch for unsupported CLI, absent registrations and missing native entries', async () => {
    for (const unsupported of [false, true]) {
      const f = fixture('codex', unsupported);
      try {
        const existing = await f.helper.resolve(f.input, async () => true);
        expect(existing.input.input).toContain(f.registry.read('hearth.code-simplifier').markdown);
        await f.prepare();
        const missing = await f.helper.resolve(f.input, async () => false);
        expect(missing.input.input).toContain('focus on parser');
        expect(missing.skill).toBeUndefined();
        expect(missing.input.images).toEqual(f.input.images);
      } finally {
        f.dispose();
      }
    }
  });
  test('only definite unsupported discovery falls back; transport failures never resubmit', async () => {
    const f = fixture('codex');
    try {
      await f.prepare();
      expect(
        (
          await f.helper.resolve(f.input, async () => {
            throw new Error('Method not found');
          })
        ).skill,
      ).toBeUndefined();
      await expect(
        f.helper.resolve(f.input, async () => {
          throw new Error('RPC timed out');
        }),
      ).rejects.toThrow('timed out');
      await expect(
        f.helper.resolve(f.input, async () => {
          throw new Error('Permission denied');
        }),
      ).rejects.toThrow('Permission');
    } finally {
      f.dispose();
    }
  });
  test('rechecks enablement after discovery and rejects modified snapshots', async () => {
    const f = fixture('pi');
    try {
      await f.prepare();
      await expect(
        f.helper.resolve(f.input, async () => {
          f.registry.setEnabled('hearth.code-simplifier', false);
          return true;
        }),
      ).rejects.toThrow('Enable its plugin');
      f.registry.setEnabled('hearth.code-simplifier', true);
      writeFileSync(
        join(f.registry.materialize(), 'code-simplifier/skills/code-simplifier/SKILL.md'),
        'changed',
      );
      await expect(f.helper.resolve(f.input, async () => true)).rejects.toThrow('modified');
    } finally {
      f.dispose();
    }
  });
  test('does not reuse registrations after session disposal and preserves complex messages through fallback', async () => {
    const f = fixture('claude');
    try {
      await f.prepare();
      const complex = {
        ...f.input,
        input: '/hearth-code-simplifier:code-simplifier /another-command',
      };
      const result = await f.helper.resolve(complex, async () => {
        throw new Error('must not probe');
      });
      expect(result.input.input).toContain(complex.input);
      expect(result.input.input).toContain('Establish the scope');
      f.helper.forget(f.input.threadId);
      expect((await f.helper.resolve(f.input, async () => true)).input.input).toContain(
        'Establish the scope',
      );
    } finally {
      f.dispose();
    }
  });
});

// Exercise the actual adapters' final transport shape, not only the common resolver.
import { CodexAdapter } from './providers/codex/index.ts';
import { ClaudeAdapter } from './providers/claude.ts';
import { OpenCodeAdapter } from './providers/opencode.ts';
import { PiAdapter } from './providers/pi.ts';
import { basename } from 'node:path';

function adapterFor(kind: ProviderKind): any {
  const config = { instanceId: kind, kind, displayName: kind, binaryPath: kind } as any;
  return kind === 'codex'
    ? new CodexAdapter(config)
    : kind === 'claude'
      ? new ClaudeAdapter(config)
      : kind === 'opencode'
        ? new OpenCodeAdapter(config)
        : new PiAdapter(config);
}

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${kind} blocks disabled public plugin invocations even without caller-supplied references`, async () => {
    const f = fixture(kind);
    try {
      await f.prepare();
      f.registry.setEnabled('hearth.code-simplifier', false);
      const adapter = adapterFor(kind);
      adapter.chatPlugins = f.helper;
      adapter.sessions.set(f.input.threadId, { session: { status: 'ready' } });
      const native = '/hearth-code-simplifier:code-simplifier';
      await expect(
        adapter.sendTurn({ ...f.input, input: native, pluginCalls: [] }),
      ).rejects.toThrow('Enable its plugin');
      expect(adapter.sessions.get(f.input.threadId).session.status).toBe('ready');
    } finally {
      f.dispose();
    }
  });
  for (const nativeAvailable of [true, false])
    test(`${kind} interrupt cancels pending discovery (native=${nativeAvailable}) and allows a later send`, async () => {
      const f = fixture(kind);
      try {
        await f.prepare();
        const adapter = adapterFor(kind);
        adapter.chatPlugins = f.helper;
        adapter.startUsagePolling = () => {};
        let entered!: () => void;
        let release!: () => void;
        const started = new Promise<void>((resolve) => {
          entered = resolve;
        });
        const pending = new Promise<void>((resolve) => {
          release = resolve;
        });
        const discover = async (result: any) => {
          entered();
          await pending;
          return result;
        };
        let sends = 0;
        const submit = () => {
          sends++;
          return { data: {}, turn: { id: 'later-turn' } };
        };
        const root = f.registry.materialize();
        const path = join(root, 'code-simplifier/skills/code-simplifier/SKILL.md');
        const context: any = {
          session: {
            threadId: f.input.threadId,
            cwd: root,
            runtimeMode: 'provider-default',
            status: 'ready',
            resumeCursor: { provider: kind, sessionId: 'native' },
          },
          providerThreadId: 'native',
          sessionId: 'native',
          extensionUi: new Map(),
        };
        if (kind === 'codex')
          context.client = {
            request: async (method: string) =>
              method === 'skills/list'
                ? discover({
                    data: [
                      {
                        skills: nativeAvailable
                          ? [
                              {
                                name: 'code-simplifier:code-simplifier',
                                path,
                                enabled: true,
                                pluginId: `code-simplifier@hearth-bundled-${basename(root).slice(0, 16)}`,
                              },
                            ]
                          : [],
                      },
                    ],
                  })
                : submit(),
          };
        else if (kind === 'claude') {
          context.queryRuntime = {
            supportedCommands: () =>
              discover(nativeAvailable ? [{ name: 'hearth-code-simplifier:code-simplifier' }] : []),
            interrupt: async () => {},
          };
          context.promptQueue = { push: submit };
        } else if (kind === 'opencode')
          context.client = {
            command: {
              list: () =>
                discover({
                  data: nativeAvailable ? [{ name: 'hearth-code-simplifier:code-simplifier' }] : [],
                }),
            },
            session: {
              abort: async () => {},
              command: async () => submit(),
              promptAsync: async () => submit(),
            },
          };
        else
          context.cliSession = {
            resources: () =>
              discover({
                skills: {
                  skills: nativeAvailable ? [{ name: 'code-simplifier', filePath: path }] : [],
                },
              }),
            abort: async () => {},
            prompt: () => {
              submit();
              return new Promise(() => {});
            },
          };
        adapter.sessions.set(f.input.threadId, context);
        const sending = adapter.sendTurn(f.input);
        void sending.catch(() => undefined);
        await started;
        await adapter.interruptTurn({ threadId: f.input.threadId });
        release();
        await expect(sending).rejects.toThrow('cancelled before it started');
        expect(sends).toBe(0);
        expect(context.session.status).toBe('ready');
        await adapter.sendTurn(f.input);
        expect(sends).toBe(1);
      } finally {
        f.dispose();
      }
    });
}

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${kind} dispatches the selected native plugin through its normal turn transport`, async () => {
    const f = fixture(kind);
    try {
      await f.prepare();
      const config = { instanceId: kind, kind, displayName: kind, binaryPath: kind } as any;
      const adapter =
        kind === 'codex'
          ? new CodexAdapter(config)
          : kind === 'claude'
            ? new ClaudeAdapter(config)
            : kind === 'opencode'
              ? new OpenCodeAdapter(config)
              : new PiAdapter(config);
      const internal = adapter as any;
      adapter.chatPlugins = f.helper;
      const root = f.registry.materialize();
      const path = join(root, 'code-simplifier/skills/code-simplifier/SKILL.md');
      let dispatched: any;
      let calls = 0;
      const session = {
        threadId: f.input.threadId,
        cwd: root,
        runtimeMode: 'provider-default',
        status: 'ready',
        resumeCursor: { provider: kind, sessionId: 'native' },
      };
      if (kind === 'codex')
        internal.sessions.set(f.input.threadId, {
          session,
          providerThreadId: 'native',
          client: {
            request: async (method: string, params: any) => {
              if (method === 'skills/list')
                return {
                  data: [
                    {
                      skills: [
                        {
                          name: 'code-simplifier:code-simplifier',
                          path,
                          enabled: true,
                          pluginId: `code-simplifier@hearth-bundled-${basename(root).slice(0, 16)}`,
                        },
                      ],
                    },
                  ],
                };
              expect(method).toBe('turn/start');
              calls++;
              dispatched = params;
              return { turn: { id: 'native-turn' } };
            },
          },
        });
      else if (kind === 'claude')
        internal.sessions.set(f.input.threadId, {
          session,
          queryRuntime: {
            supportedCommands: async () => [{ name: 'hearth-code-simplifier:code-simplifier' }],
          },
          promptQueue: {
            push: (request: any) => {
              calls++;
              dispatched = request;
            },
          },
        });
      else if (kind === 'opencode')
        internal.sessions.set(f.input.threadId, {
          session,
          sessionId: 'native',
          client: {
            command: {
              list: async () => ({ data: [{ name: 'hearth-code-simplifier:code-simplifier' }] }),
            },
            session: {
              command: async (request: any) => {
                calls++;
                dispatched = request;
                return { data: {} };
              },
            },
          },
        });
      else {
        internal.startUsagePolling = () => {};
        internal.sessions.set(f.input.threadId, {
          session,
          cliSession: {
            sessionId: 'native',
            resources: async () => ({
              skills: { skills: [{ name: 'code-simplifier', filePath: path }] },
            }),
            prompt: (text: string, options: any) => {
              calls++;
              dispatched = { text, options };
              return new Promise(() => {});
            },
          },
        });
      }
      await adapter.sendTurn(f.input);
      expect(calls).toBe(1);
      expect(JSON.stringify(dispatched)).not.toContain('Establish the scope');
      if (kind === 'codex') {
        expect(dispatched.input).toContainEqual({
          type: 'skill',
          name: 'code-simplifier:code-simplifier',
          path,
        });
        expect(dispatched.input).toContainEqual({
          type: 'image',
          url: 'data:image/png;base64,image',
        });
      } else if (kind === 'claude') {
        expect(dispatched.message.content[0].text).toBe(
          '/hearth-code-simplifier:code-simplifier focus on parser',
        );
        expect(dispatched.message.content[1].source.data).toBe('image');
      } else if (kind === 'opencode') {
        expect(dispatched.command).toBe('hearth-code-simplifier:code-simplifier');
        expect(dispatched.arguments).toBe('focus on parser');
        expect(dispatched.parts[0].url).toBe('data:image/png;base64,image');
      } else {
        expect(dispatched.text).toBe('/skill:code-simplifier focus on parser');
        expect(dispatched.options.images[0].data).toBe('image');
      }
    } finally {
      f.dispose();
    }
  });
}

test('stopping the session during native discovery prevents dispatch', async () => {
  const f = fixture('claude');
  try {
    await f.prepare();
    await expect(
      f.helper.resolve(f.input, async () => {
        f.helper.forget(f.input.threadId);
        return true;
      }),
    ).rejects.toThrow('session changed');
    await f.prepare();
    await expect(
      f.helper.resolve(f.input, async () => {
        f.helper.forget(f.input.threadId);
        throw new Error('Method not found');
      }),
    ).rejects.toThrow('session changed');
  } finally {
    f.dispose();
  }
});

test('OpenCode shared Agent MCP preserves its tool mask through pre-dispatch fallback', async () => {
  const f = fixture('opencode');
  try {
    await f.prepare();
    const adapter = new OpenCodeAdapter({
      kind: 'opencode',
      instanceId: 'opencode',
      binaryPath: 'opencode',
    } as any) as any;
    adapter.chatPlugins = f.helper;
    adapter.agentToolSelection = () => ({ other_chat: false, current_chat: true });
    let request: any;
    adapter.sessions.set(f.input.threadId, {
      session: {
        threadId: f.input.threadId,
        cwd: '/',
        runtimeMode: 'provider-default',
        status: 'ready',
      },
      sessionId: 'native',
      sharedAgentMcp: true,
      client: {
        session: {
          command: () => {
            throw new Error('must not dispatch command');
          },
          promptAsync: async (value: any) => {
            request = value;
          },
        },
      },
    });
    await adapter.sendTurn(f.input);
    expect(request.tools).toEqual({ other_chat: false, current_chat: true });
    expect(request.parts[0].text).toContain(f.registry.read('hearth.code-simplifier').markdown);
    expect(request.parts[1].url).toBe('data:image/png;base64,image');
  } finally {
    f.dispose();
  }
});

for (const extra of ['none', 'plugin', 'audit']) {
  const withPlugin = extra === 'plugin';
  test(`OpenCode expands only the resolved leading Skill with shared Agent isolation: ${extra}`, async () => {
    const f = fixture('opencode');
    try {
      await f.prepare();
      const adapter = new OpenCodeAdapter({
        kind: 'opencode',
        instanceId: 'opencode',
        binaryPath: 'opencode',
      } as any) as any;
      adapter.chatPlugins = f.helper;
      adapter.agentToolSelection = () => ({ other_chat: false, current_chat: true });
      let request: any;
      let commands = 0;
      adapter.sessions.set(f.input.threadId, {
        session: {
          threadId: f.input.threadId,
          cwd: '/',
          runtimeMode: 'provider-default',
          status: 'ready',
        },
        sessionId: 'native',
        sharedAgentMcp: true,
        client: {
          command: {
            list: async () => ({
              data: [
                { name: 'beui', source: 'skill', template: 'Build the UI using beUI.' },
                { name: 'audit', source: 'skill', template: 'Audit native instructions.' },
                {
                  name: 'code-simplifier',
                  source: 'skill',
                  template: 'Unrelated same-name instructions.',
                },
              ],
            }),
          },
          session: {
            command: async () => {
              commands++;
              return { data: {} };
            },
            promptAsync: async (value: any) => {
              request = value;
            },
          },
        },
      });
      const input = {
        ...f.input,
        command: 'beui',
        input: `/beui ${withPlugin ? '/hearth-code-simplifier:code-simplifier ' : extra === 'audit' ? '/audit ' : ''}focus on parser`,
        pluginCalls: withPlugin ? f.input.pluginCalls : undefined,
      };
      await adapter.sendTurn(input);
      expect(commands).toBe(0);
      expect(request.parts[0].text).not.toContain('Unrelated same-name instructions.');
      expect(request.tools).toEqual({ other_chat: false, current_chat: true });
      expect(request.parts[0].text).toContain('Build the UI using beUI.');
      expect(request.parts[0].text).toContain('focus on parser');
      if (extra === 'audit')
        expect(request.parts[0].text).not.toContain('Audit native instructions.');
      if (withPlugin)
        expect(
          request.parts[0].text.split(f.registry.read('hearth.code-simplifier').markdown),
        ).toHaveLength(2);
      expect(request.parts[1].url).toBe('data:image/png;base64,image');
    } finally {
      f.dispose();
    }
  });
}
