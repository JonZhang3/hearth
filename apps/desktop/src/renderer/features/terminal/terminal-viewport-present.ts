interface TerminalViewport {
  readonly rows: number;
  readonly buffer: { readonly active: { readonly type: string } };
  refresh(start: number, end: number): void;
}

interface PausableRenderService {
  _isPaused?: boolean;
  _needsFullRefresh?: boolean;
  _pausedResizeTask?: { flush?: () => void } | null;
  _renderer?:
    | { value?: { renderRows?: (start: number, end: number) => void } | null }
    | { renderRows?: (start: number, end: number) => void }
    | null;
  refreshRows(start: number, end: number, sync?: boolean): void;
}

type TerminalWithRenderService = TerminalViewport & {
  _core?: {
    _renderService?: PausableRenderService;
    coreService?: { decPrivateModes?: { synchronizedOutput?: boolean } };
    _coreService?: { decPrivateModes?: { synchronizedOutput?: boolean } };
  };
};

/** Presents parsed TUI output even when xterm's visibility observer has paused its renderer. */
export function presentTerminalViewport(
  terminal: TerminalViewport,
  options: { force?: boolean } = {},
): boolean {
  if (terminal.rows < 1) return false;
  const internal = terminal as TerminalWithRenderService;
  const synchronizedOutput =
    (internal._core?.coreService?.decPrivateModes ?? internal._core?._coreService?.decPrivateModes)
      ?.synchronizedOutput === true;
  const service = internal._core?._renderService;
  const paused = service?._isPaused === true;
  if (!options.force && !paused && terminal.buffer.active.type !== 'alternate') return false;

  if (service) {
    if (paused) {
      service._isPaused = false;
      service._needsFullRefresh = false;
      try {
        service._pausedResizeTask?.flush?.();
      } catch {
        // A stale resize must not block the current buffer from being presented.
      }
    }
    try {
      if (synchronizedOutput && options.force) {
        const holder = service._renderer;
        const renderer =
          holder && 'value' in holder ? holder.value : (holder as { renderRows?: () => void });
        if (renderer?.renderRows) {
          // A newly revealed TUI must not remain blank behind an unfinished DEC 2026 frame.
          renderer.renderRows(0, terminal.rows - 1);
          return true;
        }
      }
      // RenderService preserves an ordinary synchronized frame and flushes it when DEC 2026 ends.
      service.refreshRows(0, terminal.rows - 1, true);
      return true;
    } catch {
      // Fall through to xterm's public repaint path.
    }
  }

  try {
    terminal.refresh(0, terminal.rows - 1);
    return true;
  } catch {
    return false;
  }
}
