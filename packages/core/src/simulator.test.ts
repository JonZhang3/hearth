import { describe, test, expect } from 'bun:test';
import { simulatorAttachConflict, selectSimulatorDevice } from './simulator';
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
