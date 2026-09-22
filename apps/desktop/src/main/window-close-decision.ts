export type WindowCloseAction = 'allow-approved' | 'allow-unavailable' | 'request-confirmation';

export interface WindowCloseState {
  approved: boolean;
  rendererReady: boolean;
  rendererProcessGone: boolean;
  rendererCrashed: boolean;
}

export interface PendingWindowCloseRequest {
  requestId: number;
}

/** Resolves whether the native window can close without bypassing a live Renderer confirmation. */
export function resolveWindowCloseAction(state: WindowCloseState): WindowCloseAction {
  if (state.approved) return 'allow-approved';
  if (!state.rendererReady || state.rendererProcessGone || state.rendererCrashed)
    return 'allow-unavailable';
  return 'request-confirmation';
}

/** Rejects acknowledgements and decisions from a superseded close request. */
export function matchesPendingCloseRequest(
  pending: PendingWindowCloseRequest | undefined,
  requestId: unknown,
): requestId is number {
  return Number.isSafeInteger(requestId) && pending?.requestId === requestId;
}
