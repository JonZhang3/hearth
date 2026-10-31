import { suppressTerminalProtocolReplies } from '../../apps/desktop/src/renderer/features/terminal/terminal-compatibility';
import { Terminal } from '../../apps/desktop/node_modules/@xterm/xterm';
import { TerminalInputQueue } from '../../apps/desktop/src/renderer/features/terminal/terminal-input';
import {
  attachTerminalClipboard,
  canCopyTerminalApplication,
  preserveTerminalSelectionOnRightClick,
} from '../../apps/desktop/src/renderer/features/terminal/terminal-clipboard';
import { resolveTerminalShortcutAction } from '../../apps/desktop/src/renderer/features/terminal/terminal-shortcuts';

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
function check(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

export async function run() {
  const host = document.createElement('div');
  document.body.append(host);
  const terminal = new Terminal({
    cols: 80,
    rows: 24,
    fontSize: 14,
    macOptionClickForcesSelection: true,
    rightClickSelectsWord: false,
  });
  terminal.open(host);
  const protocol = suppressTerminalProtocolReplies(terminal);
  host.addEventListener('mousedown', preserveTerminalSelectionOnRightClick, true);
  host.addEventListener('mouseup', preserveTerminalSelectionOnRightClick, true);
  const write = (data: string) => new Promise<void>((resolve) => terminal.write(data, resolve));
  const inputs: string[] = [];
  const queue = new TerminalInputQueue(
    async (_id, data) => {
      inputs.push(data);
      await sleep(80);
    },
    () => true,
    (error) => {
      throw error;
    },
  );
  const inputSubscription = terminal.onData((data) => queue.enqueue('test', data));
  const copied: string[] = [];
  let live = true;
  const clipboard = attachTerminalClipboard(terminal, {
    isLive: () => live,
    writeText: async (text) => {
      copied.push(text);
    },
    onError: (error) => {
      throw error;
    },
  });
  terminal.attachCustomKeyEventHandler((event) => {
    const action = resolveTerminalShortcutAction(event, 'darwin', 0, {
      hasSelection: terminal.hasSelection(),
      applicationCopy: canCopyTerminalApplication('codex', true, terminal.modes.mouseTrackingMode),
    });
    if (!action) return true;
    if (event.type === 'keydown') {
      if (action.kind === 'copy') copied.push(terminal.getSelection());
      if (action.kind === 'input') queue.enqueue('test', action.data);
    }
    return false;
  });
  await write('\x1b[6n\x1b[?1003$p\x1b[?u\x1bP+q544e\x1b\\');
  await queue.waitForDrain();
  check(inputs.length === 0, 'Renderer duplicated a Runtime-owned protocol reply');
  await write('\x1b[?1049h\x1b[?1002h\x1b[?1006hHello selection 中文🙂\r\nsecond line');
  await sleep(50);
  const screen = host.querySelector('.xterm-screen')!;
  const rect = screen.getBoundingClientRect();
  const width = rect.width / terminal.cols;
  const height = rect.height / terminal.rows;
  let contextMenus = 0;
  host.addEventListener('contextmenu', (event) => {
    event.preventDefault();
    contextMenus++;
  });
  const rightClick = () => {
    for (const type of ['mousedown', 'mouseup', 'contextmenu'])
      screen.dispatchEvent(
        new MouseEvent(type, {
          bubbles: true,
          cancelable: true,
          button: 2,
          clientX: rect.x + width * 9,
          clientY: rect.y + height * 1.5,
        }),
      );
  };
  // Reproduce the macOS default: application-owned selection leaves xterm free to select a word.
  terminal.options.rightClickSelectsWord = true;
  rightClick();
  check(terminal.getSelection() === 'line', 'Right-click regression setup did not select a word');
  terminal.options.rightClickSelectsWord = false;
  terminal.clearSelection();
  for (const mouseTracking of [false, true]) {
    await write(mouseTracking ? '\x1b[?1002h' : '\x1b[?1002l');
    await queue.waitForDrain();
    const beforeInputs = inputs.length;
    const beforeMenus = contextMenus;
    rightClick();
    check(!terminal.hasSelection(), 'Right-click added a local selection');
    terminal.select(0, 0, terminal.cols + 6);
    const selected = terminal.getSelection();
    check(selected.includes('\n'), 'Regression setup requires a multiline selection');
    rightClick();
    check(terminal.getSelection() === selected, 'Right-click outside selection replaced it');
    check(contextMenus === beforeMenus + 2, 'Right-click did not reach the context menu host');
    await queue.waitForDrain();
    check(inputs.length === beforeInputs, 'Right-click sent TUI mouse input');
    terminal.clearSelection();
  }
  const drag = (altKey: boolean) => {
    terminal.element!.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        clientX: rect.x + width * 0.2,
        clientY: rect.y + height * 0.5,
        button: 0,
        buttons: 1,
        detail: 1,
        altKey,
      }),
    );
    document.dispatchEvent(
      new MouseEvent('mousemove', {
        bubbles: true,
        clientX: rect.x + width * 5.2,
        clientY: rect.y + height * 0.5,
        button: 0,
        buttons: 1,
        altKey,
      }),
    );
    document.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        clientX: rect.x + width * 5.2,
        clientY: rect.y + height * 0.5,
        button: 0,
        buttons: 0,
        altKey,
      }),
    );
  };
  drag(false);
  check(!terminal.hasSelection(), 'Application drag unexpectedly became a local selection');
  await queue.waitForDrain();
  check(inputs.join('').includes('\x1b[<0;'), 'Application drag was not reported');
  drag(true);
  check(
    terminal.getSelection() === 'Hello',
    'Option drag must select local text on the first attempt',
  );
  terminal.textarea!.dispatchEvent(
    new KeyboardEvent('keydown', { bubbles: true, key: 'c', metaKey: true }),
  );
  check(copied.at(-1) === 'Hello', 'Local shortcut copy failed');
  const beforeRightClick = inputs.length;
  const savedSelection = terminal.getSelection();
  for (const type of ['mousedown', 'mouseup', 'contextmenu'])
    screen.dispatchEvent(
      new MouseEvent(type, {
        bubbles: true,
        cancelable: true,
        button: 2,
        clientX: rect.x + width * 2,
        clientY: rect.y + height * 0.5,
      }),
    );
  await queue.waitForDrain();
  check(inputs.length === beforeRightClick, 'Right-click menu sent TUI mouse reports');
  check(terminal.getSelection() === savedSelection, 'Right-click menu lost local selection');
  terminal.clearSelection();
  terminal.textarea!.dispatchEvent(
    new KeyboardEvent('keydown', { bubbles: true, key: 'c', metaKey: true }),
  );
  await queue.waitForDrain();
  check(inputs.at(-1) === '\x1b[99;6u', 'Application copy was swallowed or became Ctrl+C');
  const text = '中文🙂\nsecond line';
  const encoded = btoa(String.fromCharCode(...new TextEncoder().encode(text)));
  await write('\x1b]52;c;' + encoded.slice(0, 4));
  await write(encoded.slice(4) + '\x07');
  check(copied.at(-1) === text, 'Split OSC 52 UTF-8 copy failed');
  const copies = copied.length;
  live = false;
  await write('\x1b]52;c;YQ==\x07');
  live = true;
  await write('\x1b]52;c;?\x07');
  check(copied.length === copies, 'Replay or query affected clipboard');
  inputs.length = 0;
  queue.enqueue('test', 'busy');
  const gesture = () => {
    const event = new WheelEvent('wheel', {
      bubbles: true,
      cancelable: true,
      clientX: rect.x + 10,
      clientY: rect.y + 10,
      deltaMode: 0,
      deltaY: height * 8,
    });
    // Chromium supplies legacy deltas for physical wheels; synthetic events default to zero.
    Object.defineProperty(event, 'wheelDeltaY', { value: -height * 6 });
    return screen.dispatchEvent(event);
  };
  for (let i = 0; i < 10; i++) {
    gesture();
    await sleep(16);
  }
  await sleep(50);
  await queue.waitForDrain();
  check(
    (inputs.join('').match(/\x1b\[<65;/g) ?? []).length === 10,
    'Delayed RPC changed native wheel reports: ' +
      JSON.stringify({
        inputs,
        mode: terminal.modes.mouseTrackingMode,
        rect: { x: rect.x, y: rect.y, width: rect.width, height: rect.height },
      }),
  );
  inputs.length = 0;
  for (const direction of [1, -1]) {
    for (let index = 0; index < 60; index++) {
      screen.dispatchEvent(
        new WheelEvent('wheel', {
          bubbles: true,
          cancelable: true,
          clientX: rect.x + 10,
          clientY: rect.y + 10,
          deltaMode: 1,
          deltaY: direction * 3,
        }),
      );
    }
  }
  await queue.waitForDrain();
  const reports = [...inputs.join('').matchAll(/\x1b\[<(64|65);/g)].map((match) => match[1]);
  check(reports.length === 120, 'Fast wheel gestures were multiplied or dropped');
  check(
    reports.slice(0, 60).every((value) => value === '65') &&
      reports.slice(60).every((value) => value === '64'),
    'Wheel reversal changed input ordering',
  );
  const stoppedInput = inputs.join('');
  await sleep(100);
  check(inputs.join('') === stoppedInput, 'Wheel handling generated a delayed tail');
  const pixelInputs: string[] = [];
  const pixelSubscription = terminal.onData((data) => pixelInputs.push(data));
  const pixelWheel = (deltaY: number) =>
    screen.dispatchEvent(
      new WheelEvent('wheel', {
        bubbles: true,
        cancelable: true,
        clientX: rect.x + 10,
        clientY: rect.y + 10,
        deltaMode: 0,
        deltaY,
      }),
    );
  for (let index = 0; index < 3; index++) pixelWheel(height / 4);
  check(pixelInputs.length === 0, 'Fractional pixel deltas scrolled before reaching a row');
  for (let index = 0; index < 16; index++) pixelWheel(height / 4);
  check(
    pixelInputs.length > 0 && pixelInputs.length < 16,
    'Native fractional wheel accumulation stalled or amplified input',
  );
  pixelInputs.length = 0;
  // A decaying tail must retain fractional distance without generating extra input.
  for (let index = 0; index < 120; index++) pixelWheel(120 * 0.95 ** index);
  check(
    pixelInputs.length > 0 && pixelInputs.length <= 120,
    'Native momentum input stalled or amplified gestures',
  );
  pixelSubscription.dispose();
  await queue.waitForDrain();
  inputs.length = 0;
  await write('\x1b[?1002l');
  gesture();
  await sleep(50);
  await queue.waitForDrain();
  check(
    inputs.join('') === '\x1b[B',
    'Alternate buffer without mouse tracking did not receive arrows',
  );
  inputs.length = 0;
  await write('\x1b[?1049l' + 'line\r\n'.repeat(100));
  terminal.scrollToTop();
  await sleep(50);
  gesture();
  await sleep(100);
  check(
    terminal.buffer.active.viewportY > 0,
    'Normal scrollback did not scroll: ' +
      JSON.stringify({
        baseY: terminal.buffer.active.baseY,
        viewportY: terminal.buffer.active.viewportY,
        mode: terminal.modes.mouseTrackingMode,
      }),
  );
  check(inputs.length === 0, 'Normal scrollback sent application input');
  clipboard.dispose();
  protocol.dispose();
  inputSubscription.dispose();
  queue.dispose();
  terminal.dispose();
  return {
    passed: [
      'application drag',
      'first Option drag',
      'local copy',
      'application copy',
      'right-click selection preservation',
      'right-click outside multiline selection and without local selection',
      'right-click context menu propagation in shell and TUI modes',
      'split UTF-8 OSC 52',
      'replay/query suppression',
      'wheel with 80ms RPC',
      'fast wheel without amplification',
      'reversal ordering',
      'no generated wheel tail',
      'fractional pixel accumulation',
      'decaying pixel momentum',
      'alternate-buffer arrows',
      'normal scrollback',
    ],
  };
}
