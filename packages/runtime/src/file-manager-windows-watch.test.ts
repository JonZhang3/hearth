import { expect, test } from 'bun:test';
import { existsSync } from 'node:fs';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeInstanceIdSchema, WorkspaceIdSchema } from '@hearth/contracts';
import { RuntimeEventBus } from './event-bus';
import { FileManager } from './file-manager';
import type { RuntimeStorage } from './storage';

const mode = process.env.HEARTH_WATCHMAN_REGRESSION_MODE;
if (!mode) {
  test.skipIf(process.platform !== 'win32')(
    'Windows workspace monitoring skips native Watchman console discovery',
    async () => {
      // Parcel caches backend availability. Use fresh processes for the positive control
      // and the actual FileManager so the control cannot hide an accidental probe.
      for (const variant of ['control', 'file-manager']) {
        const child = Bun.spawn([process.execPath, 'test', import.meta.path], {
          env: { ...process.env, HEARTH_WATCHMAN_REGRESSION_MODE: variant },
          stdout: 'pipe',
          stderr: 'pipe',
        });
        const [code, stdout, stderr] = await Promise.all([
          child.exited,
          new Response(child.stdout).text(),
          new Response(child.stderr).text(),
        ]);
        expect(code, `${variant}: ${stdout}\n${stderr}`).toBe(0);
      }
    },
    20_000,
  );
} else {
  test(`${mode}: native Windows file watching without a console probe`, async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-watchman-regression-'));
    const bin = join(root, 'bin');
    const workspace = join(root, 'workspace');
    const marker = join(root, 'watchman-called');
    await mkdir(bin);
    await mkdir(workspace);
    await writeFile(
      join(bin, 'watchman.cmd'),
      '@echo off\r\necho probed>"%HEARTH_WATCHMAN_PROBE_MARKER%"\r\nexit /b 1\r\n',
    );
    const previousPath = process.env.PATH;
    const previousMarker = process.env.HEARTH_WATCHMAN_PROBE_MARKER;
    process.env.PATH = `${bin};${previousPath ?? ''}`;
    process.env.HEARTH_WATCHMAN_PROBE_MARKER = marker;
    let close: (() => Promise<unknown>) | undefined;
    try {
      if (mode === 'control') {
        const { subscribe } = await import('@parcel/watcher');
        const subscription = await subscribe(workspace, () => {});
        close = () => subscription.unsubscribe();
        expect(
          existsSync(marker),
          'the sentinel must detect Parcel default backend discovery',
        ).toBe(true);
      } else {
        const workspaceId = WorkspaceIdSchema.parse('watcher-regression');
        const storage = {
          getLocalProjectBinding: () => ({ projectId: 'watcher-project', host: { kind: 'local' } }),
          getWorkspace: () => ({
            path: workspace,
            projectId: 'watcher-project',
            availability: 'available',
          }),
        } as unknown as RuntimeStorage;
        const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('watcher-runtime'));
        const manager = new FileManager(storage, events);
        close = async () => {
          await manager.close();
          events.close();
        };
        const iterator = events.subscribe()[Symbol.asyncIterator]();
        await writeFile(join(workspace, 'watched.txt'), 'before watching');
        await manager.watch(workspaceId);
        expect(
          existsSync(marker),
          'workspace watching must bypass native _popen Watchman discovery',
        ).toBe(false);
        await writeFile(join(workspace, 'watched.txt'), 'native watcher still works');
        const result = await Promise.race([
          iterator.next(),
          new Promise<never>((_resolve, reject) =>
            setTimeout(() => reject(new Error('Native file event timed out')), 5_000),
          ),
        ]);
        expect(result.value?.event).toMatchObject({
          type: 'files.changed',
          workspaceId,
          changes: expect.arrayContaining([
            expect.objectContaining({ relativePath: 'watched.txt', change: 'changed' }),
          ]),
        });
        expect(existsSync(marker)).toBe(false);
      }
    } finally {
      await close?.();
      if (previousPath === undefined) delete process.env.PATH;
      else process.env.PATH = previousPath;
      if (previousMarker === undefined) delete process.env.HEARTH_WATCHMAN_PROBE_MARKER;
      else process.env.HEARTH_WATCHMAN_PROBE_MARKER = previousMarker;
      if (!root.startsWith(join(tmpdir(), 'hearth-watchman-regression-')))
        throw new Error('Unexpected temporary watcher directory');
      await rm(root, { recursive: true, force: true });
    }
  });
}
