import type { ChatAgentDetailSnapshot } from '@hearth/contracts';

/** Rebuilds a continuous window, including updates to previously loaded items. */
export async function recoverAgentDetail(
  tail: ChatAgentDetailSnapshot,
  previous: ChatAgentDetailSnapshot | undefined,
  readBefore: (cursor: string) => Promise<ChatAgentDetailSnapshot>,
): Promise<ChatAgentDetailSnapshot> {
  const targets = [
    ...(previous?.messages.filter((item) => item.id !== `${previous.agent.id}:summary`) ?? []),
    ...(previous?.activities ?? []),
  ];
  const oldest = targets.sort((a, b) => a.ordinal - b.ordinal)[0];
  if (!oldest) return tail;
  let result = tail;
  while (
    result.page?.hasOlder &&
    result.page.startCursor &&
    ![...result.messages, ...result.activities].some((item) => item.id === oldest.id)
  ) {
    const cursor = result.page.startCursor;
    const older = await readBefore(cursor);
    if (!older.page?.startCursor || older.page.startCursor === cursor) break;
    result = {
      ...result,
      messages: [...older.messages, ...result.messages],
      activities: [...older.activities, ...result.activities],
      page: { ...result.page, startCursor: older.page.startCursor, hasOlder: older.page.hasOlder },
    };
  }
  return result;
}
