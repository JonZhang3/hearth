import { TerminalPerformanceTrace } from '@hearth/core';

/** Build-time opt-in keeps diagnostic observers out of ordinary terminal sessions. */
export const terminalTrace =
  import.meta.env?.VITE_HEARTH_TERMINAL_TRACE === '1'
    ? new TerminalPerformanceTrace('renderer', (message) =>
        console.debug('[terminal-trace]', message),
      )
    : undefined;
