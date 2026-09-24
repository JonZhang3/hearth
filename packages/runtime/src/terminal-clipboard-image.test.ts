import { expect, test } from 'bun:test';
import { readFile, rm } from 'node:fs/promises';
import { dirname } from 'node:path';
import type { TerminalClipboardImageParams } from '@hearth/contracts';
import { TerminalManager } from './terminal-manager.ts';

const onePixelPng =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScL/nwAAAABJRU5ErkJggg==';

const input = {
  sessionId: 'session',
  dataUrl: onePixelPng,
} as TerminalClipboardImageParams;

test('stages a clipboard image where the terminal process can read it', async () => {
  const session = { state: 'running', target: { kind: 'local' } };
  const manager = {
    require: () => ({ session }),
    sshTargets: {},
  } as unknown as TerminalManager;
  const { path } = await TerminalManager.prototype.stageClipboardImage.call(manager, input);
  try {
    expect(path).toEndWith('/1.png');
    expect(await readFile(path)).toEqual(Buffer.from(onePixelPng.split(',')[1]!, 'base64'));
  } finally {
    await rm(dirname(path), { recursive: true, force: true });
  }
});

test('rejects image staging when the terminal is not running', async () => {
  const manager = {
    require: () => ({ session: { state: 'exited', target: { kind: 'local' } } }),
    sshTargets: {},
  } as unknown as TerminalManager;
  await expect(TerminalManager.prototype.stageClipboardImage.call(manager, input)).rejects.toThrow(
    'not writable',
  );
});
