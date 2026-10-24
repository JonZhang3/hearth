import { expect, test } from 'bun:test';
import { Terminal } from '@xterm/xterm';
import { HeadlessTerminalModel } from '../../../packages/runtime/src/headless-terminal-model';
import { TerminalOutputLifecycle, waitForTerminalWritesParsed } from '../src/renderer/features/terminal/terminal-output-lifecycle';

import {
  suppressTerminalProtocolReplies,
  shouldAttachTerminalWebgl,
  presentTerminalSurface,
  watchTerminalContextLoss,
} from '../src/renderer/features/terminal/terminal-compatibility';

test('attempts GPU rendering on desktop platforms with runtime fallback', () => {
  expect(shouldAttachTerminalWebgl('darwin')).toBeTrue();
  expect(shouldAttachTerminalWebgl('linux')).toBeTrue();
  expect(shouldAttachTerminalWebgl('win32')).toBeTrue();
});

test('visible reveal flushes a parked renderer resize before repainting', () => {
  const order: string[] = [];
  const service = {
    _isPaused: true,
    _needsFullRefresh: true,
    _pausedResizeTask: {
      flush() {
        order.push('resize');
      },
    },
  };
  const terminal = {
    rows: 24,
    _core: { _renderService: service },
    refresh() {
      order.push('refresh');
    },
  };
  presentTerminalSurface(terminal);
  expect(service._isPaused).toBe(false);
  expect(service._needsFullRefresh).toBe(false);
  expect(order).toEqual(['resize', 'refresh']);
});

test('native context loss is deferred until the event handler finishes and cancelled on teardown', async () => {
  const target = new EventTarget();
  let losses = 0;
  const unwatch = watchTerminalContextLoss(target as HTMLElement, () => losses++);
  target.dispatchEvent(new Event('webglcontextlost'));
  expect(losses).toBe(0);
  await Promise.resolve();
  expect(losses).toBe(1);
  target.dispatchEvent(new Event('webglcontextlost'));
  unwatch();
  await Promise.resolve();
  expect(losses).toBe(1);
});


test('delegates color scheme queries while suppressing Runtime-owned status replies', async () => {
  const terminal = new Terminal();
  const delegated: (number | number[])[][] = [];
  const replies: string[] = [];
  terminal.onData((data) => replies.push(data));
  terminal.parser.registerCsiHandler({ prefix: '?', final: 'n' }, (params) => {
    delegated.push(params);
    return false;
  });
  const protocol = suppressTerminalProtocolReplies(terminal);
  const write = (data: string) => new Promise<void>((resolve) => terminal.write(data, resolve));
  try {
    await write('\x1b[?996n\x1b[?6n\x1b[6n');
    expect(delegated).toEqual([[996]]);
    expect(replies).toEqual([]);
    protocol.dispose();
    await write('\x1b[?6n');
    expect(replies).toEqual(['\x1b[?1;1R']);
  } finally {
    protocol.dispose();
    terminal.dispose();
  }
});


test('color replies precede the primary device-attributes query barrier', async () => {
  const replies: string[] = [];
  const model = new HeadlessTerminalModel(80, 24, {
    kittyKeyboard: false,
    respond: (data) => replies.push(data),
  });
  const terminal = new Terminal();
  const protocol = suppressTerminalProtocolReplies(terminal);
  terminal.onData((data) => replies.push(data));
  terminal.parser.registerOscHandler(11, () => {
    replies.push('\x1b]11;rgb:ffff/ffff/ffff\x1b\\');
    return true;
  });
  try {
    const query = '\x1b]11;?\x07\x1b[c';
    await model.write(query, { respond: true });
    expect(replies).toEqual([]);
    await new Promise<void>((resolve) => terminal.write(query, resolve));
    expect(replies).toHaveLength(2);
    expect(replies[0]).toBe('\x1b]11;rgb:ffff/ffff/ffff\x1b\\');
    expect(replies[1]).toMatch(/^\x1b\[\?.*c$/);
  } finally {
    protocol.dispose();
    terminal.dispose();
    model.dispose();
  }
});


test('replay blocks view queries without swallowing user input or color setters', async () => {
  const terminal = new Terminal();
  let replayingSnapshot = true;
  const delegatedColors: string[] = [];
  const inputs: string[] = [];
  terminal.onData((data) => inputs.push(data));
  terminal.parser.registerOscHandler(11, (data) => {
    delegatedColors.push(data);
    return true;
  });
  const protocol = suppressTerminalProtocolReplies(terminal, () => !replayingSnapshot);
  const write = (data: string) => new Promise<void>((resolve) => terminal.write(data, resolve));
  try {
    await write('\x1b[c\x1b[?996n\x1b]11;?\x07\x1b]11;#ffffff\x07');
    terminal.input('echo hello\r', true);
    terminal.input('\x1b[200~pasted text\x1b[201~', true);
    expect(inputs).toEqual(['echo hello\r', '\x1b[200~pasted text\x1b[201~']);
    expect(delegatedColors).toEqual(['#ffffff']);
    inputs.length = 0;
    replayingSnapshot = false;
    await write('\x1b]11;?\x07\x1b[c');
    expect(delegatedColors).toEqual(['#ffffff', '?']);
    expect(inputs).toHaveLength(1);
    expect(inputs[0]).toMatch(/^\x1b\[\?.*c$/);
  } finally {
    protocol.dispose();
    terminal.dispose();
  }
});


test.each(['clear', 'hydrate'] as const)(
  'pending live queries still reply when %s starts before parsing',
  async (operation) => {
    const terminal = new Terminal();
    const lifecycle = new TerminalOutputLifecycle();
    let replayingSnapshot = false;
    const replies: string[] = [];
    terminal.onData((data) => replies.push(data));
    terminal.parser.registerOscHandler(11, (data) => {
      if (data === '?') replies.push('color');
      return true;
    });
    const protocol = suppressTerminalProtocolReplies(terminal, () => !replayingSnapshot);
    const query = '\x1b]11;?\x07\x1b[c';
    try {
      terminal.write(query);
      if (operation === 'clear') lifecycle.beginClear();
      else lifecycle.beginHydration();
      await waitForTerminalWritesParsed(terminal);
      expect(replies).toHaveLength(2);
      expect(replies[0]).toBe('color');
      expect(replies[1]).toMatch(/^\x1b\[\?.*c$/);
      replies.length = 0;
      if (operation === 'hydrate') {
        replayingSnapshot = true;
        try {
          terminal.reset();
          terminal.write(query);
          await waitForTerminalWritesParsed(terminal);
        } finally {
          replayingSnapshot = false;
        }
      } else {
        terminal.clear();
        lifecycle.finishClear();
      }
      expect(replies).toEqual([]);
      terminal.write(query);
      await waitForTerminalWritesParsed(terminal);
      expect(replies).toHaveLength(2);
      expect(replies[0]).toBe('color');
      expect(replies[1]).toMatch(/^\x1b\[\?.*c$/);
    } finally {
      protocol.dispose();
      terminal.dispose();
    }
  },
);
