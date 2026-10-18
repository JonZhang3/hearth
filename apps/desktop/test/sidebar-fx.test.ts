import { expect, test } from 'bun:test';
import {
  createDissolveParticles,
  mulberry32,
  paintDissolveFrame,
  particleAt,
  type ParticleFrame,
} from '../src/renderer/features/shell/sidebar-dissolve';
import type { WorkspaceAgentSummary } from '@hearth/contracts';
import {
  finishSidebarFxGhost,
  runSidebarAgentEffect,
  useSidebarFx,
  type SidebarFxGhost,
} from '../src/renderer/features/shell/sidebar-fx';
import { EMPTY_AGENT_NAVIGATION, useAgentNavigation } from '../src/renderer/store/agent-navigation';

/** Builds a solid source with a transparent right half. */
function halfFilledSource(width: number, height: number) {
  const data = new Uint8ClampedArray(width * height * 4);
  for (let y = 0; y < height; y++)
    for (let x = 0; x < width / 2; x++) {
      const index = (y * width + x) * 4;
      data.set([200, 100, 50, 255], index);
    }
  return { width, height, data };
}

const options = {
  step: 2,
  offsetX: 4,
  offsetY: 6,
  scale: 1,
  ash: [128, 128, 128] as [number, number, number],
};

test('dissolve sampling skips transparent pixels and keeps source colors', () => {
  const particles = createDissolveParticles(halfFilledSource(20, 4), options);
  expect(particles.count).toBe(5 * 2);
  for (let index = 0; index < particles.count; index++) {
    expect(particles.x[index]!).toBeLessThan(4 + 10);
    expect(particles.rgba[index]).toBe(((255 << 24) | (50 << 16) | (100 << 8) | 200) >>> 0);
  }
});

test('dissolve sampling coarsens wide rows instead of exceeding its particle budget', () => {
  const particles = createDissolveParticles(halfFilledSource(800, 60), {
    ...options,
    maxParticles: 500,
  });
  expect(particles.count).toBeLessThanOrEqual(500);
  expect(particles.size).toBeGreaterThan(2);
});

test('particles start at their origin, launch left to right, and vanish by the end', () => {
  const particles = createDissolveParticles(halfFilledSource(200, 2), options);
  const frame: ParticleFrame = { x: 0, y: 0, alpha: 0, ash: 0, size: 0 };
  for (let index = 0; index < particles.count; index++) {
    particleAt(particles, index, 0, frame);
    expect(frame).toMatchObject({ x: particles.x[index], alpha: 1, ash: 0 });
    particleAt(particles, index, 1, frame);
    expect(frame.alpha).toBe(0);
    expect(frame.x).toBeGreaterThan(particles.x[index]!);
    expect(frame.y).toBeLessThan(particles.y[index]!);
  }
  const first = particles.delay[0]!;
  const last = particles.delay[particles.count - 1]!;
  expect(last).toBeGreaterThan(first);
});

test('the particle model is stateless so a failed removal can replay it backwards', () => {
  const particles = createDissolveParticles(halfFilledSource(40, 4), { ...options, seed: 42 });
  const forward = { width: 200, height: 100, data: new Uint8ClampedArray(200 * 100 * 4) };
  const backward = { width: 200, height: 100, data: new Uint8ClampedArray(200 * 100 * 4) };
  paintDissolveFrame(particles, 0.9, backward);
  paintDissolveFrame(particles, 0.37, forward);
  paintDissolveFrame(particles, 0.37, backward);
  expect(backward.data).toEqual(forward.data);
  expect(mulberry32(7)()).toBe(mulberry32(7)());
});

test('agent actions run once and rethrow when no Sidebar effect layer is mounted', async () => {
  expect(useSidebarFx.getState().sidebar).toBeNull();
  let runs = 0;
  await runSidebarAgentEffect('archive', { key: 'chat:a', title: 'A' }, async () => {
    runs++;
  });
  const failure = new Error('archive failed');
  await expect(
    runSidebarAgentEffect('remove', { key: 'chat:b', title: 'B' }, async () => {
      runs++;
      throw failure;
    }),
  ).rejects.toBe(failure);
  expect(runs).toBe(2);
  expect(useSidebarFx.getState()).toMatchObject({ ghosts: [], binPulses: 0 });
  expect(useSidebarFx.getState().leaving.size).toBe(0);
});

test('a departed row stays hidden until navigation stops listing it', async () => {
  const summary = { kind: 'chat', threadId: 'gone', title: 'Gone' } as WorkspaceAgentSummary;
  const listing = (items: WorkspaceAgentSummary[]) =>
    useAgentNavigation.setState({ workspaces: { w: { ...EMPTY_AGENT_NAVIGATION, items } } });
  listing([summary]);
  useSidebarFx.setState({ leaving: new Set(['chat:gone']) });
  finishSidebarFxGhost({ id: -1, key: 'chat:gone' } as SidebarFxGhost, false);
  await Promise.resolve();
  expect(useSidebarFx.getState().leaving.has('chat:gone')).toBe(true);
  listing([]);
  await Promise.resolve();
  expect(useSidebarFx.getState().leaving.has('chat:gone')).toBe(false);
  useAgentNavigation.setState({ workspaces: {} });
});
