/** Returns an explicit XTGETTCAP failure so terminal apps do not wait for an unsupported query. */
export function unsupportedTerminalCapabilityResponse(query: string): string {
  return `\x1bP0+r${query}\x1b\\`;
}

/** Attempts GPU rendering on supported desktop platforms; attachment failure falls back to DOM. */
export function shouldAttachTerminalWebgl(platform: NodeJS.Platform): boolean {
  return ['darwin', 'linux', 'win32'].includes(platform);
}

/** Repairs observer-delayed reveals without bypassing synchronized-output frame boundaries. */
export function presentTerminalSurface(terminal: {
  rows: number;
  refresh(start: number, end: number): void;
}): void {
  const service = (
    terminal as unknown as {
      _core?: {
        _renderService?: {
          _isPaused?: boolean;
          _needsFullRefresh?: boolean;
          _pausedResizeTask?: { flush(): void };
          refreshRows(start: number, end: number): void;
        };
      };
    }
  )._core?._renderService;
  if (service?._isPaused) {
    service._isPaused = false;
    service._needsFullRefresh = false;
    service._pausedResizeTask?.flush();
  }
  terminal.refresh(0, Math.max(0, terminal.rows - 1));
}

/** Falls back on the native loss event instead of waiting for the addon's three-second grace period. */
export function watchTerminalContextLoss(host: HTMLElement, onLoss: () => void): () => void {
  let disposed = false;
  const listener = () => {
    // Let the renderer finish its event handler before disposing its resources.
    queueMicrotask(() => {
      if (!disposed) onLoss();
    });
  };
  host.addEventListener('webglcontextlost', listener, true);
  return () => {
    disposed = true;
    host.removeEventListener('webglcontextlost', listener, true);
  };
}
