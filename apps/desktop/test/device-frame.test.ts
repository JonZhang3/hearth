import { afterEach, expect, jest, test } from 'bun:test';
import { SimulatorDeviceSchema } from '@hearth/contracts';
import {
  deviceFrameLayout,
  deviceFrameFitZoom,
} from '../src/renderer/features/simulator/device-frame-layout';
import { HardwareButtonGesture } from '../src/renderer/features/simulator/hardware-button-gesture';
const device = SimulatorDeviceSchema.parse({
  id: 'test',
  nativeId: 'test',
  platform: 'ios',
  name: 'Renamed phone',
  osVersion: '27',
  state: 'running',
  capabilities: ['home', 'lock', 'volume'],
  hardwareProfileId: 'com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro',
});
afterEach(() => jest.useRealTimers());
test('frame follows stable identity, rotates its bounds and hides geometry without a frame', () => {
  const portrait = deviceFrameLayout(device, { width: 1206, height: 2622 }, true);
  expect(portrait.known).toBe(true);
  expect(portrait.buttons.some((key) => key.button === 'home')).toBe(false);
  const legacy = deviceFrameLayout(
    {
      ...device,
      hardwareProfileId: 'com.apple.CoreSimulator.SimDeviceType.iPhone-SE-3rd-generation',
    },
    { width: 750, height: 1334 },
    true,
  );
  expect(legacy.buttons.some((key) => key.button === 'home')).toBe(true);
  const landscape = deviceFrameLayout(device, { width: 2622, height: 1206 }, true);
  expect(landscape.landscape).toBe(true);
  expect(landscape.width).toBe(portrait.width);
  expect(landscape.height).toBe(portrait.height);
  const bare = deviceFrameLayout(device, { width: 1206, height: 2622 }, false);
  expect(bare.extent).toBe(0);
  expect(bare.buttons).toEqual([]);
  expect(bare.width).toBe(bare.screen.width);
});
test('short, long, repeated release and cancelled holds dispatch exactly the intended actions', () => {
  jest.useFakeTimers();
  const actions: string[] = [];
  const gesture = new HardwareButtonGesture((press) => actions.push(press));
  gesture.start(true);
  jest.advanceTimersByTime(499);
  gesture.end();
  gesture.end();
  expect(actions).toEqual(['short']);
  gesture.start(true);
  jest.advanceTimersByTime(500);
  gesture.end();
  expect(actions).toEqual(['short', 'long']);
  gesture.start(true);
  gesture.cancel();
  jest.advanceTimersByTime(1000);
  gesture.end();
  expect(actions).toEqual(['short', 'long']);
  gesture.start(false);
  jest.advanceTimersByTime(1000);
  gesture.end();
  expect(actions).toEqual(['short', 'long', 'short']);
});

test('Fit includes side keys in portrait and landscape, independent of encoded resolution', () => {
  for (const pixels of [
    { width: 1206, height: 2622 },
    { width: 603, height: 1311 },
    { width: 2622, height: 1206 },
  ]) {
    const layout = deviceFrameLayout(device, pixels, true);
    const zoom = deviceFrameFitZoom({ width: 320, height: 640 }, pixels, 2, layout);
    const scale = (Math.min(pixels.width, pixels.height) * zoom) / 2 / layout.screen.width;
    const w = ((layout.landscape ? layout.height : layout.width) + layout.extent * 2) * scale;
    const h = ((layout.landscape ? layout.width : layout.height) + layout.extent * 2) * scale;
    expect(w).toBeLessThanOrEqual(320.000001);
    expect(h).toBeLessThanOrEqual(640.000001);
    expect(Math.min(Math.abs(w - 320), Math.abs(h - 640))).toBeLessThan(0.000001);
  }
});
