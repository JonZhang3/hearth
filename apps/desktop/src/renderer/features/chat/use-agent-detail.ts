import type { ChatAgentDetailSnapshot, ChatAgentUpdatedEvent, ThreadId } from '@hearth/contracts';
import { useCallback, useEffect, useRef, useState } from 'react';
import { recoverAgentDetail } from './agent-detail-recovery';
import { userErrorMessage } from '../../user-error-message';

function merge<T extends { id: string; ordinal: number }>(previous: T[], incoming: T[]): T[] {
  const items = new Map(previous.map((item) => [item.id, item]));
  for (const item of incoming) items.set(item.id, item);
  return [...items.values()].sort((a, b) => a.ordinal - b.ordinal || a.id.localeCompare(b.id));
}

/** Subscribes before reading so updates racing the snapshot cannot be lost. */
export function useAgentDetail(parentThreadId: ThreadId, agentId: string) {
  const [snapshot, setSnapshot] = useState<ChatAgentDetailSnapshot>();
  const [error, setError] = useState<string>();
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const current = useRef<ChatAgentDetailSnapshot>(undefined);
  const generation = useRef(0);
  const pageGeneration = useRef(0);
  const resetting = useRef(false);
  const retry = useCallback(() => setAttempt((value) => value + 1), []);

  useEffect(() => {
    const version = ++generation.current;
    resetting.current = false;
    const input = { parentThreadId, agentId, subscriptionId: crypto.randomUUID() };
    let disposed = false;
    let refreshing = false;
    let pending: ChatAgentUpdatedEvent[] = [];
    current.current = undefined;
    setSnapshot(undefined);
    setLoadingOlder(false);
    setError(undefined);
    const commit = (value: ChatAgentDetailSnapshot) => {
      if (
        value.messages.some(
          (message) =>
            message.role === 'assistant' &&
            message.id !== `${agentId}:summary` &&
            message.content.trim(),
        )
      )
        value = {
          ...value,
          messages: value.messages.filter((message) => message.id !== `${agentId}:summary`),
        };
      current.current = value;
      setSnapshot(value);
    };
    const refresh = async (reset = false) => {
      if (refreshing || disposed) return;
      refreshing = true;
      if (reset) {
        // Pages requested against the previous window cannot be merged into a reset snapshot.
        pageGeneration.current++;
        resetting.current = true;
        setLoadingOlder(false);
      }
      try {
        await window.hearth.chat.watchAgent(input);
        if (disposed) {
          await window.hearth.chat.unwatchAgent(input);
          return;
        }
        let value = await window.hearth.chat.readAgent({ parentThreadId, agentId });
        let previous: ChatAgentDetailSnapshot | undefined;
        do {
          previous = current.current;
          value = await recoverAgentDetail(value, reset ? undefined : previous, (cursor) =>
            window.hearth.chat.readAgent({ parentThreadId, agentId, direction: 'before', cursor }),
          );
          // History loading can extend the window while recovery awaits another page.
        } while (!disposed && !reset && previous !== current.current);
        if (disposed) return;
        commit(value);
        setError(undefined);
      } catch (reason) {
        if (!disposed) setError(userErrorMessage(reason, 'userErrors.chat'));
      } finally {
        refreshing = false;
        if (reset && !disposed) resetting.current = false;
        if (!disposed && current.current) {
          const updates = pending;
          pending = [];
          for (const update of updates) receive(update);
        }
      }
    };
    const receive = (event: ChatAgentUpdatedEvent) => {
      if (event.subscriptionId !== input.subscriptionId || disposed) return;
      if (refreshing || !current.current) {
        if (pending.length >= 500) pending.shift();
        pending.push(event);
        return;
      }
      const previous = current.current;
      if (event.sequence <= previous.snapshotSequence) return;
      if (event.baseSequence > previous.snapshotSequence) {
        void refresh(true);
        return;
      }
      commit({
        ...previous,
        agent: event.agent,
        snapshotSequence: event.sequence,
        messages: merge(previous.messages, event.messages ?? []),
        activities: merge(previous.activities, event.activities ?? []),
      });
      if (event.invalidate) void refresh(event.reset);
    };
    const unsubscribe = window.hearth.chat.onAgentUpdated(receive);
    void refresh(true);
    // Reconcile after reconnects even when no child event follows the dropped connection.
    const lease = setInterval(() => void refresh(), 30_000);
    return () => {
      disposed = true;
      if (generation.current === version) generation.current++;
      clearInterval(lease);
      unsubscribe();
      void window.hearth.chat.unwatchAgent(input).catch(() => undefined);
    };
  }, [parentThreadId, agentId, attempt]);

  const loadOlder = useCallback(async () => {
    const previous = current.current;
    if (
      !previous?.page?.hasOlder ||
      !previous.page.startCursor ||
      loadingOlder ||
      resetting.current
    )
      return;
    const version = generation.current;
    const pageVersion = pageGeneration.current;
    const isCurrent = () =>
      generation.current === version && pageGeneration.current === pageVersion;
    setLoadingOlder(true);
    try {
      const older = await window.hearth.chat.readAgent({
        parentThreadId,
        agentId,
        direction: 'before',
        cursor: previous.page.startCursor,
      });
      if (!isCurrent() || !current.current) return;
      const latest = current.current;
      const next = {
        ...latest,
        messages: merge(older.messages, latest.messages),
        activities: merge(older.activities, latest.activities),
        page:
          latest.page && older.page
            ? { ...latest.page, startCursor: older.page.startCursor, hasOlder: older.page.hasOlder }
            : latest.page,
      };
      current.current = next;
      setSnapshot(next);
      setError(undefined);
    } catch (reason) {
      if (isCurrent()) setError(userErrorMessage(reason, 'userErrors.chat'));
    } finally {
      if (isCurrent()) setLoadingOlder(false);
    }
  }, [parentThreadId, agentId, loadingOlder]);
  return { snapshot, error, retry, loadOlder, loadingOlder };
}
