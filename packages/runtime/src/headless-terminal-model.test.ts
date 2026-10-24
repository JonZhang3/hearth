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

test('answers live split queries from parsed cursor and mode state, never replay', async () => {
  const replies: string[] = [];
  const model = new HeadlessTerminalModel(80, 24, {
    kittyKeyboard: true,
    respond: (data) => replies.push(data),
  });
  try {
    await model.write('\x1b[6n\x1b[c\x1bP+q544e\x1b\\');
    expect(replies).toEqual([]);
    await model.write('\x1b[5;9H\x1b[?', { respond: true });
    await model.write('6n\x1b[?1003h\x1b[?1003$p\x1b[=1u\x1b[?u', { respond: true });
    expect(replies).toEqual(['\x1b[?5;9R', '\x1b[?1003;1$y', '\x1b[?1u']);
    replies.length = 0;
    await model.write('\x1bP+q544e\x1b\\\x1b[5n', { respond: true });
    expect(replies).toEqual(['\x1bP0+r544e\x1b\\', '\x1b[0n']);
    await model.serialize();
    expect(replies).toHaveLength(2);
  } finally {
    model.dispose();
  }
});

test('does not advertise enhanced keyboard support for a disabled transport', async () => {
  const replies: string[] = [];
  const model = new HeadlessTerminalModel(80, 24, {
    kittyKeyboard: false,
    respond: (data) => replies.push(data),
  });
  await model.write('\x1b[?u', { respond: true });
  expect(replies).toEqual([]);
  model.dispose();
  await model.write('\x1b[6n', { respond: true });
  expect(replies).toEqual([]);
});

test.each([1006, 1016])('snapshot restores mouse encoding %s alongside tracking', async (mode) => {
  const replies: string[] = [];
  const source = new HeadlessTerminalModel(80, 24);
  const restored = new HeadlessTerminalModel(80, 24, {
    kittyKeyboard: true,
    respond: (data) => replies.push(data),
  });
  try {
    await source.write(`\x1b[?1049h\x1b[?1003h\x1b[?${mode}hcontent`);
    await restored.write(await source.serialize());
    await restored.write(`\x1b[?${mode}$p\x1b[?1003$p`, { respond: true });
    expect(replies).toEqual([`\x1b[?${mode};1$y`, '\x1b[?1003;1$y']);
  } finally {
    source.dispose();
    restored.dispose();
  }
});
