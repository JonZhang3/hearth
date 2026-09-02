import { expect, test } from 'bun:test';
import { HeadlessTerminalModel } from './headless-terminal-model';

test('headless terminal serializes a newly created terminal', async () => {
  const model = new HeadlessTerminalModel(80, 24);
  try {
    expect(await model.serialize()).toBe('');
  } finally {
    model.dispose();
  }
});

test('headless terminal waits for writes before serializing output', async () => {
  const model = new HeadlessTerminalModel(80, 24);
  try {
    model.write('ready\r\n');
    expect(await model.serialize()).toContain('ready');
  } finally {
    model.dispose();
  }
});

test('headless terminal clear removes retained output', async () => {
  const model = new HeadlessTerminalModel(80, 24);
  try {
    model.write('old output\r\n');
    await model.clear();
    expect(await model.serialize()).not.toContain('old output');
  } finally {
    model.dispose();
  }
});

test('headless terminal reports and serializes the alternate screen', async () => {
  const model = new HeadlessTerminalModel(80, 24);
  const restored = new HeadlessTerminalModel(80, 24);
  try {
    model.write('\u001b[?1049halternate view');
    const ansi = await model.serialize();
    expect(model.screen).toBe('alternate');
    expect(ansi).toContain('alternate view');
    restored.write(ansi);
    expect(await restored.serialize()).toContain('alternate view');
    expect(restored.screen).toBe('alternate');
  } finally {
    model.dispose();
    restored.dispose();
  }
});
