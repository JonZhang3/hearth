import { afterEach, describe, expect, test } from 'bun:test';

import {
  dispatchConfiguredSystemNotification,
  NOTIFICATION_SOUND_OPTIONS,
  playNotificationSound,
} from '../src/renderer/features/notification-sound';

const originalAudio = globalThis.Audio;
const originalWindow = globalThis.window;

class FakeAudio {
  static instances: FakeAudio[] = [];
  readonly src: string;
  preload = '';
  volume = 1;
  paused = false;

  constructor(src: string) {
    this.src = src;
    FakeAudio.instances.push(this);
  }

  /** Records that a prior sound was stopped before a new one starts. */
  pause(): void {
    this.paused = true;
  }

  /** Simulates successful browser audio playback. */
  play(): Promise<void> {
    return Promise.resolve();
  }
}

afterEach(() => {
  FakeAudio.instances = [];
  Object.defineProperty(globalThis, 'Audio', { configurable: true, value: originalAudio });
  Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
});

describe('notification sound playback', () => {
  test('exposes the twelve selected Mixkit titles', () => {
    expect(NOTIFICATION_SOUND_OPTIONS.map(({ title }) => title)).toEqual([
      'Correct answer tone',
      'Long pop',
      'Bell notification',
      'Message pop alert',
      'Happy bells notification',
      'Sci Fi confirmation',
      'Positive notification',
      'Confirmation tone',
      'Magic notification ring',
      'Clear announce tones',
      'Interface hint notification',
      'Digital quick tone',
    ]);
  });

  test('does not emulate the system default sound', async () => {
    Object.defineProperty(globalThis, 'Audio', { configurable: true, value: FakeAudio });
    expect(await playNotificationSound('system', 100)).toBe(false);
    expect(FakeAudio.instances).toHaveLength(0);
  });

  test('applies volume and stops the previous sound before replaying', async () => {
    Object.defineProperty(globalThis, 'Audio', { configurable: true, value: FakeAudio });
    expect(await playNotificationSound('bell', 65)).toBe(true);
    expect(FakeAudio.instances[0]?.volume).toBe(0.65);
    expect(await playNotificationSound('long-pop', 100)).toBe(true);
    expect(FakeAudio.instances[0]?.paused).toBe(true);
    expect(FakeAudio.instances[1]?.src).toContain('long-pop.wav');
  });

  test('plays application sound only after native delivery is shown', async () => {
    Object.defineProperty(globalThis, 'Audio', { configurable: true, value: FakeAudio });
    const requests: unknown[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          notifications: {
            dispatch: async (request: unknown) => {
              requests.push(request);
              return { state: requests.length === 1 ? 'shown' : 'skipped-policy' };
            },
          },
        },
      },
    });
    const request = {
      id: 'sound-test',
      category: 'test',
      title: 'Test',
      body: 'Test body',
      timing: 'always' as const,
    };

    await dispatchConfiguredSystemNotification(request, { sound: 'bell', soundVolume: 25 });
    await dispatchConfiguredSystemNotification(
      { ...request, id: 'sound-test-2' },
      { sound: 'bell', soundVolume: 25 },
    );

    expect(requests[0]).toMatchObject({ soundMode: 'application' });
    expect(FakeAudio.instances).toHaveLength(1);
    expect(FakeAudio.instances[0]?.volume).toBe(0.25);
  });
});
