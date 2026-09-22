import { describe, expect, mock, test } from 'bun:test';

import {
  BROWSER_ANNOTATION_CHANNELS,
  stopBrowserAnnotationSession,
} from '../src/preload/browser-annotation-protocol';

describe('Browser annotation session', () => {
  test('sends a session-scoped stop message to a live Guest', () => {
    const send = mock(() => undefined);

    stopBrowserAnnotationSession({ isDestroyed: () => false, send }, 'session-1');

    expect(send).toHaveBeenCalledWith(BROWSER_ANNOTATION_CHANNELS.stop, { sessionId: 'session-1' });
  });

  test('tolerates a destroyed Guest or a concurrent send failure', () => {
    const destroyedSend = mock(() => undefined);
    const throwingSend = mock(() => {
      throw new Error('Guest was destroyed');
    });

    expect(() =>
      stopBrowserAnnotationSession({ isDestroyed: () => true, send: destroyedSend }, 'session-1'),
    ).not.toThrow();
    expect(() =>
      stopBrowserAnnotationSession({ isDestroyed: () => false, send: throwingSend }, 'session-2'),
    ).not.toThrow();
    expect(destroyedSend).not.toHaveBeenCalled();
    expect(throwingSend).toHaveBeenCalledTimes(1);
  });
});
