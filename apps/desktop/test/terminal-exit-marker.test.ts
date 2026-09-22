import { describe, expect, test } from 'bun:test';

import { terminalExitMarker } from '../src/renderer/features/terminal/terminal-exit-marker';

describe('Terminal exit marker', () => {
  test('renders the same durable indication after an exited session is attached again', () => {
    expect(terminalExitMarker({ reason: 'process-exited' })).toBe(
      '\r\n\x1b[2m── session process-exited ──\x1b[0m\r\n',
    );
  });
});
