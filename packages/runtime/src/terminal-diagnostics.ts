import { TerminalPerformanceTrace } from '@hearth/core';

/** Opt-in diagnostics never include PTY content, paths, or environment values. */
export const terminalTrace =
  process.env.HEARTH_TERMINAL_TRACE === '1'
    ? new TerminalPerformanceTrace('runtime', (message) =>
        console.debug('[terminal-trace]', message),
      )
    : undefined;
