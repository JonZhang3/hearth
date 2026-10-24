import type { Terminal } from '@xterm/xterm';

/** The view owns color queries and their DA1 barrier; Runtime answers stateful queries. */
export function suppressTerminalProtocolReplies(
  terminal: Pick<Terminal, 'parser'>,
  canReply: () => boolean = () => true,
): {
  dispose(): void;
} {
  const handlers = [
    ...[
      { prefix: '>', final: 'c' },
      { prefix: '=', final: 'c' },
      { final: 'n' },
      { intermediates: '$', final: 'p' },
      { prefix: '?', intermediates: '$', final: 'p' },
      { prefix: '?', final: 'u' },
      { prefix: '>', final: 'q' },
    ].map((id) => terminal.parser.registerCsiHandler(id, () => true)),
    // Suppress replay queries at the parser, without blocking keyboard or paste input.
    terminal.parser.registerCsiHandler({ final: 'c' }, () => !canReply()),
    terminal.parser.registerCsiHandler(
      { prefix: '?', final: 'n' },
      (params) => params[0] !== 996 || !canReply(),
    ),
    ...[4, 10, 11, 12].map((id) =>
      terminal.parser.registerOscHandler(id, (data) => !canReply() && data.split(';').includes('?')),
    ),
    terminal.parser.registerDcsHandler({ intermediates: '+', final: 'q' }, () => true),
    terminal.parser.registerDcsHandler({ intermediates: '$', final: 'q' }, () => true),
  ];
  return { dispose: () => handlers.forEach((handler) => handler.dispose()) };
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
