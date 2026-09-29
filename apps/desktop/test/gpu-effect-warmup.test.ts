import { expect, test } from 'bun:test';

import { scheduleGpuEffectWarmup } from '../src/renderer/gpu-effect-warmup';

class FakeElement {
  readonly children: FakeElement[] = [];
  readonly style = { cssText: '' };
  readonly animations: { keyframes: Keyframe[]; finish: () => void }[] = [];
  className = '';
  parent?: FakeElement;

  setAttribute() {}

  append(child: FakeElement) {
    child.parent = this;
    this.children.push(child);
  }

  remove() {
    this.parent?.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = undefined;
  }

  animate(keyframes: Keyframe[]) {
    let finish!: () => void;
    const finished = new Promise<void>((resolve) => (finish = resolve));
    this.animations.push({ keyframes, finish });
    return { finished } as unknown as Animation;
  }

  descendants(): FakeElement[] {
    return this.children.flatMap((child) => [child, ...child.descendants()]);
  }
}

function fakeWindow(visibilityState: DocumentVisibilityState = 'visible') {
  const body = new FakeElement();
  const listeners = new Set<() => void>();
  const idle: (() => void)[] = [];
  const frames: (() => void)[] = [];
  const document = {
    body,
    visibilityState,
    createElement: () => new FakeElement(),
    addEventListener: (_type: string, listener: () => void) => listeners.add(listener),
    removeEventListener: (_type: string, listener: () => void) => listeners.delete(listener),
  };
  const target = {
    document,
    requestIdleCallback: (callback: () => void) => idle.push(callback),
    requestAnimationFrame: (callback: () => void) => frames.push(callback),
  } as unknown as Parameters<typeof scheduleGpuEffectWarmup>[0];
  return { target, body, document, listeners, idle, frames };
}

test('adds the warm-up layer only once the Renderer is idle', () => {
  const view = fakeWindow();
  scheduleGpuEffectWarmup(view.target);
  expect(view.body.children).toHaveLength(0);

  view.idle[0]!();
  expect(view.body.children).toHaveLength(1);
});

test('animates every effect family used by the animated UI surfaces', () => {
  const view = fakeWindow();
  scheduleGpuEffectWarmup(view.target);
  view.idle[0]!();

  const probes = view.body.children[0]!.descendants();
  const classes = probes.map((probe) => probe.className).join(' ');
  for (const utility of [
    'drop-shadow-md',
    'backdrop-blur-xs',
    'backdrop-blur-md',
    'backdrop-blur-xl',
  ])
    expect(classes).toContain(utility);
  const properties = new Set(
    probes.flatMap((probe) =>
      probe.animations.flatMap(({ keyframes }) => Object.keys(keyframes[0]!)),
    ),
  );
  expect([...properties].sort()).toEqual(['clipPath', 'filter', 'opacity']);
});

test('removes the warm-up layer two frames after all animations finish', async () => {
  const view = fakeWindow();
  scheduleGpuEffectWarmup(view.target);
  view.idle[0]!();
  const host = view.body.children[0]!;

  host.descendants().forEach((probe) => probe.animations.forEach(({ finish }) => finish()));
  await Promise.resolve();
  await Promise.resolve();
  view.frames.shift()!();
  expect(view.body.children).toContain(host);
  view.frames.shift()!();
  expect(view.body.children).toHaveLength(0);
});

test('defers warm-up until a hidden window becomes visible', () => {
  const view = fakeWindow('hidden');
  scheduleGpuEffectWarmup(view.target);
  view.idle[0]!();
  expect(view.body.children).toHaveLength(0);

  view.document.visibilityState = 'visible';
  view.listeners.forEach((listener) => listener());
  expect(view.body.children).toHaveLength(1);
  expect(view.listeners.size).toBe(0);
});
