import { afterEach, expect, jest, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { RuntimeClient } from '../src/main/runtime-client';

function fixture() {
  const listeners = new Map<string, (event: any) => void>();
  let request: any;
  const client = new RuntimeClient({
    on: (name: string, listener: (event: any) => void) => listeners.set(name, listener),
    start: () => {},
    close: () => {},
    postMessage: (message: any) => {
      request = message;
    },
  } as never);
  return {
    client,
    disconnect: () => listeners.get('close')!({}),
    reply: (result: unknown) =>
      listeners.get('message')!({ data: { kind: 'response', id: request.id, ok: true, result } }),
  };
}
afterEach(() => jest.useRealTimers());

test('Runtime-bounded Fetch all preserves partial results beyond the former RPC deadline', async () => {
  jest.useFakeTimers();
  const f = fixture();
  try {
    let settled = false;
    const pending = f.client.request(
      'git.remote',
      { workspaceId: WorkspaceIdSchema.parse('remote'), action: 'fetch-all' },
      null,
    );
    void pending.then(
      () => {
        settled = true;
      },
      () => {
        settled = true;
      },
    );
    jest.advanceTimersByTime(240_000);
    await Promise.resolve();
    expect(settled).toBe(false);
    const result = {
      status: {
        branch: 'main',
        head: 'abc',
        upstream: null,
        ahead: 0,
        behind: 0,
        operation: 'none',
        entries: [],
      },
      remoteResults: [{ remote: 'offline', error: 'Timed out' }, { remote: 'backup' }],
    };
    f.reply(result);
    expect(await pending).toEqual(result);
  } finally {
    f.client.close();
  }
});

test('Runtime-bounded requests still fail promptly when Runtime disconnects', async () => {
  const f = fixture();
  const pending = f.client.request(
    'git.remote',
    { workspaceId: WorkspaceIdSchema.parse('remote'), action: 'fetch-all' },
    null,
  );
  f.disconnect();
  await expect(pending).rejects.toThrow('connection closed');
  f.client.close();
});
