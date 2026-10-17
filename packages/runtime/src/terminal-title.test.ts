import { expect, test } from 'bun:test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeInstanceIdSchema, TerminalSessionSchema } from '@hearth/contracts';
import type { AgentHookUpdate } from './agent-session-bridge.ts';
import { TerminalManager } from './terminal-manager.ts';

async function fixture(
  state?: 'pending' | 'consumed',
  read: () => Promise<string> = async () => 'Generated',
) {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-terminal-title-'));
  let listener!: (event: AgentHookUpdate) => void;
  let reads = 0;
  let persisted: any;
  const manager = new TerminalManager(
    RuntimeInstanceIdSchema.parse('runtime'),
    {
      listWorkspaceSessions: () => [],
      getTerminalAgentRecovery: () => persisted,
      saveTerminalAgentRecovery: (record: unknown) => {
        persisted = record;
      },
    } as never,
    { publish() {} } as never,
    {} as never,
    directory,
    {
      onUpdate: (callback: typeof listener) => {
        listener = callback;
      },
      resolveSessionTitle: async () => {
        reads++;
        return { title: { title: await read(), source: 'native' } };
      },
    } as never,
    () => {
      throw new Error('Unexpected launch');
    },
  );
  const internal = manager as any;
  const session = TerminalSessionSchema.parse({
    id: 'terminal',
    runtimeInstanceId: 'runtime',
    workspaceId: 'workspace',
    tabId: 'tab',
    paneId: 'pane',
    target: { kind: 'local' },
    state: 'running',
    cols: 80,
    rows: 24,
    cwd: directory,
    createdAt: new Date(0).toISOString(),
    agent: {
      kind: 'codex',
      activity: 'idle',
      generation: 1,
      statusSequence: 1,
      providerSessionId: 'native',
      titleReadState: state,
      updatedAt: new Date(0).toISOString(),
    },
  });
  persisted = {
    providerSessionId: 'native',
    agentKind: 'codex',
    metadata: { titleReadState: state },
  };
  const managed = {
    session,
    bridgeToken: 'token',
    shellName: 'zsh',
    process: { commandMarkers: true },
    agentTitleRefreshGeneration: 0,
    agentTitleRefreshPending: false,
  };
  internal.sessions.set(session.id, managed);
  return {
    get reads() {
      return reads;
    },
    get state() {
      return managed.session.agent!;
    },
    get persisted() {
      return persisted;
    },
    update(event: Partial<AgentHookUpdate>) {
      listener({
        token: 'token',
        kind: 'codex',
        activity: 'working',
        ended: false,
        providerSessionId: 'native',
        ...event,
      });
    },
    async settle() {
      await new Promise((resolve) => setTimeout(resolve, 0));
    },
    async close() {
      internal.sessions.clear();
      await manager.closeAll();
      await rm(directory, { recursive: true, force: true });
    },
  };
}

test('Terminal reads once after an observed prompt completes, never for ordinary hooks or later turns', async () => {
  const f = await fixture();
  try {
    f.update({ activity: 'done' });
    f.update({ userSubmitted: true, chatTitle: 'First prompt', chatTitleSource: 'prompt' });
    f.update({ activity: 'working', toolName: 'Read' });
    expect(f.reads).toBe(0);
    f.update({ activity: 'done' });
    f.update({ activity: 'done' });
    await f.settle();
    expect(f.reads).toBe(1);
    expect(f.state.chatTitle).toBe('Generated');
    expect(f.persisted.metadata.titleReadState).toBe('consumed');
    f.update({ userSubmitted: true });
    f.update({ activity: 'done' });
    expect(f.reads).toBe(1);
  } finally {
    await f.close();
  }
});

test.each(['failed', 'interrupted', 'native', 'replay', 'recovered'])(
  'Terminal skips first-title I/O for %s',
  async (kind) => {
    const f = await fixture(kind === 'recovered' ? 'consumed' : undefined);
    try {
      f.update({
        userSubmitted: true,
        ...(kind === 'replay' ? { replayed: true } : {}),
        ...(kind === 'native' ? { chatTitle: 'Already named', chatTitleSource: 'native' } : {}),
      });
      f.update({
        activity: kind === 'failed' ? 'failed' : kind === 'interrupted' ? 'interrupted' : 'done',
      });
      await f.settle();
      expect(f.reads).toBe(0);
    } finally {
      await f.close();
    }
  },
);

test('a pending old-session read neither overwrites nor blocks a replacement session', async () => {
  const replies: Array<(title: string) => void> = [];
  const f = await fixture(undefined, () => new Promise((resolve) => replies.push(resolve)));
  try {
    f.update({ userSubmitted: true });
    f.update({ activity: 'done' });
    f.update({ providerSessionId: 'replacement', userSubmitted: true });
    f.update({ providerSessionId: 'replacement', activity: 'done' });
    expect(f.reads).toBe(2);
    replies[0]!('Old');
    await f.settle();
    expect(f.state.chatTitle).not.toBe('Old');
    replies[1]!('Current');
    await f.settle();
    expect(f.state.chatTitle).toBe('Current');
  } finally {
    await f.close();
  }
});
