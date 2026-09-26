const SYSTEM_MESSAGE_OPEN = '<hearth-system>';
const SYSTEM_MESSAGE_CLOSE = '</hearth-system>';
const LEGACY_AGENT_HAND_BACK =
  /^Agent "[^"\r\n]{1,160}" (?:finished|failed|was canceled|needs input|failed to start)\.(?:\n\nLatest response:\n[\s\S]*)?$/;

/** Wraps Runtime-authored context so Provider replay cannot present it as a user message. */
export function formatChatSystemMessage(payload: Record<string, unknown>): string {
  return `${SYSTEM_MESSAGE_OPEN}\n${JSON.stringify(payload)}\n${SYSTEM_MESSAGE_CLOSE}`;
}

/** Identifies current and legacy system-injected hand-backs in Provider transcripts. */
export function isChatSystemMessage(content: string): boolean {
  return (
    (content.startsWith(`${SYSTEM_MESSAGE_OPEN}\n`) &&
      content.endsWith(`\n${SYSTEM_MESSAGE_CLOSE}`)) ||
    /^\[Subagent hand-back\](?:\s|$)/.test(content) ||
    LEGACY_AGENT_HAND_BACK.test(content)
  );
}
