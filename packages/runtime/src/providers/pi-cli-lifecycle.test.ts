import { expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import {
  ProviderInstanceConfigSchema,
  ThreadIdSchema,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';
import { PiAdapter, resolvePiSessionDirectory } from './pi.ts';
import { resolvePiInstallation } from './pi-installation.ts';

async function until(condition: () => boolean, timeout = 15_000) {
  const deadline = Date.now() + timeout;
  while (!condition()) {
    if (Date.now() > deadline) throw new Error('Pi lifecycle test timed out.');
    await Bun.sleep(20);
  }
}

async function fixture() {
  const root = await mkdtemp(join(tmpdir(), 'hearth-pi-lifecycle-'));
  const agentDir = join(root, 'agent');
  await mkdir(join(agentDir, 'extensions'), { recursive: true });
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'pi',
    kind: 'pi',
    displayName: 'Pi',
    enabled: true,
    binaryPath: process.env.HEARTH_TEST_PI!,
    agentDir,
  });
  return { root, agentDir, config };
}

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Pi Stop cancels a send waiting for startup UI and allows a later explicit send',
  async () => {
    const { root, agentDir, config } = await fixture();
    const installation = await resolvePiInstallation(config.binaryPath, process.env);
    const ai = pathToFileURL(
      join(installation, 'node_modules/@earendil-works/pi-ai/dist/index.js'),
    ).href;
    const marker = join(root, 'executed-prompt');
    await writeFile(
      join(agentDir, 'extensions', 'startup.ts'),
      `
import { fauxProvider, fauxAssistantMessage } from ${JSON.stringify(ai)};
import { writeFileSync } from 'node:fs';
export default function(pi) {
  const faux = fauxProvider({ provider: 'cancel-startup', models: [{ id: 'one' }] });
  pi.registerProvider(faux.provider);
  pi.on('session_start', async (_, ctx) => { await ctx.ui.confirm('Startup', 'Continue?'); });
  pi.on('before_agent_start', event => {
    writeFileSync(${JSON.stringify(marker)}, event.prompt);
    faux.setResponses([fauxAssistantMessage('Reply')]);
  });
}
`,
    );
    const adapter = new PiAdapter(config);
    const threadId = ThreadIdSchema.parse('cancel-startup');
    const events: ProviderRuntimeEvent[] = [];
    (adapter as any).queue.push = (event: ProviderRuntimeEvent) => events.push(event);
    try {
      const session = await adapter.startSession({
        threadId,
        providerInstanceId: config.instanceId,
        cwd: root,
        runtimeMode: 'provider-default',
      });
      expect(events.some((event) => event.type === 'pi.extensionUi.requested')).toBe(true);
      const modelSelection = { instanceId: config.instanceId, model: 'cancel-startup/one' };
      const sending = adapter.sendTurn({ threadId, input: 'Cancelled input', modelSelection });
      const outcome = sending.then(
        () => undefined,
        (error) => error,
      );
      await adapter.interruptTurn({ threadId });
      expect(await outcome).toMatchObject({ code: 'TURN_CANCELLED' });
      expect(events.some((event) => event.type === 'turn.started')).toBe(false);
      await expect(readFile(marker)).rejects.toThrow();
      const later = await adapter.sendTurn({ threadId, input: 'Explicit retry', modelSelection });
      await until(() =>
        events.some((event) => event.type === 'turn.completed' && event.turnId === later.turnId),
      );
      expect(await readFile(marker, 'utf8')).toBe('Explicit retry');
      if (session.resumeCursor?.provider !== 'pi') throw new Error('Missing Pi cursor.');
      const history = await adapter.readHistory(
        {
          nativeSessionId: session.resumeCursor.sessionId!,
          title: 'Retry',
          locator: session.resumeCursor.sessionFile,
          createdAt: session.createdAt,
          updatedAt: session.updatedAt,
        },
        root,
      );
      expect(
        history.messages
          .filter((message) => message.role === 'user')
          .map((message) => message.content),
      ).toEqual(['Explicit retry']);
    } finally {
      await adapter.dispose();
      await rm(root, { recursive: true, force: true });
    }
  },
  15_000,
);

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Pi reads chunked image history and discovers extension Skills without running startup dialogs',
  async () => {
    const { root, agentDir, config } = await fixture();
    const adapter = new PiAdapter(config);
    try {
      const marker = join(root, 'startup-ran');
      const skill = join(root, 'discovered-skill');
      await mkdir(skill);
      await writeFile(
        join(skill, 'SKILL.md'),
        '---\nname: discovered-skill\ndescription: Extension discovery\n---\nInstructions\n',
      );
      await writeFile(
        join(agentDir, 'extensions', 'startup.ts'),
        `
import { writeFileSync } from 'node:fs';
export default function(pi) {
  pi.on('session_start', async (_, ctx) => {
    writeFileSync(${JSON.stringify(marker)}, 'started');
    await ctx.ui.confirm('Startup', 'Continue?');
  });
  pi.on('resources_discover', () => ({ skillPaths: [${JSON.stringify(skill)}] }));
}
`,
      );
      const sessionDir = resolvePiSessionDirectory(root, agentDir);
      await mkdir(sessionDir, { recursive: true });
      const file = join(sessionDir, 'history.jsonl');
      const timestamp = new Date().toISOString();
      const image = 'A'.repeat(12 * 1024 * 1024);
      const rows = [
        { type: 'session', version: 3, id: 'large-history', timestamp, cwd: root },
        ...Array.from({ length: 3 }, (_, index) => ({
          type: 'message',
          id: `entry-${index}`,
          parentId: index ? `entry-${index - 1}` : null,
          timestamp,
          message: {
            role: 'user',
            timestamp: Date.now() + index,
            content: [
              { type: 'text', text: `图片 ${index} 😀` },
              { type: 'image', data: image, mimeType: 'image/png' },
            ],
          },
        })),
      ];
      await writeFile(file, rows.map((row) => JSON.stringify(row)).join('\n') + '\n');
      const fingerprint = async () =>
        createHash('sha256')
          .update(await readFile(file))
          .digest('hex');
      const original = await fingerprint();
      expect((await adapter.listHistory(root)).map((session) => session.nativeSessionId)).toContain(
        'large-history',
      );
      const history = await adapter.readHistory(
        {
          nativeSessionId: 'large-history',
          title: 'Large history',
          locator: file,
          createdAt: timestamp,
          updatedAt: timestamp,
        },
        root,
      );
      expect(history.messages.map((message) => message.content)).toEqual([
        '图片 0 😀',
        '图片 1 😀',
        '图片 2 😀',
      ]);
      expect(history.messages.map((message) => message.images?.[0]?.data.length)).toEqual([
        image.length,
        image.length,
        image.length,
      ]);
      expect(await fingerprint()).toBe(original);
      const skills = await adapter.discoverSkills(new AbortController().signal, {
        cwd: root,
        includeProject: true,
        forceReload: true,
      });
      expect(skills.map((skill) => skill.name)).toContain('discovered-skill');
      await expect(readFile(marker)).rejects.toThrow();
    } finally {
      await adapter.dispose();
      await rm(root, { recursive: true, force: true });
    }
  },
  30_000,
);

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Pi routes fork dialogs through the source Chat, preserves cancellation and refreshes models after startup, fork and delayed reload',
  async () => {
    const { root, agentDir, config } = await fixture();
    const installation = await resolvePiInstallation(config.binaryPath, process.env);
    const ai = pathToFileURL(
      join(installation, 'node_modules/@earendil-works/pi-ai/dist/index.js'),
    ).href;
    await writeFile(
      join(agentDir, 'extensions', 'interactive.ts'),
      `
import { fauxProvider, fauxAssistantMessage } from ${JSON.stringify(ai)};
export default function(pi) {
  const faux = fauxProvider({ provider: 'after-startup', models: [{ id: 'one' }] });
  const forkFaux = fauxProvider({ provider: 'after-fork', models: [{ id: 'one' }] });
  pi.on('session_start', async (event, ctx) => {
    await ctx.ui.confirm(event.reason, 'Continue?');
    pi.registerProvider(faux.provider);
    if (event.reason === 'fork') pi.registerProvider(forkFaux.provider);
  });
  pi.on('before_agent_start', () => {
    faux.setResponses([fauxAssistantMessage('Reply')]);
    forkFaux.setResponses([fauxAssistantMessage('Fork reply')]);
  });
  pi.on('session_before_fork', async (_, ctx) => {
    if (!await ctx.ui.confirm('before-fork', 'Continue?')) return { cancel: true };
  });
}
`,
    );
    const adapter = new PiAdapter(config);
    const source = ThreadIdSchema.parse('source');
    const target = ThreadIdSchema.parse('target');
    const cancelledTarget = ThreadIdSchema.parse('cancelled-target');
    const events: ProviderRuntimeEvent[] = [];
    let acceptFork = true;
    let reloadTimer: ReturnType<typeof setTimeout> | undefined;
    (adapter as any).queue.push = (event: ProviderRuntimeEvent) => {
      events.push(event);
      if (event.type !== 'pi.extensionUi.requested') return;
      const respond = () =>
        adapter.respondExtensionUi({
          threadId: event.threadId!,
          requestId: event.requestId!,
          value: event.payload.title === 'before-fork' ? acceptFork : true,
        });
      if (event.payload.title === 'reload') reloadTimer = setTimeout(respond, 31_000);
      else queueMicrotask(respond);
    };
    try {
      const session = await adapter.startSession({
        threadId: source,
        providerInstanceId: config.instanceId,
        cwd: root,
        runtimeMode: 'provider-default',
      });
      // This model is registered only after the startup dialog has been answered.
      await adapter.setModel({ threadId: source, model: 'after-startup/one' });
      const turn = await adapter.sendTurn({ threadId: source, input: 'Seed history' });
      await until(() =>
        events.some((event) => event.type === 'turn.completed' && event.turnId === turn.turnId),
      );
      await until(() => events.some((event) => event.type === 'message.user.bound'));
      const entryId = events.find((event) => event.type === 'message.user.bound')!.providerRefs!
        .entryId!;
      const file = session.resumeCursor!.provider === 'pi' ? session.resumeCursor!.sessionFile : '';
      const sourceContents = await readFile(file!, 'utf8');
      let start = events.length;
      const child = await adapter.forkContext({
        threadId: source,
        targetThreadId: target,
        entryId,
        position: 'at',
      });
      const dialogs = events
        .slice(start)
        .filter((event) => event.type === 'pi.extensionUi.requested');
      expect(dialogs.map((event) => event.payload.title)).toEqual([
        'startup',
        'before-fork',
        'fork',
      ]);
      expect(dialogs.every((event) => event.threadId === source)).toBe(true);
      expect(adapter.hasSession(target)).toBe(true);
      expect(child.resumeCursor).not.toEqual(session.resumeCursor);
      expect(await readFile(file!, 'utf8')).toBe(sourceContents);
      // The target registers this model only during its fork startup hook.
      await adapter.setModel({ threadId: target, model: 'after-fork/one' });
      const childTurn = await adapter.sendTurn({
        threadId: target,
        input: 'Continue fork',
        modelSelection: { instanceId: config.instanceId, model: 'after-fork/one' },
      });
      await until(() =>
        events.some(
          (event) => event.type === 'turn.completed' && event.turnId === childTurn.turnId,
        ),
      );
      expect(await readFile(file!, 'utf8')).toBe(sourceContents);
      acceptFork = false;
      start = events.length;
      await expect(
        adapter.forkContext({
          threadId: source,
          targetThreadId: cancelledTarget,
          entryId,
          position: 'at',
        }),
      ).rejects.toThrow('cancelled');
      expect(
        events
          .slice(start)
          .filter((event) => event.type === 'pi.extensionUi.requested')
          .map((event) => event.payload.title),
      ).toEqual(['startup', 'before-fork']);
      expect(adapter.hasSession(cancelledTarget)).toBe(false);
      expect(await readFile(file!, 'utf8')).toBe(sourceContents);
      await adapter.reloadResources(source);
      await adapter.setModel({ threadId: source, model: 'after-startup/one' });
      expect(events.some((event) => event.type === 'pi.resources.updated')).toBe(true);
    } finally {
      clearTimeout(reloadTimer);
      await adapter.dispose();
      await rm(root, { recursive: true, force: true });
    }
  },
  60_000,
);
