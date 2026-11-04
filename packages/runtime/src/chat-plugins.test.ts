import type { ProviderKind } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ChatPlugins } from './chat-plugins.ts';
import { PluginRegistry } from './plugin-registry.ts';
import { HearthRuntimeError } from './errors.ts';
import type { SendTurnInput } from '@hearth/contracts';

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
