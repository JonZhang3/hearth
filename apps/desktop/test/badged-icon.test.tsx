import { describe, expect, test } from 'bun:test';

import { sshBadgeTone } from '../src/renderer/components/badged-icon';

describe('Badged icon', () => {
  test('maps SSH connection states to remote badge tones', () => {
    expect(sshBadgeTone('connected')).toBe('connected');
    expect(sshBadgeTone('connecting')).toBe('connecting');
    expect(sshBadgeTone('error')).toBe('error');
    expect(sshBadgeTone('disconnected')).toBe('disconnected');
    expect(sshBadgeTone(undefined)).toBe('disconnected');
  });
});
