import {
  extractProposedPlan,
  isChatWriterConflict,
  visibleFileChangeActivities,
} from '@hearth/core';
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

/** Durable execution entries replace duplicate native agent tool status rows. */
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
      suppressInterruption?: boolean;
    }
  | { id: string; type: 'activity'; createdAt: string; ordinal: number; value: ChatActivity };

export type ChatToolGroupRow = {
  id: string;
  type: 'tool-group';
  createdAt: string;
  ordinal: number;
  members: OrderedTimelineRow[];
  values: ChatActivity[];
  previewValues: ChatActivity[];
  /** The latest work group still contains unfinished tools or reasoning. */
  live: boolean;
  summary: ChatToolGroupSummary;
};
export type ChatFoldedTimelineRow = OrderedTimelineRow | ChatToolGroupRow;

export interface ChatTurnProgressRow {
  id: string;
  type: 'turn-progress';
  createdAt: string;
  ordinal: number;
  turnId: TurnId;
  tasks: ChatActivity[];
  agents: ChatActivity[];
}

export type ChatTimelineRow =
  | ChatFoldedTimelineRow
  | ChatTurnProgressRow
  | {
      id: string;
      type: 'turn-fold';
      createdAt: string;
      ordinal: number;
      turnId: TurnId;
      durationMs: number | null;
      startedAt?: string;
      expanded?: boolean;
      hidden: ChatFoldedTimelineRow[];
    }
  | { id: string; type: 'working'; createdAt: string; ordinal: number; startedAt: string }
  | { id: string; type: 'worked'; createdAt: string; ordinal: number; durationMs: number }
  | {
      id: string;
      type: 'thinking';
      status: 'thinking' | 'waitingForAgents' | 'stopping';
      createdAt: string;
      ordinal: number;
    };

export interface ChatTimelineOptions {
  /** Group settled progress below the response; the main Chat can dock active tasks. */
  turnProgress?: boolean;
  dockActiveTasks?: boolean;
  /** Child details retain assistant summaries; injected user notifications always stay hidden. */
  includeAgentNotifications?: boolean;
  optimisticMessage?: ChatMessage;
  sendStartedAt?: string;
  expandedTurnIds?: ReadonlySet<TurnId>;
  retainProcessTurnIds?: ReadonlySet<TurnId>;
  /** Explicit disclosure choices and reading holds, owned by the view. */
  disclosureIds?: ReadonlySet<string>;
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
  return formatWorkingDuration(Math.round(duration / 1_000) * 1_000);
}

/** Both stopped-Turn labels use the captured send-to-stop duration, excluding teardown. */
export function chatStopDuration(activity: ChatActivity): number {
  const duration = Number(activity.payload.durationMs);
  return Number.isFinite(duration) ? Math.max(0, duration) : 0;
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
  includeAgentNotifications = false,
): OrderedTimelineRow[] {
  const sourceMessages =
    optimisticMessage && !snapshot.messages.some(({ id }) => id === optimisticMessage.id)
      ? [...snapshot.messages, optimisticMessage]
      : snapshot.messages;
  const messages = visibleChatMessages(sourceMessages).filter(
    (message) =>
      message.source !== 'agent-notification' ||
      (includeAgentNotifications && message.role === 'assistant'),
  );
  const terminalIds = terminalAssistantMessageIds(messages);
  const stoppedTurns = new Set(
    snapshot.activities
      .filter(
        (activity) =>
          activity.eventType === 'chat.turn.stopped' &&
          Boolean(activity.logicalTurnId ?? activity.turnId),
      )
      .map((activity) => activity.logicalTurnId ?? activity.turnId),
  );
  const openCodeTaskTurns = new Set(
    snapshot.activities
      .filter(
        (activity) =>
          activity.eventType === 'opencode.todo.updated' && activity.steps !== undefined,
      )
      .map((activity) => activity.logicalTurnId ?? activity.turnId),
  );
  const isProjectedTaskCall = (activity: ChatActivity): boolean => {
    if (activity.kind !== 'tool' || activity.status !== 'done') return false;
    if (projectedTaskCalls.has(activity.toolCallId ?? activity.itemId ?? '')) return true;
    // OpenCode's session snapshot has no call ID. Only its own successful todo tool is redundant.
    const tool = resolveChatToolPresentation(activity);
    return (
      tool?.toolName === 'todowrite' &&
      openCodeTaskTurns.has(activity.logicalTurnId ?? activity.turnId)
    );
  };
  const projectedTaskCalls = new Set(
    snapshot.activities.flatMap((activity) =>
      activity.kind === 'plan' && Array.isArray(activity.payload.sourceToolCallIds)
        ? activity.payload.sourceToolCallIds.filter((id): id is string => typeof id === 'string')
        : [],
    ),
  );
  return [
    ...messages.map((value) => ({
      id: `message:${value.id}`,
      type: 'message' as const,
      createdAt: value.createdAt,
      ordinal: value.ordinal ?? 0,
      value,
      terminal: terminalIds.has(value.id),
      suppressInterruption: stoppedTurns.has(value.logicalTurnId ?? value.turnId),
    })),
    ...visibleFileChangeActivities(snapshot.activities)
      .filter(
        (activity) =>
          !(activity.kind === 'plan' && activity.steps?.length === 0) &&
          !(activity.eventType === 'claude.todo.updated' && !activity.steps) &&
          !isProjectedTaskCall(activity) &&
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
      // Historical entries can share their owner message's ordinal.
      Number(right.type === 'message' && right.value.role === 'user') -
        Number(left.type === 'message' && left.value.role === 'user') ||
      left.createdAt.localeCompare(right.createdAt) ||
      left.id.localeCompare(right.id),
  );
}

/** Summarizes a tool group by user-visible action and counts edited files only once. */
export function summarizeChatToolGroup(activities: readonly ChatActivity[]): ChatToolGroupSummary {
  const counts = new Map<'read' | 'edit' | 'run' | 'search' | 'tool', number>();
  const editedPaths = new Set<string>();
  let failed = false;
  for (const activity of activities) {
    const tool = resolveChatToolPresentation(activity);
    const commands = tool?.itemType === 'command' ? resolveChatCommandActions(tool) : [];
    const actions = commands.length
      ? commands.map(chatCommandActionKind)
      : [tool?.action ?? 'tool'];
    for (const action of actions) {
      counts.set(
        action,
        (counts.get(action) ?? 0) + (action === 'edit' && tool?.changedFiles?.length ? 0 : 1),
      );
      if (action === 'edit') for (const path of tool?.changedFiles ?? []) editedPaths.add(path);
    }
    failed ||= activity.status === 'failed';
  }
  return {
    actions: [...counts].map(([action, count]) => ({
      action,
      count: count + (action === 'edit' ? editedPaths.size : 0),
    })),
    failed,
  };
}

/** Keeps actionable plans and unresolved interactions outside a completed Turn disclosure. */
function canFold(row: OrderedTimelineRow): boolean {
  if (row.type === 'message') {
    const hasPlan = row.value.proposedPlan || Boolean(extractProposedPlan(row.value.content));
    return row.value.role === 'assistant' && !row.terminal && !hasPlan;
  }
  if (
    row.value.eventType === 'chat.agent.summary' ||
    row.value.eventType === 'chat.turn.stopped' ||
    (row.value.kind === 'plan' && row.value.steps !== undefined)
  )
    return false;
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

/** Explicitly closing a work group also resets its nested details, without affecting other groups. */
export function updateChatToolGroupDisclosure(
  ids: ReadonlySet<string>,
  group: Pick<ChatToolGroupRow, 'id' | 'members'>,
  expanded: boolean,
): Set<string> {
  const next = new Set(ids);
  if (expanded) {
    next.add(group.id);
    next.delete(`collapsed:${group.id}`);
    return next;
  }
  next.delete(group.id);
  next.add(`collapsed:${group.id}`);
  next.delete(`reading:${group.id}`);
  for (const id of next) if (id.startsWith(`held:${group.id}:`)) next.delete(id);
  for (const member of group.members) {
    if (member.type === 'message') next.delete(`reasoning:${member.value.id}`);
    else {
      next.delete(member.value.id);
      // Clear all parsed-action choices, including indices removed by a later tool update.
      for (const id of next)
        if (id.startsWith(`${member.value.id}:command-action:`)) next.delete(id);
    }
  }
  return next;
}

/** Explicitly opened details keep their containing work visible until the reader closes it. */
export function isTimelineMemberInspected(
  row: OrderedTimelineRow,
  ids?: ReadonlySet<string>,
): boolean {
  if (!ids?.size) return false;
  if (row.type === 'message') return ids.has(`reasoning:${row.value.id}`);
  if (ids.has(row.value.id)) return true;
  const tool = resolveChatToolPresentation(row.value);
  return (
    (tool?.itemType === 'command' &&
      resolveChatCommandActions(tool).some((_, index) =>
        ids.has(`${row.value.id}:command-action:${index}`),
      )) ||
    false
  );
}

/** Groups contiguous work once; reasoning-only runs retain their existing presentation. */
function groupTools(rows: readonly OrderedTimelineRow[]): ChatFoldedTimelineRow[] {
  const result: ChatFoldedTimelineRow[] = [];
  let members: OrderedTimelineRow[] = [];
  const flush = () => {
    if (!members.length) return;
    const values = members.flatMap((row) => (row.type === 'activity' ? [row.value] : []));
    const first = members[0]!;
    if (!values.length) result.push(...members);
    else
      result.push({
        id: first.type === 'activity' ? `tool-group:${first.value.id}` : first.id,
        type: 'tool-group',
        createdAt: first.createdAt,
        ordinal: first.ordinal,
        members,
        values,
        previewValues: [],
        live: false,
        summary: summarizeChatToolGroup(values),
      });
    members = [];
  };
  for (const row of rows) {
    const work =
      (row.type === 'activity' && isChatToolActivity(row.value)) ||
      (row.type === 'message' &&
        row.value.role === 'assistant' &&
        row.value.stream === 'reasoning');
    if (!work) {
      flush();
      result.push(row);
      continue;
    }
    const member = row;
    const last = members.at(-1);
    if (
      last &&
      (last.value.logicalTurnId ?? last.value.turnId) !==
        (member.value.logicalTurnId ?? member.value.turnId)
    )
      flush();
    members.push(member);
  }
  flush();
  return result;
}

/** Folds answered work while preserving source group identities and explicit reading choices. */
function foldAnsweredTurns(
  rows: OrderedTimelineRow[],
  snapshot: ChatThreadSnapshot,
  options: ChatTimelineOptions,
): ChatTimelineRow[] {
  const activeTurnId =
    snapshot.thread?.status === 'running' ? activeChatTaskTurn(snapshot) : undefined;
  const grouped = groupTools(rows);
  const membersByTurn = new Map<TurnId, ChatFoldedTimelineRow[]>();
  for (const row of grouped) {
    const value = row.type === 'tool-group' ? row.members[0]!.value : row.value;
    const turnId = value.logicalTurnId ?? value.turnId;
    if (turnId) {
      const members = membersByTurn.get(turnId) ?? [];
      members.push(row);
      membersByTurn.set(turnId, members);
    }
  }
  const folds = new Map<string, Extract<ChatTimelineRow, { type: 'turn-fold' }>>();
  const hiddenIds = new Set<string>();
  for (const [turnId, members] of membersByTurn) {
    // Keep the entire active turn visible; only settled turns have an outer disclosure.
    if (turnId === activeTurnId) continue;
    const awaitingInteraction = (snapshot.pendingInteractions ?? snapshot.activities).some(
      (activity) =>
        (!activity.turnId || (activity.logicalTurnId ?? activity.turnId) === turnId) &&
        (activity.kind === 'approval' || activity.kind === 'user-input') &&
        (activity.status === 'pending' || activity.status === 'running'),
    );
    const terminal = members.findLast(
      (row) => row.type === 'message' && row.terminal && row.value.status !== 'streaming',
    );
    if (!terminal || terminal.type !== 'message') continue;
    const canHide = (row: ChatFoldedTimelineRow): boolean => {
      if (row.type === 'tool-group')
        return (
          !awaitingInteraction &&
          row.members.every(
            (member) =>
              member.value.status !== 'running' &&
              member.value.status !== 'pending' &&
              member.value.status !== 'streaming',
          )
        );
      if (
        row.type === 'activity' &&
        (row.value.status === 'pending' || row.value.status === 'running')
      )
        return false;
      return canFold(row);
    };
    const hidden = members.filter((row) => row !== terminal && canHide(row));
    const latest =
      snapshot.thread?.latestTurn?.turnId === turnId ? snapshot.thread.latestTurn : undefined;
    const user = members.find((row) => row.type === 'message' && row.value.role === 'user');
    const first =
      members.find((row) => row.type !== 'message' || row.value.role !== 'user') ?? terminal;
    const timing = terminal.value.turnTiming;
    const start =
      latest?.startedAt ??
      latest?.requestedAt ??
      timing?.startedAt ??
      user?.createdAt ??
      first.createdAt;
    const elapsed =
      Date.parse(latest?.completedAt ?? timing?.completedAt ?? terminal.value.updatedAt) -
      Date.parse(start);
    const ids = options.disclosureIds;
    // A detail reopened after group collapse is a newer reading choice. Keep it visible
    // through completion and prose; closing the group already clears older nested choices.
    const inspected = hidden.some((row) =>
      row.type === 'tool-group'
        ? row.members.some((member) => isTimelineMemberInspected(member, ids)) ||
          (!ids?.has(`collapsed:${row.id}`) && (ids?.has(row.id) || ids?.has(`reading:${row.id}`)))
        : isTimelineMemberInspected(row, ids),
    );
    const expanded =
      !ids?.has(`collapsed:${turnId}`) &&
      Boolean(
        options.expandedTurnIds?.has(turnId) ||
        inspected ||
        options.retainProcessTurnIds?.has(turnId),
      );
    folds.set(first.id, {
      id: `turn-fold:${turnId}`,
      type: 'turn-fold',
      createdAt: start,
      ordinal: first.ordinal,
      turnId,
      durationMs: Number.isFinite(elapsed) && elapsed >= 0 ? elapsed : null,
      hidden,
      expanded,
    });
    for (const row of hidden) hiddenIds.add(row.id);
  }
  const result: ChatTimelineRow[] = [];
  for (const row of grouped) {
    const fold = folds.get(row.id);
    if (fold) {
      result.push(fold);
      if (fold.expanded) result.push(...fold.hidden);
    }
    if (!hiddenIds.has(row.id)) result.push(row);
  }
  return result;
}

/** Projects unfinished calls separately from the complete work history. */
function toolGroupPreviewActivities(
  rows: readonly ChatTimelineRow[],
  activeTurnId: TurnId | null | undefined,
): ChatTimelineRow[] {
  let laterToolGroup = false;
  const projected = [...rows];
  for (let index = projected.length - 1; index >= 0; index -= 1) {
    const row = projected[index]!;
    if (row.type !== 'tool-group') continue;
    const belongsToActiveTurn =
      activeTurnId != null &&
      row.members.some(
        (member) => (member.value.logicalTurnId ?? member.value.turnId) === activeTurnId,
      );
    const unfinished = row.members.some(
      (member) =>
        member.value.status === 'pending' ||
        member.value.status === 'running' ||
        member.value.status === 'streaming',
    );
    const live = belongsToActiveTurn && !laterToolGroup && unfinished;
    // Completed calls remain in history; only unfinished calls appear automatically.
    const previewValues = belongsToActiveTurn
      ? row.values.filter(
          (activity) => activity.status === 'pending' || activity.status === 'running',
        )
      : [];
    projected[index] = { ...row, live, previewValues };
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
    const agents: ChatTimelineRow[] = [];
    const stops: ChatTimelineRow[] = [];
    const preceding: ChatTimelineRow[] = [];
    for (const row of segment) {
      const plan =
        row.type === 'message' &&
        row.value.role === 'assistant' &&
        (row.value.proposedPlan || Boolean(extractProposedPlan(row.value.content)));
      if (row.type === 'activity' && row.value.eventType === 'chat.turn.stopped') stops.push(row);
      else if (row.type === 'activity' && row.value.eventType === 'chat.agent.summary')
        agents.push(row);
      else if (plan && row.type === 'message') plans.push(row);
      else preceding.push(row);
    }
    result.push(...preceding, ...plans, ...agents, ...stops);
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
    orderedRows(snapshot, options.optimisticMessage, options.includeAgentNotifications),
  );
  const rows = foldAnsweredTurns(ordered, snapshot, options);
  const running = snapshot.thread?.status === 'running' || options.optimisticMessage !== undefined;
  const manualCompactionRunning = snapshot.activities.some(
    (activity) =>
      activity.kind === 'compaction' &&
      activity.status === 'running' &&
      activity.payload.trigger === 'manual' &&
      !activity.turnId,
  );
  let thinkingRow: Extract<ChatTimelineRow, { type: 'thinking' }> | undefined;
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
    const hasLiveFold = rows.some((row) => row.type === 'turn-fold' && row.startedAt);
    if (!hasLiveFold)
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
    // Inspect unfurled rows: disclosure state must not change whether a response is streaming.
    const hasStreamingResponse =
      !options.optimisticMessage &&
      ordered.some(
        (row) =>
          row.type === 'message' &&
          row.value.role === 'assistant' &&
          row.value.status === 'streaming' &&
          Boolean(row.value.content.trim()) &&
          (row.value.turnId
            ? row.value.turnId === snapshot.thread.activeTurnId
            : row.ordinal > (rows[lastUserIndex]?.ordinal ?? -1)),
      );
    const hasRunningCompaction = snapshot.activities.some(
      (activity) => activity.kind === 'compaction' && activity.status === 'running',
    );
    const phase = snapshot.thread.agentTurn?.phase;
    const status =
      phase === 'stopping'
        ? 'stopping'
        : phase === 'waiting-agents'
          ? 'waitingForAgents'
          : 'thinking';
    // Explicit lifecycle phases remain visible while buffered output or interactions settle.
    if (
      status === 'stopping' ||
      (!hasPendingInteraction &&
        !hasRunningCompaction &&
        (status === 'waitingForAgents' || !hasStreamingResponse))
    )
      thinkingRow = {
        id: 'thinking:active-turn',
        type: 'thinking',
        status,
        createdAt: startedAt,
        ordinal: (ordered.at(-1)?.ordinal ?? ordinal) + 0.01,
      };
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
        : row.type === 'tool-group'
          ? row.members.some(
              ({ value }) => (value.logicalTurnId ?? value.turnId) === settled.turnId,
            )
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
  // A user-visible Turn exists before the Provider assigns an ID. Its durable stop
  // record supplies a header even for fast cancellation and older activity-only history.
  for (const activity of snapshot.activities) {
    if (activity.eventType !== 'chat.turn.stopped') continue;
    const stopIndex = rows.findIndex(
      (row) => row.type === 'activity' && row.value.id === activity.id,
    );
    if (stopIndex < 0) continue;
    const turnId = activity.logicalTurnId ?? activity.turnId;
    const durationMs = chatStopDuration(activity);
    const foldIndex = turnId
      ? rows.findIndex((row) => row.type === 'turn-fold' && row.turnId === turnId)
      : -1;
    if (foldIndex >= 0) {
      const fold = rows[foldIndex]!;
      if (fold.type === 'turn-fold')
        rows[foldIndex] = { ...fold, durationMs, startedAt: undefined };
      continue;
    }
    const userIndex = rows.findLastIndex(
      (row, index) =>
        index < stopIndex &&
        row.type === 'message' &&
        row.value.role === 'user' &&
        (!turnId || (row.value.logicalTurnId ?? row.value.turnId) === turnId),
    );
    const firstResponseIndex = turnId
      ? rows.findIndex((row) =>
          row.type === 'message' || row.type === 'activity'
            ? (row.value.logicalTurnId ?? row.value.turnId) === turnId
            : row.type === 'tool-group' &&
              row.members.some(
                (member) => (member.value.logicalTurnId ?? member.value.turnId) === turnId,
              ),
        )
      : stopIndex;
    rows.splice(
      userIndex >= 0 ? userIndex + 1 : firstResponseIndex >= 0 ? firstResponseIndex : stopIndex,
      0,
      {
        id: `worked:${activity.id}`,
        type: 'worked',
        createdAt: activity.createdAt,
        ordinal: activity.ordinal,
        durationMs,
      },
    );
  }
  const grouped = placePlansAtTurnEnd(rows);
  const activeTurnId = running
    ? snapshot.thread?.latestTurn?.state === 'running'
      ? snapshot.thread.latestTurn.turnId
      : snapshot.thread?.activeTurnId
    : undefined;
  const projected = toolGroupPreviewActivities(grouped, activeTurnId);
  const result = options.turnProgress
    ? placeTurnProgress(projected, activeChatTaskTurn(snapshot), options.dockActiveTasks)
    : projected;
  // Append after all grouping and plan placement so the live indicator stays at the tail.
  if (thinkingRow) result.push(thinkingRow);
  return result;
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
    return previous.value === next.value &&
      previous.terminal === next.terminal &&
      previous.suppressInterruption === next.suppressInterruption
      ? previous
      : next;
  }
  if (next.type === 'activity' && previous.type === 'activity')
    return previous.value === next.value ? previous : next;
  if (next.type === 'turn-progress' && previous.type === 'turn-progress') {
    return previous.tasks.length === next.tasks.length &&
      previous.tasks.every((task, index) => task === next.tasks[index]) &&
      previous.agents.length === next.agents.length &&
      previous.agents.every((agent, index) => agent === next.agents[index])
      ? previous
      : next;
  }
  if (next.type === 'tool-group' && previous.type === 'tool-group') {
    const sameValues =
      previous.values.length === next.values.length &&
      previous.values.every((value, index) => value === next.values[index]);
    const samePreviewValues =
      previous.previewValues.length === next.previewValues.length &&
      previous.previewValues.every((value, index) => value === next.previewValues[index]);
    return previous.live === next.live &&
      sameValues &&
      samePreviewValues &&
      previous.members.length === next.members.length &&
      previous.members.every((member, index) => member.value === next.members[index]?.value) &&
      sameToolSummary(previous.summary, next.summary)
      ? previous
      : next;
  }
  if (next.type === 'turn-fold' && previous.type === 'turn-fold') {
    const hidden = reconcileChatTimeline(previous.hidden, next.hidden) as ChatFoldedTimelineRow[];
    return previous.createdAt === next.createdAt &&
      previous.ordinal === next.ordinal &&
      previous.turnId === next.turnId &&
      previous.durationMs === next.durationMs &&
      previous.startedAt === next.startedAt &&
      previous.expanded === next.expanded &&
      hidden === previous.hidden
      ? previous
      : { ...next, hidden };
  }
  if (next.type === 'working' && previous.type === 'working')
    return previous.startedAt === next.startedAt ? previous : next;
  if (next.type === 'worked' && previous.type === 'worked')
    return previous.durationMs === next.durationMs ? previous : next;
  if (next.type === 'thinking' && previous.type === 'thinking') {
    return previous.status === next.status &&
      previous.createdAt === next.createdAt &&
      previous.ordinal === next.ordinal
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

/** Uses the logical turn while the provider continues work through child agents. */
export function activeChatTaskTurn(snapshot: ChatThreadSnapshot): TurnId | undefined {
  return (
    snapshot.thread.agentTurn?.logicalTurnId ??
    snapshot.thread.activeTurnId ??
    (snapshot.thread.latestTurn?.state === 'running'
      ? snapshot.thread.latestTurn.turnId
      : undefined)
  );
}

export function activeChatTaskPlans(snapshot: ChatThreadSnapshot): ChatActivity[] {
  const turnId = activeChatTaskTurn(snapshot);
  return turnId
    ? snapshot.activities.filter(
        (activity) =>
          (activity.logicalTurnId ?? activity.turnId) === turnId &&
          activity.kind === 'plan' &&
          Boolean(activity.steps?.length),
      )
    : [];
}

/** Keep live progress in place, and gather settled progress once at the turn's end. */
function placeTurnProgress(
  rows: ChatTimelineRow[],
  activeTurnId?: TurnId,
  dockActiveTasks = false,
): ChatTimelineRow[] {
  const details = new Map<TurnId, ChatTurnProgressRow>();
  const remaining = rows.filter((row) => {
    if (row.type !== 'activity') return true;
    const task = row.value.kind === 'plan' && Boolean(row.value.steps?.length);
    const agent = row.value.eventType === 'chat.agent.summary';
    const turnId = row.value.logicalTurnId ?? row.value.turnId;
    if (!turnId || (!task && !agent)) return true;
    if (turnId === activeTurnId) return !(task && dockActiveTasks);
    let entry = details.get(turnId);
    if (!entry) {
      entry = {
        id: `turn-progress:${turnId}`,
        type: 'turn-progress',
        createdAt: row.createdAt,
        ordinal: row.ordinal,
        turnId,
        tasks: [],
        agents: [],
      };
      details.set(turnId, entry);
    }
    (task ? entry.tasks : entry.agents).push(row.value);
    return false;
  });
  // Locate the last visible row of each turn, including tool-only and interrupted turns.
  const last = new Map<TurnId, number>();
  rows.forEach((row, index) => {
    if (row.type === 'activity' && row.value.eventType === 'chat.turn.stopped') return;
    const turnId =
      row.type === 'message' || row.type === 'activity'
        ? (row.value.logicalTurnId ?? row.value.turnId)
        : row.type === 'turn-fold'
          ? row.turnId
          : row.type === 'tool-group'
            ? (row.members[0]?.value.logicalTurnId ?? row.members[0]?.value.turnId)
            : undefined;
    if (turnId) last.set(turnId, index);
  });
  const result: ChatTimelineRow[] = [];
  const visible = new Set(remaining);
  rows.forEach((row, index) => {
    if (visible.has(row)) result.push(row);
    for (const [turnId, entry] of details) {
      if (last.get(turnId) === index) result.push(entry);
    }
  });
  for (const [turnId, entry] of details) if (!last.has(turnId)) result.push(entry);
  return result;
}

/** A progress row owns the changes footer, keeping it below both independent groups. */
export function turnHasProgress(rows: readonly ChatTimelineRow[], turnId?: TurnId): boolean {
  return (
    turnId !== undefined &&
    rows.some(
      (row) =>
        (row.type === 'turn-progress' && row.turnId === turnId) ||
        (row.type === 'activity' &&
          row.value.eventType === 'chat.agent.summary' &&
          (row.value.logicalTurnId ?? row.value.turnId) === turnId),
    )
  );
}

/** A settled agent summary owns the turn's changes footer below its agent list. */
export function turnHasAgentSummary(
  rows: readonly ChatTimelineRow[],
  turnId: TurnId | undefined,
): boolean {
  return (
    turnId !== undefined &&
    rows.some(
      (row) =>
        row.type === 'activity' &&
        row.value.eventType === 'chat.agent.summary' &&
        (row.value.logicalTurnId ?? row.value.turnId) === turnId,
    )
  );
}
