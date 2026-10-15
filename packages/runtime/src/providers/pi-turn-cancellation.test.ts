import { expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema, ThreadIdSchema } from '@hearth/contracts';
import { PiAdapter } from './pi.ts';

for (const phase of ['startup', 'model', 'thinking'] as const) {
  test(`Pi cancels a send waiting for ${phase} without preventing a later send`, async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: 'pi',
    });
    const adapter = new PiAdapter(config) as any;
    const threadId = ThreadIdSchema.parse('preparing');
    const events: any[] = [];
    const calls: string[] = [];
    let entered!: () => void;
    let release!: () => void;
    const waiting = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const pending = new Promise<void>((resolve) => {
      release = resolve;
    });
    let firstWait = true;
    const prepare = async (step: string) => {
      calls.push(step);
      if (step === phase && firstWait) {
        firstWait = false;
        entered();
        await pending;
      }
    };
    const model = { provider: 'test', id: 'one' };
    adapter.sessions.set(threadId, {
      session: {
        threadId,
        providerInstanceId: config.instanceId,
        provider: 'pi',
        runtimeMode: 'provider-default',
        status: 'ready',
      },
      cliSession: {
        sessionId: 'native',
        ready: () => prepare('startup'),
        modelRuntime: { getModel: () => model },
        setModel: () => prepare('model'),
        setThinkingLevel: () => prepare('thinking'),
        abort: async () => {
          calls.push('abort');
        },
        prompt: async () => {
          calls.push('prompt');
          return { disposition: 'started' };
        },
      },
      extensionUi: new Map(),
      sendGeneration: 0,
      usagePollGeneration: 0,
    });
    adapter.queue.push = (event: any) => events.push(event);
    const input = {
      threadId,
      input: 'Send',
      modelSelection: {
        instanceId: config.instanceId,
        model: 'test/one',
        options: { reasoningEffort: 'high' },
      },
    };
    const sending = adapter.sendTurn(input);
    const outcome = sending.then(
      () => undefined,
      (error: unknown) => error,
    );
    await waiting;
    await adapter.interruptTurn({ threadId });
    expect(calls).not.toContain('prompt');
    expect(events.some((event) => event.type === 'turn.started')).toBe(false);
    // A newer send may reset per-turn abort flags before the old await resumes.
    const later = await adapter.sendTurn(input);
    release();
    expect(await outcome).toMatchObject({ code: 'TURN_CANCELLED' });
    expect(later.turnId).toBeDefined();
    expect(calls.filter((call) => call === 'prompt')).toHaveLength(1);
    expect(
      events.filter((event) => event.type === 'turn.started').map((event) => event.turnId),
    ).toEqual([later.turnId]);
    adapter.stopUsagePolling(adapter.sessions.get(threadId));
  });
}

test('Pi session shutdown invalidates a send even before its disposal finishes', async () => {
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'pi',
    kind: 'pi',
    displayName: 'Pi',
    enabled: true,
    binaryPath: 'pi',
  });
  const adapter = new PiAdapter(config) as any;
  const threadId = ThreadIdSchema.parse('closing');
  let ready!: () => void;
  let disposed!: () => void;
  let prompted = false;
  adapter.sessions.set(threadId, {
    session: { threadId, runtimeMode: 'provider-default' },
    cliSession: {
      ready: () =>
        new Promise<void>((resolve) => {
          ready = resolve;
        }),
      prompt: async () => {
        prompted = true;
      },
    },
    sessionRuntime: {
      dispose: () =>
        new Promise<void>((resolve) => {
          disposed = resolve;
        }),
    },
    unsubscribe() {},
    extensionUi: new Map(),
    sendGeneration: 0,
    usagePollGeneration: 0,
  });
  const sending = adapter.sendTurn({ threadId, input: 'Do not dispatch' });
  const outcome = sending.then(
    () => undefined,
    (error: unknown) => error,
  );
  const stopping = adapter.stopSession(threadId);
  ready();
  expect(await outcome).toMatchObject({ code: 'TURN_CANCELLED' });
  expect(prompted).toBe(false);
  disposed();
  await stopping;
});
