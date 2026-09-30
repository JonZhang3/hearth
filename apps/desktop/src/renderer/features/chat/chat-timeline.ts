import { extractProposedPlan, isChatWriterConflict } from '@hearth/core';
import type { ChatActivity, ChatMessage, ChatThreadSnapshot, TurnId } from '@hearth/contracts';
import { isChatToolActivity, resolveChatToolPresentation } from './chat-tool-presentation';
import { chatCommandActionKind, resolveChatCommandActions } from './chat-tool-command';
import { visibleChatMessages } from './chat-visible-messages';

const AGENT_TOOL_NAMES = new Set([
  'create_agent',
  'send_agent_input',
  'list_agents',
  'manage_agent',
]);

/** Agent work is represented by the dedicated status track, not duplicate Timeline rows. */
function isAgentStatusActivity(activity: ChatActivity): boolean {
  const tool = resolveChatToolPresentation(activity);
  return tool?.itemType === 'subagent' || AGENT_TOOL_NAMES.has(tool?.toolName ?? '');
}

export type OrderedTimelineRow =
  | {
      id: string;
      type: 'message';
      createdAt: string;
      ordinal: number;
      value: ChatMessage;
      terminal: boolean;
    }
  | { id: string; type: 'activity'; createdAt: string; ordinal: number; value: ChatActivity };

export type ChatToolGroupRow = {
  id: string;
  type: 'tool-group';
  createdAt: string;
  ordinal: number;
  values: ChatActivity[];
  previewValues: ChatActivity[];
  summary: ChatToolGroupSummary;
};
export type ChatFoldedTimelineRow = OrderedTimelineRow | ChatToolGroupRow;

export type ChatTimelineRow =
  | ChatFoldedTimelineRow
  | {
      id: string;
      type: 'turn-fold';
      createdAt: string;
      ordinal: number;
      turnId: TurnId;
      durationMs: number | null;
      hidden: ChatFoldedTimelineRow[];
    }
  | { id: string; type: 'working'; createdAt: string; ordinal: number; startedAt: string }
  | { id: string; type: 'thinking'; createdAt: string; ordinal: number };

export interface ChatTimelineOptions {
  optimisticMessage?: ChatMessage;
  sendStartedAt?: string;
  expandedTurnIds?: ReadonlySet<TurnId>;
  activePlanActivityId?: string;
  retainProcessTurnIds?: ReadonlySet<TurnId>;
}

export interface ChatToolGroupSummary {
  actions: Array<{ action: 'read' | 'edit' | 'run' | 'search' | 'tool'; count: number }>;
  failed: boolean;
}

/** Formats elapsed Turn time without reducing sub-second history to zero seconds. */
export function formatChatDuration(milliseconds: number): string {
  const duration = Math.max(0, milliseconds);
  if (duration < 1_000) return `${Math.max(1, Math.round(duration))}ms`;
  if (duration < 10_000) return `${(Math.round(duration / 100) / 10).toFixed(1)}s`;
  const seconds = Math.round(duration / 1_000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  return `${minutes}m ${seconds % 60}s`;
}

/** Formats a live Turn clock using only fully elapsed whole seconds. */
export function formatWorkingDuration(milliseconds: number): string {
  const seconds = Number.isFinite(milliseconds) ? Math.max(0, Math.floor(milliseconds / 1_000)) : 0;
  if (seconds < 60) return `${seconds}s`;
  const hours = Math.floor(seconds / 3_600);
  const minutes = Math.floor((seconds % 3_600) / 60);
  const remainder = seconds % 60;
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  return remainder > 0 ? `${minutes}m ${remainder}s` : `${minutes}m`;
}

/** Aligns the next live-clock update to its actual elapsed-second boundary. */
export function workingTimerDelay(milliseconds: number): number {
  if (!Number.isFinite(milliseconds)) return 1_000;
  return 1_000 - (Math.floor(Math.max(0, milliseconds)) % 1_000);
}

/** Finds the last visible assistant response for each Turn and for legacy unkeyed response segments. */
export function terminalAssistantMessageIds(messages: readonly ChatMessage[]): Set<string> {
  const result = new Map<string, string>();
  let unkeyedResponse = 0;
  for (const message of [...messages].sort(
    (left, right) => left.ordinal - right.ordinal || left.createdAt.localeCompare(right.createdAt),
  )) {
    if (message.role === 'user') {
      unkeyedResponse += 1;
      continue;
    }
    if ((message.stream && message.stream !== 'assistant') || message.phase === 'commentary')
      continue;
    result.set(
      (message.logicalTurnId ?? message.turnId)
        ? `turn:${message.logicalTurnId ?? message.turnId}`
        : `unkeyed:${unkeyedResponse}`,
      message.id,
    );
  }
  return new Set(result.values());
}

/** Builds the ordered source rows once so every later Timeline decision uses the same boundaries. */
function orderedRows(
  snapshot: ChatThreadSnapshot,
  optimisticMessage?: ChatMessage,
  activePlanActivityId?: string,
): OrderedTimelineRow[] {
  const sourceMessages =
    optimisticMessage && !snapshot.messages.some(({ id }) => id === optimisticMessage.id)
      ? [...snapshot.messages, optimisticMessage]
      : snapshot.messages;
  const messages = visibleChatMessages(sourceMessages).filter(
    (message) => message.source !== 'agent-notification',
  );
  const terminalIds = terminalAssistantMessageIds(messages);
  return [
    ...messages.map((value) => ({
      id: `message:${value.id}`,
      type: 'message' as const,
      createdAt: value.createdAt,
      ordinal: value.ordinal ?? 0,
      value,
      terminal: terminalIds.has(value.id),
    })),
    ...snapshot.activities
      .filter(
        (activity) =>
          activity.id !== activePlanActivityId &&
          activity.kind !== 'approval' &&
          activity.eventType !== 'codex.diff.updated' &&
          activity.eventType !== 'claude.hook.updated' &&
          !isAgentStatusActivity(activity) &&
          !(activity.kind === 'error' && isChatWriterConflict(activity.detail)),
      )
      .map((value) => ({
        id: `activity:${value.id}`,
        type: 'activity' as const,
        createdAt: value.createdAt,
        ordinal: value.ordinal ?? 0,
        value,
      })),
  ].sort(
    (left, right) =>
      left.ordinal - right.ordinal ||
      left.createdAt.localeCompare(right.createdAt) ||
      left.id.localeCompare(right.id),
  );
}

/** Summarizes a tool group by user-visible action and counts edited files only once. */
export function summarizeChatToolGroup(activities: readonly ChatActivity[]): ChatToolGroupSummary {
  const presentations = activities.map(resolveChatToolPresentation);
  const grouped = new Map<'read' | 'edit' | 'run' | 'search' | 'tool', ChatActivity[]>();
  activities.forEach((activity, index) => {
    const presentation = presentations[index];
    const commandActions =
      presentation?.itemType === 'command' ? resolveChatCommandActions(presentation) : [];
    const actions =
      commandActions.length > 0
        ? commandActions.map(chatCommandActionKind)
        : [presentation?.action ?? 'tool'];
    for (const action of actions) grouped.set(action, [...(grouped.get(action) ?? []), activity]);
  });
  return {
    actions: [...grouped].map(([action, values]) => {
      if (action !== 'edit') return { action, count: values.length };
      const tools = values.map(resolveChatToolPresentation);
      const changedFiles = new Set(tools.flatMap((tool) => tool?.changedFiles ?? []));
      const withoutPaths = tools.filter((tool) => !tool?.changedFiles?.length).length;
      return { action, count: changedFiles.size + withoutPaths };
    }),
    failed: activities.some((activity) => activity.status === 'failed'),
  };
}

/** Keeps actionable plans and unresolved interactions outside a completed Turn disclosure. */
function canFold(row: OrderedTimelineRow): boolean {
  if (row.type === 'message') {
    const hasPlan = row.value.proposedPlan || Boolean(extractProposedPlan(row.value.content));
    return row.value.role === 'assistant' && !row.terminal && !hasPlan;
  }
  return (
    row.value.kind !== 'error' &&
    !(
      (row.value.kind === 'approval' || row.value.kind === 'user-input') &&
      (row.value.status === 'pending' || row.value.status === 'running')
    )
  );
}

/** Merges duplicate lifecycle rows from imported transcripts by their stable Provider call identity. */
function collapseToolLifecycles(rows: OrderedTimelineRow[]): OrderedTimelineRow[] {
  const result: OrderedTimelineRow[] = [];
  const indexByCall = new Map<string, number>();
  const nativeOwners = new Map<string, ChatActivity | null>();
  const nativeKey = (activity: ChatActivity): string | undefined => {
    const data = activity.payload?.data;
    if (!data || typeof data !== 'object' || !('params' in data)) return;
    const params = data.params;
    if (!params || typeof params !== 'object' || !('turnId' in params) || !('threadId' in params))
      return;
    const callId = activity.toolCallId ?? activity.itemId;
    if (callId && typeof params.turnId === 'string' && typeof params.threadId === 'string')
      return JSON.stringify([params.threadId, params.turnId, callId]);
  };
  for (const row of rows) {
    if (row.type !== 'activity' || !isChatToolActivity(row.value) || !row.value.turnId) continue;
    const key = nativeKey(row.value);
    if (!key) continue;
    const owner = nativeOwners.get(key);
    nativeOwners.set(
      key,
      owner === null || (owner && owner.turnId !== row.value.turnId) ? null : row.value,
    );
  }
  for (let row of rows) {
    if (row.type !== 'activity' || !isChatToolActivity(row.value)) {
      result.push(row);
      continue;
    }
    // Older Codex adapters lost local Turn ownership on background completion.
    // Repair only pairs with the same native thread, Turn, and tool identity.
    if (!row.value.turnId) {
      const key = nativeKey(row.value);
      const owner = key ? nativeOwners.get(key) : undefined;
      if (owner)
        row = {
          ...row,
          value: { ...row.value, turnId: owner.turnId, logicalTurnId: owner.logicalTurnId },
        };
    }
    const tool = resolveChatToolPresentation(row.value);
    const callId = row.value.toolCallId ?? tool?.toolCallId ?? row.value.itemId;
    const key = callId
      ? `${row.value.logicalTurnId ?? row.value.turnId ?? 'session'}:${callId}`
      : undefined;
    const previousIndex = key ? indexByCall.get(key) : undefined;
    const previous = previousIndex === undefined ? undefined : result[previousIndex];
    if (previous?.type !== 'activity') {
      if (key) indexByCall.set(key, result.length);
      result.push(row);
      continue;
    }
    const previousTool = resolveChatToolPresentation(previous.value);
    const changedFiles = [
      ...new Set([...(previousTool?.changedFiles ?? []), ...(tool?.changedFiles ?? [])]),
    ];
    const previousRank =
      previous.value.status === 'failed'
        ? 3
        : previous.value.status === 'done'
          ? 2
          : previous.value.status === 'resolved'
            ? 1
            : 0;
    const nextRank =
      row.value.status === 'failed'
        ? 3
        : row.value.status === 'done'
          ? 2
          : row.value.status === 'resolved'
            ? 1
            : 0;
    result[previousIndex!] = {
      ...previous,
      value: {
        ...previous.value,
        ...row.value,
        id: previous.value.id,
        status: previousRank > nextRank ? previous.value.status : row.value.status,
        detail: row.value.detail ?? previous.value.detail,
        payload: {
          ...previous.value.payload,
          ...row.value.payload,
          ...(changedFiles.length > 0 ? { changedFiles } : {}),
        },
      },
    };
  }
  return result;
}

/** Derives completed-turn disclosures and publishes expanded content as independently virtualized rows. */
function foldSettledTurns(
  rows: OrderedTimelineRow[],
  snapshot: ChatThreadSnapshot,
  expandedTurnIds?: ReadonlySet<TurnId>,
  retained?: ReadonlySet<TurnId>,
): ChatTimelineRow[] {
  const activeTurnId =
    snapshot.thread?.status === 'running'
      ? snapshot.thread.latestTurn?.state === 'running'
        ? snapshot.thread.latestTurn.turnId
        : snapshot.thread.activeTurnId
      : undefined;
  const hiddenIds = new Set<string>();
  const foldAt = new Map<string, Extract<ChatTimelineRow, { type: 'turn-fold' }>>();
  const membersByTurn = new Map<
    TurnId,
    { user?: Extract<OrderedTimelineRow, { type: 'message' }>; responses: OrderedTimelineRow[] }
  >();
  for (const row of rows) {
    const turnId = row.value.logicalTurnId ?? row.value.turnId;
    if (!turnId) continue;
    const group = membersByTurn.get(turnId) ?? { responses: [] };
    if (row.type === 'message' && row.value.role === 'user') group.user = row;
    else group.responses.push(row);
    membersByTurn.set(turnId, group);
  }
  for (const terminal of rows) {
    if (
      terminal.type !== 'message' ||
      !terminal.terminal ||
      !(terminal.value.logicalTurnId ?? terminal.value.turnId) ||
      (terminal.value.logicalTurnId ?? terminal.value.turnId) === activeTurnId ||
      terminal.value.status === 'streaming'
    )
      continue;
    const turnId = terminal.value.logicalTurnId ?? terminal.value.turnId!;
    const group = membersByTurn.get(turnId);
    const hidden = (group?.responses ?? []).filter((row) => row.id !== terminal.id && canFold(row));
    const latestTurn =
      snapshot.thread?.latestTurn?.turnId === turnId ? snapshot.thread.latestTurn : undefined;
    const start =
      latestTurn?.startedAt ??
      latestTurn?.requestedAt ??
      group?.user?.createdAt ??
      terminal.createdAt;
    const end = latestTurn?.completedAt ?? terminal.value.updatedAt;
    const duration = Date.parse(end) - Date.parse(start);
    const firstResponse = group?.responses[0] ?? terminal;
    foldAt.set(firstResponse.id, {
      id: `turn-fold:${turnId}`,
      type: 'turn-fold',
      createdAt: start,
      ordinal: firstResponse.ordinal,
      turnId,
      durationMs: Number.isFinite(duration) && duration >= 0 ? duration : null,
      hidden: groupTools(hidden, true),
    });
    for (const row of hidden) hiddenIds.add(row.id);
  }
  const result: ChatTimelineRow[] = [];
  for (const row of rows) {
    const fold = foldAt.get(row.id);
    if (fold) {
      result.push(fold);
      if (expandedTurnIds?.has(fold.turnId) || retained?.has(fold.turnId))
        result.push(...fold.hidden);
    }
    if (!hiddenIds.has(row.id)) result.push(row);
  }
  return result;
}

/** Groups adjacent tool Activities from the same Turn while preserving Timeline order. */
function groupTools(rows: ChatFoldedTimelineRow[]): ChatFoldedTimelineRow[];
function groupTools(rows: ChatTimelineRow[]): ChatTimelineRow[];
function groupTools(
  rows: ChatFoldedTimelineRow[],
  mergeVisibleResponse: true,
): ChatFoldedTimelineRow[];
function groupTools(rows: ChatTimelineRow[], mergeVisibleResponse?: boolean): ChatTimelineRow[] {
  const result: ChatTimelineRow[] = [];
  for (const row of rows) {
    const previous = result.at(-1);
    if (row.type === 'activity' && isChatToolActivity(row.value)) {
      if (
        previous?.type === 'tool-group' &&
        (mergeVisibleResponse ||
          (previous.values.at(-1)?.logicalTurnId ?? previous.values.at(-1)?.turnId) ===
            (row.value.logicalTurnId ?? row.value.turnId))
      ) {
        previous.values.push(row.value);
        previous.summary = summarizeChatToolGroup(previous.values);
      } else {
        result.push({
          id: `tool-group:${row.value.id}`,
          type: 'tool-group',
          createdAt: row.createdAt,
          ordinal: row.ordinal,
          values: [row.value],
          previewValues: [],
          summary: summarizeChatToolGroup([row.value]),
        });
      }
    } else result.push(row);
  }
  return result;
}

/** Keeps active calls visible and retains the latest completion until later Turn output replaces it. */
function toolGroupPreviewActivities(
  rows: readonly ChatTimelineRow[],
  activeTurnId: TurnId | null | undefined,
): ChatTimelineRow[] {
  let laterToolGroup = false;
  let laterAssistantOutput = false;
  const projected = [...rows];
  for (let index = projected.length - 1; index >= 0; index -= 1) {
    const row = projected[index]!;
    if (row.type === 'message') {
      if (
        (row.value.logicalTurnId ?? row.value.turnId) === activeTurnId &&
        row.value.role === 'assistant' &&
        row.value.content.trim().length > 0
      )
        laterAssistantOutput = true;
      continue;
    }
    if (row.type !== 'tool-group') continue;
    const belongsToActiveTurn =
      activeTurnId !== undefined &&
      activeTurnId !== null &&
      row.values.some((activity) => (activity.logicalTurnId ?? activity.turnId) === activeTurnId);
    const hasActiveCall = row.values.some(
      (activity) =>
        belongsToActiveTurn && (activity.status === 'pending' || activity.status === 'running'),
    );
    const retainedCompletion =
      belongsToActiveTurn && !hasActiveCall && !laterToolGroup && !laterAssistantOutput
        ? row.values.findLast(
            (activity) => activity.status === 'done' || activity.status === 'resolved',
          )
        : undefined;
    const previewValues = belongsToActiveTurn
      ? row.values.filter(
          (activity) =>
            activity.status === 'pending' ||
            activity.status === 'running' ||
            activity.status === 'failed' ||
            activity === retainedCompletion,
        )
      : [];
    projected[index] = { ...row, previewValues };
    if (belongsToActiveTurn) laterToolGroup = true;
  }
  return projected;
}

/** Places actionable Plan documents after the rest of their user-response segment. */
function placePlansAtTurnEnd(rows: ChatTimelineRow[]): ChatTimelineRow[] {
  const result: ChatTimelineRow[] = [];
  let segment: ChatTimelineRow[] = [];
  const flush = () => {
    const plans: Extract<ChatTimelineRow, { type: 'message' }>[] = [];
    const preceding: ChatTimelineRow[] = [];
    for (const row of segment) {
      const plan =
        row.type === 'message' &&
        row.value.role === 'assistant' &&
        (row.value.proposedPlan || Boolean(extractProposedPlan(row.value.content)));
      if (plan && row.type === 'message') plans.push(row);
      else preceding.push(row);
    }
    result.push(...preceding, ...plans);
    segment = [];
  };
  for (const row of rows) {
    if (row.type === 'message' && row.value.role === 'user') flush();
    segment.push(row);
  }
  flush();
  return result;
}

/** Projects one Thread into the compact row set consumed by the virtual Chat Timeline. */
export function buildChatTimeline(
  snapshot: ChatThreadSnapshot,
  options: ChatTimelineOptions = {},
): ChatTimelineRow[] {
  const ordered = collapseToolLifecycles(
    orderedRows(snapshot, options.optimisticMessage, options.activePlanActivityId),
  );
  const rows = foldSettledTurns(
    ordered,
    snapshot,
    options.expandedTurnIds,
    options.retainProcessTurnIds,
  );
  const running = snapshot.thread?.status === 'running' || options.optimisticMessage !== undefined;
  const manualCompactionRunning = snapshot.activities.some(
    (activity) =>
      activity.kind === 'compaction' &&
      activity.status === 'running' &&
      activity.payload.trigger === 'manual' &&
      !activity.turnId,
  );
  if (running && !manualCompactionRunning) {
    const lastUserIndex = rows.findLastIndex(
      (row) => row.type === 'message' && row.value.role === 'user',
    );
    const startedAt =
      (snapshot.thread?.latestTurn?.state === 'running'
        ? snapshot.thread.latestTurn.startedAt
        : undefined) ??
      options.sendStartedAt ??
      rows[lastUserIndex]?.createdAt ??
      new Date().toISOString();
    const ordinal = (rows[lastUserIndex]?.ordinal ?? -1) + 0.1;
    rows.splice(lastUserIndex + 1, 0, {
      id: snapshot.thread.activeTurnId
        ? `turn-fold:${snapshot.thread.activeTurnId}`
        : 'working:active-turn',
      type: 'working',
      createdAt: startedAt,
      ordinal,
      startedAt,
    });
    const hasPendingInteraction = (snapshot.pendingInteractions ?? snapshot.activities).some(
      (activity) =>
        (activity.kind === 'approval' || activity.kind === 'user-input') &&
        (activity.status === 'pending' || activity.status === 'running'),
    );
    const hasVisibleActivity =
      hasPendingInteraction ||
      Boolean(options.activePlanActivityId) ||
      rows
        .slice(lastUserIndex + 2)
        .some(
          (row) =>
            (row.type === 'activity' &&
              (isChatToolActivity(row.value) || row.value.kind === 'error')) ||
            (row.type === 'activity' &&
              (row.value.kind === 'approval' || row.value.kind === 'user-input') &&
              (row.value.status === 'pending' || row.value.status === 'running')) ||
            (row.type === 'message' &&
              row.value.role === 'assistant' &&
              row.value.content.length > 0),
        );
    if (!hasVisibleActivity)
      rows.splice(lastUserIndex + 2, 0, {
        id: 'thinking:active-turn',
        type: 'thinking',
        createdAt: startedAt,
        ordinal: ordinal + 0.01,
      });
  }
  const settled = snapshot.thread?.latestTurn;
  if (
    !running &&
    settled &&
    settled.state !== 'running' &&
    !rows.some((row) => row.type === 'turn-fold' && row.turnId === settled.turnId)
  ) {
    const start = settled.startedAt ?? settled.requestedAt;
    const end = settled.completedAt ?? start;
    const firstResponseIndex = rows.findIndex((row) =>
      row.type === 'message'
        ? row.value.role === 'assistant' &&
          (row.value.logicalTurnId ?? row.value.turnId) === settled.turnId
        : row.type === 'activity' &&
          (row.value.logicalTurnId ?? row.value.turnId) === settled.turnId,
    );
    const exactUserIndex = rows.findLastIndex(
      (row) =>
        row.type === 'message' &&
        row.value.role === 'user' &&
        (row.value.logicalTurnId ?? row.value.turnId) === settled.turnId,
    );
    const lastUserIndex =
      exactUserIndex >= 0
        ? exactUserIndex
        : rows.findLastIndex((row) => row.type === 'message' && row.value.role === 'user');
    const insertionIndex = firstResponseIndex >= 0 ? firstResponseIndex : lastUserIndex + 1;
    const adjacentRow = rows[insertionIndex] ?? rows[lastUserIndex];
    rows.splice(insertionIndex, 0, {
      id: `turn-fold:${settled.turnId}`,
      type: 'turn-fold',
      createdAt: start,
      ordinal: adjacentRow?.ordinal ?? 0,
      turnId: settled.turnId,
      durationMs: Math.max(0, Date.parse(end) - Date.parse(start)),
      hidden: [],
    });
  }
  const grouped = placePlansAtTurnEnd(groupTools(rows));
  const activeTurnId = running
    ? snapshot.thread?.latestTurn?.state === 'running'
      ? snapshot.thread.latestTurn.turnId
      : snapshot.thread?.activeTurnId
    : undefined;
  return toolGroupPreviewActivities(grouped, activeTurnId);
}

function sameToolSummary(left: ChatToolGroupSummary, right: ChatToolGroupSummary): boolean {
  return (
    left.failed === right.failed &&
    left.actions.length === right.actions.length &&
    left.actions.every(
      (action, index) =>
        action.action === right.actions[index]?.action &&
        action.count === right.actions[index]?.count,
    )
  );
}

function reconcileTimelineRow(
  previous: ChatTimelineRow | undefined,
  next: ChatTimelineRow,
): ChatTimelineRow {
  if (!previous || previous.type !== next.type || previous.id !== next.id) return next;
  if (next.type === 'message' && previous.type === 'message') {
    return previous.value === next.value && previous.terminal === next.terminal ? previous : next;
  }
  if (next.type === 'activity' && previous.type === 'activity')
    return previous.value === next.value ? previous : next;
  if (next.type === 'tool-group' && previous.type === 'tool-group') {
    const sameValues =
      previous.values.length === next.values.length &&
      previous.values.every((value, index) => value === next.values[index]);
    const samePreviewValues =
      previous.previewValues.length === next.previewValues.length &&
      previous.previewValues.every((value, index) => value === next.previewValues[index]);
    return sameValues && samePreviewValues && sameToolSummary(previous.summary, next.summary)
      ? previous
      : next;
  }
  if (next.type === 'turn-fold' && previous.type === 'turn-fold') {
    const hidden = reconcileChatTimeline(previous.hidden, next.hidden) as ChatFoldedTimelineRow[];
    return previous.createdAt === next.createdAt &&
      previous.ordinal === next.ordinal &&
      previous.turnId === next.turnId &&
      previous.durationMs === next.durationMs &&
      hidden === previous.hidden
      ? previous
      : { ...next, hidden };
  }
  if (next.type === 'working' && previous.type === 'working')
    return previous.startedAt === next.startedAt ? previous : next;
  if (next.type === 'thinking' && previous.type === 'thinking') {
    return previous.createdAt === next.createdAt && previous.ordinal === next.ordinal
      ? previous
      : next;
  }
  return previous;
}

/** Reuses unchanged row identities so one streamed Message cannot invalidate the visible Timeline. */
export function reconcileChatTimeline<T extends ChatTimelineRow>(
  previous: readonly T[],
  next: readonly T[],
): T[] {
  const previousById = new Map(previous.map((row) => [row.id, row]));
  const reconciled = next.map((row) => reconcileTimelineRow(previousById.get(row.id), row) as T);
  return reconciled.length === previous.length &&
    reconciled.every((row, index) => row === previous[index])
    ? (previous as T[])
    : reconciled;
}
