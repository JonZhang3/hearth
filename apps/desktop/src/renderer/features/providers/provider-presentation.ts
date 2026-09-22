import type { TerminalAgentKind, TerminalAgentState } from '@hearth/contracts';

/** Returns the stable product-facing name for a supported Agent Provider. */
export function providerDisplayName(kind: TerminalAgentKind): string {
  return kind === 'claude'
    ? 'Claude Code'
    : kind === 'opencode'
      ? 'OpenCode'
      : kind === 'pi'
        ? 'Pi'
        : 'Codex';
}

/** Resolves one shared title for Terminal tabs and Agent navigation rows. */
export function terminalSessionDisplayTitle(
  agent: Pick<TerminalAgentState, 'kind' | 'chatTitle' | 'customTitle'> | undefined,
  terminalTitle: string | undefined,
  customTitle?: string | null,
): string | undefined {
  return (
    agent?.customTitle?.trim() ||
    customTitle?.trim() ||
    agent?.chatTitle?.trim() ||
    (agent ? providerDisplayName(agent.kind) : terminalTitle)
  );
}
