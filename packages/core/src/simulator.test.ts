import { describe, test, expect } from 'bun:test';
import {
  simulatorAttachConflict,
  simulatorPoint,
  selectSimulatorDevice,
  simulatorFitZoom,
  simulatorPhysicalZoom,
  stepSimulatorZoom,
} from './simulator';
import { SimulatorAttachmentSchema, SimulatorDeviceSchema } from '@hearth/contracts';

const attachment = (deviceId: string, threadId = 'thread-a') =>
  SimulatorAttachmentSchema.parse({
    id: crypto.randomUUID(),
    threadId,
    deviceId,
    generation: 1,
    state: 'attached',
  });
const device = (id: string) =>
  SimulatorDeviceSchema.parse({
    id,
    nativeId: id,
    platform: 'ios',
    name: id,
    osVersion: '18.6',
    state: 'running',
    capabilities: [],
  });

describe('simulator ownership', () => {
  test('prevents a cross-Thread claim and counts only the requesting Thread', () => {
    const items = ['a', 'b', 'c', 'd'].map((id) => attachment(id));
    expect(simulatorAttachConflict(items, 'thread-b', 'a')).toBe('device_in_use');
    expect(simulatorAttachConflict(items, 'thread-a', 'e')).toBe('attachment_limit');
    expect(simulatorAttachConflict(items, 'thread-a', 'a')).toBeNull();
    expect(simulatorAttachConflict(items, 'thread-b', 'e')).toBeNull();
  });
  test('ambiguous running devices require explicit selection', () => {
    expect(
      selectSimulatorDevice([device('a'), device('b')], [], 'thread-a', 'ios'),
    ).toBeUndefined();
    expect(
      selectSimulatorDevice(
        [device('a'), device('b')],
        [attachment('a', 'thread-b')],
        'thread-a',
        'ios',
      )?.id,
    ).toBe('b');
    expect(
      selectSimulatorDevice([device('a')], [attachment('a', 'thread-b')], 'thread-a', 'ios', 'a'),
    ).toBeUndefined();
  });
});

test('content coordinates account for scaling without accepting bezel clicks', () => {
  const rect = { left: 100, top: 50, width: 195, height: 422 },
    pixels = { width: 1170, height: 2532 };
  expect(simulatorPoint(197.5, 261, rect, pixels)).toEqual({ x: 585, y: 1266 });
  expect(simulatorPoint(99, 50, rect, pixels)).toBeNull();
  expect(simulatorPoint(295, 50, rect, pixels)).toBeNull();
  expect(simulatorPoint(NaN, 50, rect, pixels)).toBeNull();
});

describe('simulator preview zoom', () => {
  test('steps from the actual Fit size in the correct direction on Retina displays', () => {
    const pixels = { width: 1206, height: 2622 };
    const fit = simulatorFitZoom({ width: 700, height: 800 }, pixels, 2, 14);
    const displayedHeight = (pixels.height * fit) / 2;
    expect(displayedHeight + 14).toBeCloseTo(800);
    expect(stepSimulatorZoom(fit, 'out')).toBeCloseTo(fit / 1.25);
    expect(stepSimulatorZoom(fit, 'in')).toBeCloseTo(fit * 1.25);
    expect((pixels.height * stepSimulatorZoom(fit, 'in')) / 2).toBeGreaterThan(displayedHeight);
  });

  test('recomputes Fit for viewport, orientation, frame, and display density', () => {
    const bounds = { width: 400, height: 700 };
    const portrait = { width: 1200, height: 2600 };
    const fit = simulatorFitZoom(bounds, portrait, 2, 14);
    expect(simulatorFitZoom({ width: 300, height: 500 }, portrait, 2, 14)).toBeLessThan(fit);
    expect(simulatorFitZoom(bounds, portrait, 2, 0)).toBeGreaterThan(fit);
    expect(simulatorFitZoom(bounds, portrait, 1, 14)).toBeCloseTo(fit / 2);
    const landscape = simulatorFitZoom(bounds, { width: 2600, height: 1200 }, 2, 14);
    expect((2600 * landscape) / 2 + 14).toBeCloseTo(bounds.width);
  });

  test('manual limits never reverse the requested zoom direction', () => {
    expect(stepSimulatorZoom(0.1, 'out')).toBe(0.1);
    expect(stepSimulatorZoom(3, 'in')).toBe(3);
    expect(stepSimulatorZoom(0.26, 'out')).toBe(0.25);
    expect(stepSimulatorZoom(1.9, 'in')).toBe(2);
    expect(stepSimulatorZoom(1, 'in')).toBe(1.25);
    expect(stepSimulatorZoom(1, 'out')).toBe(0.8);
  });
});

test('physical size stays constant across preview resolution, orientation and Retina scaling', () => {
  const mm = { width: 66.6, height: 144.8 };
  const density = 4;
  const full = { width: 1206, height: 2622 };
  const half = { width: 603, height: 1311 };
  const zoom = simulatorPhysicalZoom(mm, full, density, 2);
  expect((full.width * zoom) / 2 / density).toBeCloseTo(mm.width);
  expect(simulatorPhysicalZoom(mm, half, density, 2)).toBeCloseTo(zoom * 2);
  expect(simulatorPhysicalZoom(mm, { width: 2622, height: 1206 }, density, 2)).toBeCloseTo(zoom);
  expect(simulatorPhysicalZoom(mm, full, density, 1)).toBeCloseTo(zoom / 2);
});
