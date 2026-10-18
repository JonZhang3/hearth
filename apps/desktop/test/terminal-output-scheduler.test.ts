import { expect, test } from 'bun:test';
import { TerminalOutputScheduler } from '../src/renderer/features/terminal/terminal-output-scheduler';

const tick = () => new Promise((resolve) => setTimeout(resolve, 10));

test('coalesces output and grants credits only after parsing', async () => {
  const writes: string[] = [];
  const credits: number[] = [];
  let parsed!: () => void;
  const scheduler = new TerminalOutputScheduler(
    {
      write(data, done) {
        writes.push(data);
        parsed = done;
      },
    },
    { isVisible: () => true, onFailure: () => {} },
  );
  scheduler.write('a', () => credits.push(1));
  scheduler.write('b', () => credits.push(2));
  await tick();
  expect(writes).toEqual(['ab']);
  expect(credits).toEqual([]);
  parsed();
  await scheduler.flush();
  expect(credits).toEqual([1, 2]);
  scheduler.dispose();
});

test('bounds writes and preserves UTF-8 and callback order across chunks', async () => {
  const writes: string[] = [];
  let acknowledged = false;
  const scheduler = new TerminalOutputScheduler(
    {
      write(data, done) {
        writes.push(data);
        done();
      },
    },
    { isVisible: () => true, onFailure: () => {} },
  );
  const data = '🙂'.repeat(20000);
  scheduler.write(data, () => {
    acknowledged = true;
  });
  await scheduler.flush();
  expect(writes.join('')).toBe(data);
  expect(writes.every((part) => new TextEncoder().encode(part).length <= 16384)).toBe(true);
  expect(acknowledged).toBe(true);
  scheduler.dispose();
});

test('stale parse callbacks cannot acknowledge a replacement stream', async () => {
  let parsed!: () => void;
  let credits = 0;
  const scheduler = new TerminalOutputScheduler(
    {
      write(_data, done) {
        parsed = done;
      },
    },
    { isVisible: () => true, onFailure: () => {} },
  );
  scheduler.write('old', () => credits++);
  await tick();
  scheduler.reset();
  parsed();
  expect(credits).toBe(0);
  scheduler.dispose();
});

test('foreground output is selected ahead of background output', async () => {
  const writes: string[] = [];
  const make = (visible: boolean) =>
    new TerminalOutputScheduler(
      {
        write(data, done) {
          writes.push(data);
          done();
        },
      },
      { isVisible: () => visible, onFailure: () => {} },
    );
  const background = make(false),
    foreground = make(true);
  background.write('background');
  foreground.write('foreground');
  await Promise.all([background.flush(), foreground.flush()]);
  expect(writes).toEqual(['foreground', 'background']);
  background.dispose();
  foreground.dispose();
});

test('failed writes reject flush and report recovery once', async () => {
  const errors: unknown[] = [];
  const scheduler = new TerminalOutputScheduler(
    {
      write() {
        throw new Error('disposed parser');
      },
    },
    { isVisible: () => true, onFailure: (error) => errors.push(error) },
  );
  scheduler.write('frame');
  await expect(scheduler.flush()).rejects.toThrow('disposed parser');
  expect(errors).toHaveLength(1);
  scheduler.dispose();
});

test('visible parser stalls are detected without repeated recovery loops', async () => {
  const errors: unknown[] = [];
  const scheduler = new TerminalOutputScheduler(
    { write() {} },
    { isVisible: () => true, onFailure: (error) => errors.push(error) },
  );
  scheduler.write('frame');
  await expect(scheduler.flush()).rejects.toThrow('stopped responding');
  expect(errors).toHaveLength(1);
  scheduler.dispose();
});

test('pipelines ordinary output with bounded parser backlog and flush waits for every credit', async () => {
  const callbacks: Array<() => void> = [];
  let credits = 0;
  const scheduler = new TerminalOutputScheduler(
    {
      write(_data, done) {
        callbacks.push(done);
      },
    },
    { isVisible: () => true, onFailure: () => {} },
  );
  for (let i = 0; i < 12; i++) scheduler.write('a'.repeat(16384), () => credits++);
  await tick();
  expect(callbacks).toHaveLength(8);
  expect(credits).toBe(0);
  let flushed = false;
  const flushing = scheduler.flush().then(() => {
    flushed = true;
  });
  for (const callback of callbacks.splice(0)) callback();
  await tick();
  expect(callbacks).toHaveLength(4);
  expect(flushed).toBe(false);
  for (const callback of callbacks) callback();
  await flushing;
  expect(credits).toBe(12);
  scheduler.dispose();
});
