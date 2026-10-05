import { useContext, useLayoutEffect, useRef, useState } from 'react';
import type { ChatActivity, ThreadId } from '@hearth/contracts';
import { ChatDisclosureScope } from './chat-disclosure';

export const CHAT_TOOL_PREVIEW_SHOW_DELAY_MS = 200;
export const CHAT_TOOL_PREVIEW_CLOSE_DELAY_MS = 250;

/** Filters short-lived calls without delaying tool status updates or explicit inspection. */
export function useChatToolPreview(
  threadId: ThreadId,
  groupId: string,
  activities: readonly ChatActivity[],
): ReadonlySet<string> {
  const scope = useContext(ChatDisclosureScope);
  const key = JSON.stringify([scope?.threadId ?? threadId, scope?.prefix ?? '', groupId]);
  const observed = useRef({ key, since: new Map<string, number>() });
  const [ready, setReady] = useState({ key, ids: new Set<string>() });

  useLayoutEffect(() => {
    if (observed.current.key !== key) observed.current = { key, since: new Map() };
    const since = observed.current.since;
    const currentIds = new Set(activities.map(({ id }) => id));
    for (const id of since.keys()) if (!currentIds.has(id)) since.delete(id);
    const now = performance.now();
    for (const id of currentIds) if (!since.has(id)) since.set(id, now);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const publish = () => {
      const now = performance.now();
      const ids = new Set<string>();
      let remaining = Infinity;
      for (const [id, started] of since) {
        const delay = CHAT_TOOL_PREVIEW_SHOW_DELAY_MS - (now - started);
        if (delay <= 0) ids.add(id);
        else remaining = Math.min(remaining, delay);
      }
      setReady((current) =>
        current.key === key &&
        current.ids.size === ids.size &&
        [...ids].every((id) => current.ids.has(id))
          ? current
          : { key, ids },
      );
      if (Number.isFinite(remaining)) timer = setTimeout(publish, Math.ceil(remaining));
    };
    publish();
    return () => clearTimeout(timer);
  }, [activities, key]);

  return ready.key === key ? ready.ids : new Set<string>();
}
