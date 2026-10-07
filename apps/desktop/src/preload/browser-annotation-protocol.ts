export const BROWSER_ANNOTATION_PROTOCOL_VERSION = 4;

export const BROWSER_ANNOTATION_CHANNELS = Object.freeze({
  bootstrap: 'hearth:browser-annotation:bootstrap',
  bootstrapReady: 'hearth:browser-annotation:bootstrap-ready',
  theme: 'hearth:browser-annotation:theme',
  start: 'hearth:browser-annotation:start',
  ready: 'hearth:browser-annotation:ready',
  failed: 'hearth:browser-annotation:failed',
  submit: 'hearth:browser-annotation:submit',
  cancelled: 'hearth:browser-annotation:cancelled',
  stop: 'hearth:browser-annotation:stop',
  captured: 'hearth:browser-annotation:captured',
  removeMarker: 'hearth:browser-annotation:remove-marker',
  deleted: 'hearth:browser-annotation:deleted',
});

/** Accepts only messages produced by the current Browser annotation preload. */
export function isBrowserAnnotationSessionMessage(value: unknown): value is { sessionId: string } {
  if (!value || typeof value !== 'object') return false;
  const sessionId = (value as { sessionId?: unknown }).sessionId;
  return typeof sessionId === 'string' && sessionId.length > 0 && sessionId.length <= 256;
}

interface BrowserAnnotationSessionTarget {
  isDestroyed(): boolean;
  send(channel: string, message: { sessionId: string }): void;
}

/** Stops one matching Guest annotation session while tolerating concurrent Guest teardown. */
export function stopBrowserAnnotationSession(
  target: BrowserAnnotationSessionTarget,
  sessionId: string,
): void {
  try {
    if (!target.isDestroyed()) target.send(BROWSER_ANNOTATION_CHANNELS.stop, { sessionId });
  } catch {
    // Guest teardown won the race.
  }
}
