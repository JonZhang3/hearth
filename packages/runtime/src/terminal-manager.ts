import { resolveScriptWorkingDirectory } from './script-working-directory.ts';
import { terminalTrace } from './terminal-diagnostics';
import type { ResourceTerminateResult } from '@hearth/contracts';
import { removeWorkspaceTabFromSession } from '@hearth/core';
import { randomUUID } from 'node:crypto';
import { access } from 'node:fs/promises';
import { homedir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import {
  type TerminalAgentManageInput,
  type TerminalLayoutNode,
  TerminalSessionIdSchema,
  TerminalLinkResolutionIdSchema,
  TerminalSessionSchema,
  TerminalTabSchema,
  type TerminalAckDataParams,
  type TerminalClearParams,
  type TerminalClearResult,
  type TerminalClassifyLinkTargetParams,
  type TerminalCloseParams,
  type TerminalCloseGuardParams,
  type TerminalCloseGuardResult,
  type TerminalCloseResult,
  type TerminalCloseTabParams,
  type TerminalCloseTabResult,
  type TerminalCreateParams,
  type TerminalCreateResult,
  type TerminalProviderTabCreateInput,
  type TerminalProviderTabCreateResult,
  type TerminalGetSnapshotParams,
  type TerminalListParams,
  type TerminalListResult,
  type TerminalReadyParams,
  type TerminalLinkClassification,
  type TerminalLinkTarget,
  type TerminalResizeParams,
  type TerminalResolveLinkTargetParams,
  type TerminalSession,
  type TerminalSetVisibilityParams,
  type TerminalShutdownAllResult,
  type TerminalSignalParams,
  type TerminalSnapshot,
  type TerminalWriteParams,
  type TerminalWriteResult,
  type TerminalAnnotationDraftParams,
  type TerminalAnnotationDraftResult,
  type TerminalClipboardImageParams,
  type TerminalClipboardImageResult,
  type RuntimeInstanceId,
  type WorkspaceSession,
  type WorkspaceAgentSummary,
  type ProviderAccountId,
  type ProviderInstanceId,
} from '@hearth/contracts';
import { createTerminalTab, insertWorkspaceTab, normalizeWorkspaceSession } from '@hearth/core';
import { HearthRuntimeError } from './errors.ts';
import { providerBaseEnvironment } from './provider-base-environment.ts';
import {
  readAgentConfigEnvironment,
  readAgentShellConfigEnvironment,
} from './agent-session-bridge.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import { HeadlessTerminalModel, SNAPSHOT_TOO_LARGE_MESSAGE } from './headless-terminal-model.ts';
import { ResourceOwnershipRegistry } from './resource-ownership-registry.ts';
import type { RuntimeStorage, TerminalAgentRecoveryRecord } from './storage.ts';
import { TerminalHistoryStore } from './terminal-history.ts';
import {
  LocalExecutionTargetAdapter,
  SystemOpenSshExecutionTargetAdapter,
  WslExecutionTargetAdapter,
  inferTerminalExit,
  type ExecutionTargetAdapter,
  type TerminalProcessHandle,
} from './terminal-execution-target.ts';
import { TerminalOutputFlow } from './terminal-output-flow.ts';
import { TerminalOsc133Scanner } from './terminal-osc133.ts';
import { TerminalInputBoundaryScanner } from './terminal-input-boundary.ts';
import { TerminalOperationQueue } from './terminal-operation-queue.ts';
import {
  buildScriptCommandSubmission,
  observeMarkerlessScriptForeground,
} from './terminal-script-command.ts';
import {
  removeTerminalAnnotationScreenshots,
  stageTerminalAnnotationScreenshots,
} from './terminal-annotation-files.ts';
import { classifyTerminalLinkTarget, resolveTerminalLinkTarget } from './terminal-link-target.ts';
import type { SshTargetManager } from './ssh-target-manager.ts';
import { AgentSessionBridge, buildAgentResumeArgv } from './agent-session-bridge.ts';
import { mergeAgentChatTitle, nativeSessionTitle } from './agent-session-title.ts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import type { SessionSnapshotStore } from './session-store.ts';

const CLOSE_GRACE_MS = 2_000;
const CLOSE_CONFIRM_MS = 5_000;
const CLOSE_HANGUP_GRACE_MS = 250;
const AGENT_RECOVERY_AUDIT_MS = 10_000;
const TERMINAL_LINK_RESOLUTION_TTL_MS = 5 * 60_000;
const MAX_TERMINAL_LINK_RESOLUTIONS = 256;
const AGENT_FALLBACK_INSPECTION_MS = 2_000;
const SCRIPT_FALLBACK_INSPECTION_MS = 1_200;
const SCRIPT_SHELL_READY_TIMEOUT_MS = 5_000;

type AgentInspectionReason =
  'command-started' | 'command-finished' | 'input-boundary' | 'fallback' | 'audit' | 'visible';

/** Removes control characters and bounds OSC titles before they cross the Runtime boundary. */
function normalizeTerminalTitle(value: string): string | undefined {
  const title = value
    .replace(/^((?:π|Pi)\s+)?[\u2800-\u28ff]\s*/u, '$1')
    .replace(/[\u0000-\u001f\u007f]/gu, ' ')
    .replace(/\s+/gu, ' ')
    .trim()
    .slice(0, 128);
  return title || undefined;
}

interface TerminalLinkResolution {
  readonly pathText: string;
  readonly cwd: string;
  readonly createdAt: number;
}

/** Unfinished or failed recovery launches remain retryable until the user closes the Tab. */
export function shouldRetainInactiveAgentRecovery(
  status: TerminalAgentRecoveryRecord['status'],
): boolean {
  return status === 'claimed' || status === 'failed';
}

/** Replays prior ANSI only when no Provider-native resume will redraw the conversation. */
export function shouldReplayPriorTerminalHistory(
  recoveryPrepared: boolean,
  recoveryLaunchFailed: boolean,
): boolean {
  return !recoveryPrepared || recoveryLaunchFailed;
}

/** Resolves when the process exits or the bounded wait expires. */
export async function waitForExitOrTimeout(
  exitPromise: Promise<void>,
  timeoutMs: number,
): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      exitPromise.then(() => true),
      new Promise<boolean>((resolve) => {
        timer = setTimeout(() => resolve(false), timeoutMs);
      }),
    ]);
  } finally {
    if (timer) clearTimeout(timer);
  }
}

interface ManagedSession {
  releaseMcp?: () => void;
  session: TerminalSession;
  shellName: string;
  process: TerminalProcessHandle;
  model: HeadlessTerminalModel;
  flow: TerminalOutputFlow;
  output: TerminalOperationQueue;
  closePromise?: Promise<TerminalCloseResult>;
  exitPromise: Promise<void>;
  resolveExit: () => void;
  closingReason?: 'user-closed' | 'application-shutdown';
  exitQueued: boolean;
  forced: boolean;
  disposeData: () => void;
  disposeExit: () => void;
  disposeTitle: () => void;
  bridgeToken?: string;
  /** Provider instance and managed account whose credentials the launched CLI uses. */
  providerAccount?: { instanceId: ProviderInstanceId; accountId: ProviderAccountId };
  osc133: TerminalOsc133Scanner;
  inputBoundary: TerminalInputBoundaryScanner;
  agentInspectionGeneration: number;
  agentInspectionTimer?: ReturnType<typeof setTimeout>;
  agentFallbackTimer?: ReturnType<typeof setTimeout>;
  agentExitConfirmed: boolean;
  agentTitleRefreshGeneration: number;
  agentTitleRefreshPending: boolean;
  linkResolutions: Map<string, TerminalLinkResolution>;
  scriptRunId?: string;
  scriptCommand?: string;
  scriptLaunchArmed: boolean;
  scriptPromptReady: boolean;
  scriptCommandStarted: boolean;
  scriptCompletionArmed: boolean;
  scriptForegroundObserved: boolean;
  scriptSubmitTimer?: ReturnType<typeof setTimeout>;
  scriptInspectionTimer?: ReturnType<typeof setTimeout>;
}

interface PendingScriptLaunch {
  workingDirectory?: string;
  runId: string;
  command: string;
}

export interface TerminalScriptLifecycle {
  started(runId: string, sessionId: TerminalSession['id']): void;
  finished(runId: string): void;
}

/** Deep Runtime Module for PTY lifecycle, recovery state, output credit, and ownership. */
export class TerminalManager {
  readonly ownership = new ResourceOwnershipRegistry();
  private readonly sessions = new Map<string, ManagedSession>();
  private readonly sessionsByPane = new Map<string, string>();
  private readonly creates = new Map<string, Promise<TerminalCreateResult>>();
  private readonly pendingProviderLaunches = new Map<string, ProviderInstanceId>();
  private readonly pendingScriptLaunches = new Map<string, PendingScriptLaunch>();
  private readonly cancelledScriptLaunches = new Set<string>();
  private readonly adapters = new Map<string, ExecutionTargetAdapter>();
  private readonly history: TerminalHistoryStore;
  private readonly recoveryAttemptedPaneKeys = new Set<string>();
  private readonly recoveryAuditTimer: ReturnType<typeof setInterval>;
  private recoveryAuditRunning = false;
  // Shutdown owns recovery checkpoints once process teardown can begin.
  private shuttingDown = false;
  private termination?: Promise<ResourceTerminateResult>;
  private readonly retiredTabs = new Set<string>();
  private scriptLifecycle?: TerminalScriptLifecycle;

  constructor(
    private readonly runtimeInstanceId: RuntimeInstanceId,
    private readonly storage: RuntimeStorage,
    private readonly events: RuntimeEventBus,
    private readonly sshTargets: SshTargetManager,
    historyPath: string,
    private readonly agentBridge: AgentSessionBridge,
    private readonly resolveProviderLaunch: (
      instanceId: ProviderInstanceId,
      cwd: string,
      accountId?: ProviderAccountId | null,
      purpose?: 'new' | 'resume',
    ) => ProviderTerminalLaunch | Promise<ProviderTerminalLaunch>,
    private readonly prepareProviderMcp?: (
      instanceId: ProviderInstanceId,
      launch: ProviderTerminalLaunch,
      sessionId: string,
      cwd: string,
    ) => Promise<ProviderTerminalLaunch>,
    private readonly ensureReady?: () => Promise<void>,
  ) {
    this.history = new TerminalHistoryStore(historyPath);
    for (const adapter of [
      new LocalExecutionTargetAdapter(join(dirname(historyPath), 'agent-runners')),
      new WslExecutionTargetAdapter(),
      new SystemOpenSshExecutionTargetAdapter(sshTargets),
    ]) {
      this.adapters.set(adapter.kind, adapter);
    }
    this.recoveryAuditTimer = setInterval(
      () => void this.auditAgentRecoveryRecords(),
      AGENT_RECOVERY_AUDIT_MS,
    );
    this.recoveryAuditTimer.unref?.();
    this.agentBridge.onUpdate?.((update) => {
      const managed = [...this.sessions.values()].find(
        (candidate) => candidate.bridgeToken === update.token,
      );
      if (!managed || managed.session.state !== 'running') return;
      const previous = managed.session.agent;
      if (!previous && update.ended) return;
      if (!previous && managed.agentExitConfirmed) {
        void this.inspectAgentForeground(managed, 0, 'visible', [1_200, 6_000]);
        return;
      }
      const agentIdentityChanged = Boolean(
        (previous && previous.kind !== update.kind) ||
        (update.providerSessionId && previous?.providerSessionId !== update.providerSessionId),
      );
      if (agentIdentityChanged) {
        // A lookup for the old native session must not consume the new session's opportunity.
        managed.agentTitleRefreshGeneration += 1;
        managed.agentTitleRefreshPending = false;
      }
      const generation =
        previous?.kind === update.kind && !agentIdentityChanged
          ? previous.generation
          : (previous?.generation ?? 0) + 1;
      const resetTurn = agentIdentityChanged || update.resetTurn;
      const title = mergeAgentChatTitle(
        previous?.chatTitle && previous.chatTitleSource
          ? { title: previous.chatTitle, source: previous.chatTitleSource }
          : undefined,
        update.chatTitle && update.chatTitleSource
          ? { title: update.chatTitle, source: update.chatTitleSource }
          : undefined,
        agentIdentityChanged,
      );
      const providerSessionId =
        update.providerSessionId ??
        (agentIdentityChanged ? undefined : previous?.providerSessionId);
      const lastAssistantMessage =
        update.lastAssistantMessage ?? (resetTurn ? undefined : previous?.lastAssistantMessage);
      const toolName = update.toolName ?? (resetTurn ? undefined : previous?.toolName);
      const toolInput = update.toolInput ?? (resetTurn ? undefined : previous?.toolInput);
      const updatedAt = new Date().toISOString();
      const repeatedAssistantMessage = Boolean(
        update.lastAssistantMessage &&
        previous?.lastAssistantMessage === update.lastAssistantMessage &&
        !resetTurn,
      );
      const lastResponseAt = update.lastAssistantMessage
        ? repeatedAssistantMessage
          ? previous?.lastResponseAt
          : (update.lastAssistantMessageAt ??
            (update.replayed ? previous?.lastResponseAt : updatedAt))
        : agentIdentityChanged
          ? undefined
          : previous?.lastResponseAt;
      const completedAt =
        update.activity === 'done' && update.replayed !== true
          ? previous?.activity === 'done' && !resetTurn
            ? (previous.completedAt ?? updatedAt)
            : updatedAt
          : resetTurn
            ? undefined
            : previous?.completedAt;
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        ...(isShellFallbackTitle(
          managed.session.terminalTitle,
          managed.shellName,
          managed.session.cwd,
        )
          ? { terminalTitle: undefined }
          : {}),
        agent: {
          kind: update.kind,
          activity:
            update.metadataOnly && !agentIdentityChanged
              ? (previous?.activity ?? 'idle')
              : update.activity,
          generation,
          statusSequence: (previous?.statusSequence ?? 0) + 1,
          updatedAt,
          ...(lastResponseAt ? { lastResponseAt } : {}),
          ...(completedAt ? { completedAt } : {}),
          ...(update.modelId
            ? { modelId: update.modelId }
            : !agentIdentityChanged && previous?.modelId
              ? { modelId: previous.modelId }
              : {}),
          ...(providerSessionId ? { providerSessionId } : {}),
          ...((!agentIdentityChanged ||
            (previous?.kind === update.kind && !previous.providerSessionId)) &&
          previous?.customTitle
            ? { customTitle: previous.customTitle }
            : {}),
          ...(title ? { chatTitle: title.title, chatTitleSource: title.source } : {}),
          titleReadState:
            !agentIdentityChanged || (previous?.kind === update.kind && !previous.providerSessionId)
              ? previous?.titleReadState
              : undefined,
          ...(lastAssistantMessage ? { lastAssistantMessage } : {}),
          ...(update.interactionMessage
            ? { interactionMessage: update.interactionMessage }
            : update.metadataOnly && !agentIdentityChanged && previous?.interactionMessage
              ? { interactionMessage: previous.interactionMessage }
              : {}),
          ...(toolName ? { toolName } : {}),
          ...(toolInput ? { toolInput } : {}),
          ...(update.replayed ||
          (update.metadataOnly && !agentIdentityChanged && previous?.replayed)
            ? { replayed: true }
            : {}),
        },
      });
      const currentAgent = managed.session.agent!;
      let readTitle = false;
      if (!update.replayed && !update.metadataOnly) {
        if (!currentAgent.titleReadState && update.userSubmitted)
          currentAgent.titleReadState = 'pending';
        const settled =
          update.activity === 'done' ||
          update.activity === 'failed' ||
          update.activity === 'interrupted' ||
          update.ended;
        if (currentAgent.titleReadState === 'pending' && settled) {
          currentAgent.titleReadState = 'consumed';
          readTitle =
            update.activity === 'done' &&
            !update.ended &&
            !currentAgent.customTitle &&
            !(
              currentAgent.chatTitleSource === 'native' &&
              nativeSessionTitle(currentAgent.chatTitle)
            ) &&
            managed.session.target.kind === 'local';
        }
      }
      // Persist consumption before I/O, including failed/interrupted first turns.
      this.publishSession(managed.session);
      if (readTitle) void this.refreshAgentChatTitle(managed).catch(() => undefined);
      this.syncFallbackInspection(managed);
    });
  }

  setScriptLifecycle(lifecycle: TerminalScriptLifecycle): void {
    this.scriptLifecycle = lifecycle;
  }

  registerScriptLaunch(
    input: Pick<TerminalCreateParams, 'workspaceId' | 'tabId' | 'paneId'> & PendingScriptLaunch,
  ): void {
    if (this.termination || this.shuttingDown)
      throw new HearthRuntimeError(
        'TERMINAL_SERVICE_BUSY',
        'Terminal management is in progress.',
        true,
      );
    this.pendingScriptLaunches.set(this.paneKey(input), {
      runId: input.runId,
      command: input.command,
      workingDirectory: input.workingDirectory,
    });
  }

  cancelScriptLaunch(runId: string): void {
    let removed = false;
    for (const [key, launch] of this.pendingScriptLaunches) {
      if (launch.runId !== runId) continue;
      this.pendingScriptLaunches.delete(key);
      removed = true;
    }
    if (!removed) this.cancelledScriptLaunches.add(runId);
  }

  interruptScriptRun(runId: string): boolean {
    const managed = [...this.sessions.values()].find(
      (candidate) => candidate.scriptRunId === runId && candidate.session.state === 'running',
    );
    if (!managed) return false;
    if (!managed.scriptCommandStarted) {
      this.finishScriptRun(managed);
      return true;
    }
    managed.process.write('\x03');
    return true;
  }

  /** Renames one native Agent or closes its Pane without affecting sibling processes. */
  async manageAgent(
    input: TerminalAgentManageInput,
    snapshots: SessionSnapshotStore,
  ): Promise<WorkspaceSession> {
    const managed = this.require(input.sessionId);
    const agent = managed.session.agent;
    if (!agent || agent.providerSessionId !== input.providerSessionId)
      throw new HearthRuntimeError('AGENT_SESSION_CHANGED', 'The Agent conversation has changed.');
    const { workspaceId, tabId, paneId } = managed.session;
    if (input.action === 'rename') {
      if (!input.title) throw new HearthRuntimeError('AGENT_TITLE_REQUIRED', 'Enter a title.');
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        agent: { ...agent, customTitle: input.title },
      });
      this.publishSession(managed.session);
      return snapshots.getWorkspace(workspaceId);
    }
    await this.close({
      sessionId: input.sessionId,
      deleteHistory: true,
      confirmedRunningProcess: true,
    });
    const current = snapshots.getWorkspace(workspaceId);
    const tab = current.tabs.find((item) => item.id === tabId);
    const parsed = TerminalTabSchema.safeParse(tab);
    if (!parsed.success) return current;
    const remaining = parsed.data.panes.filter((pane) => pane.id !== paneId);
    if (!remaining.length)
      return snapshots.updateWorkspace(removeWorkspaceTabFromSession(current, tabId) ?? current);
    const remove = (node: TerminalLayoutNode): TerminalLayoutNode | null => {
      if (node.kind === 'leaf') return node.paneId === paneId ? null : node;
      const first = remove(node.first),
        second = remove(node.second);
      return first && second ? { ...node, first, second } : (first ?? second);
    };
    return snapshots.updateWorkspace({
      ...current,
      tabs: current.tabs.map((item) =>
        item.id === tabId
          ? {
              ...parsed.data,
              panes: remaining,
              layout: remove(parsed.data.layout)!,
              activePaneId:
                parsed.data.activePaneId === paneId ? remaining[0]!.id : parsed.data.activePaneId,
            }
          : item,
      ),
    });
  }

  /** Stops presenting stale hook activity without discarding resumable Agent identity. */
  suspendAgentStatusUpdates(): void {
    const updatedAt = new Date().toISOString();
    for (const managed of this.sessions.values()) {
      const agent = managed.session.agent;
      if (!agent || agent.activity === 'unknown') continue;
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        agent: {
          ...agent,
          activity: 'unknown',
          statusSequence: agent.statusSequence + 1,
          updatedAt,
        },
      });
      this.publishSession(managed.session);
    }
  }

  /** Creates a persisted Terminal tab and registers its one-shot Provider launch inside Runtime memory. */
  createProviderTab(
    input: TerminalProviderTabCreateInput,
    sessions: SessionSnapshotStore,
    title: string,
  ): TerminalProviderTabCreateResult {
    if (this.termination || this.shuttingDown)
      throw new HearthRuntimeError(
        'TERMINAL_SERVICE_BUSY',
        'Terminal management is in progress.',
        true,
      );
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available') {
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    }
    const current = sessions.getWorkspace(input.workspaceId);
    if (current.tabs.some(({ id }) => id === input.tabId)) {
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_ALREADY_EXISTS',
        `Tab ${input.tabId} already exists.`,
      );
    }
    if (!current.tabGroups.some(({ id }) => id === input.targetGroupId)) {
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_GROUP_NOT_FOUND',
        'The selected Tab Group is unavailable.',
      );
    }
    const tab = createTerminalTab({
      id: input.tabId,
      paneId: input.paneId,
      title,
      providerInstanceId: input.providerInstanceId,
    });
    const workspaceSession = sessions.updateWorkspace(
      insertWorkspaceTab(current, tab, input.targetGroupId),
    );
    this.pendingProviderLaunches.set(
      this.paneKey({
        workspaceId: input.workspaceId,
        tabId: input.tabId,
        paneId: input.paneId,
      }),
      input.providerInstanceId,
    );
    return { workspaceSession };
  }

  async create(input: TerminalCreateParams): Promise<TerminalCreateResult> {
    if (
      this.termination ||
      this.shuttingDown ||
      this.retiredTabs.has(`${input.workspaceId}\0${input.tabId}`)
    )
      throw new HearthRuntimeError(
        'TERMINAL_SERVICE_BUSY',
        'Terminal management is in progress.',
        true,
      );
    const paneKey = this.paneKey(input);
    const existingId = this.sessionsByPane.get(paneKey);
    const existing = existingId ? this.sessions.get(existingId) : undefined;
    if (existing && ['creating', 'running', 'exited'].includes(existing.session.state))
      return {
        session: existing.session,
        shellName: existing.shellName,
        disposition: 'existing',
        agentRecovery: { status: 'none' },
      };
    const pending = this.creates.get(paneKey);
    if (pending) return { ...(await pending), disposition: 'existing' };
    const creation = this.createSession(input, paneKey);
    this.creates.set(paneKey, creation);
    try {
      return await creation;
    } catch (error) {
      const launch = this.pendingScriptLaunches.get(paneKey);
      if (launch) {
        this.pendingScriptLaunches.delete(paneKey);
        this.scriptLifecycle?.finished(launch.runId);
      }
      throw error;
    } finally {
      this.creates.delete(paneKey);
    }
  }

  write(input: TerminalWriteParams): TerminalWriteResult {
    const managed = this.require(input.sessionId);
    if (managed.session.state !== 'running')
      throw new HearthRuntimeError(
        'TERMINAL_NOT_WRITABLE',
        'Terminal session is not writable.',
        true,
      );
    terminalTrace?.record('pty-write', {
      sessionId: input.sessionId,
      id: input.traceId,
      bytes: Buffer.byteLength(input.data),
    });
    managed.process.write(input.data);
    if (!managed.process.commandMarkers && managed.inputBoundary.scan(input.data)) {
      this.scheduleAgentInspection(managed, 'input-boundary');
    }
    return { accepted: true };
  }

  /** Fills a verified agent input with Browser feedback after all screenshots are accessible. */
  async stageAnnotationDraft(
    input: TerminalAnnotationDraftParams,
  ): Promise<TerminalAnnotationDraftResult> {
    const managed = this.require(input.sessionId);
    const session = managed.session;
    const activity = session.agent?.activity;
    if (
      session.state !== 'running' ||
      session.workspaceId !== input.workspaceId ||
      session.tabId !== input.tabId ||
      session.paneId !== input.paneId ||
      (activity !== 'idle' && activity !== 'done')
    )
      throw new HearthRuntimeError(
        'TERMINAL_AGENT_NOT_READY',
        'The active agent is not ready for Browser feedback.',
        true,
      );
    const generation = session.agent!.generation;
    const statusSequence = session.agent!.statusSequence;
    const references = [...input.prompt.matchAll(/\[\[SCREENSHOT_(\d+)\]\]/g)].map((match) =>
      Number(match[1]),
    );
    if (
      references.length !== input.screenshots.length ||
      references.some((number, index) => number !== index + 1)
    )
      throw new HearthRuntimeError(
        'TERMINAL_ANNOTATION_INVALID',
        'Browser screenshot references are out of order.',
      );
    const paths = await stageTerminalAnnotationScreenshots(
      session.target,
      input.screenshots,
      this.sshTargets,
    );
    try {
      const current = managed.session;
      if (
        current.state !== 'running' ||
        current.agent?.generation !== generation ||
        current.agent.statusSequence !== statusSequence ||
        (current.agent.activity !== 'idle' && current.agent.activity !== 'done')
      )
        throw new HearthRuntimeError(
          'TERMINAL_AGENT_NOT_READY',
          'The agent changed while screenshots were being prepared.',
          true,
        );
      let prompt = input.prompt;
      for (const [index, path] of paths.entries())
        prompt = prompt.replaceAll(`[[SCREENSHOT_${index + 1}]]`, path);
      prompt = prompt.replace(/[\u0000-\u0009\u000b-\u001f\u007f]/g, '');
      const paste = `\u001b[200~${prompt}\u001b[201~`;
      if (Buffer.byteLength(paste, 'utf8') > 64 * 1024)
        throw new HearthRuntimeError(
          'TERMINAL_ANNOTATION_TOO_LARGE',
          'Browser feedback exceeds the terminal input limit.',
        );
      managed.process.write(paste);
      return { accepted: true };
    } catch (error) {
      await removeTerminalAnnotationScreenshots(session.target, paths, this.sshTargets).catch(
        () => undefined,
      );
      throw error;
    }
  }

  /** Saves a clipboard PNG in the active terminal's execution environment. */
  async stageClipboardImage(
    input: TerminalClipboardImageParams,
  ): Promise<TerminalClipboardImageResult> {
    const managed = this.require(input.sessionId);
    if (managed.session.state !== 'running')
      throw new HearthRuntimeError(
        'TERMINAL_NOT_WRITABLE',
        'Terminal session is not writable.',
        true,
      );
    const target = managed.session.target;
    const [path] = await stageTerminalAnnotationScreenshots(
      target,
      [input.dataUrl],
      this.sshTargets,
    );
    if (!path) throw new Error('Clipboard image could not be saved.');
    if (managed.session.state !== 'running') {
      await removeTerminalAnnotationScreenshots(target, [path], this.sshTargets);
      throw new HearthRuntimeError(
        'TERMINAL_NOT_WRITABLE',
        'Terminal session is not writable.',
        true,
      );
    }
    return { path };
  }

  async resize(input: TerminalResizeParams): Promise<null> {
    const managed = this.require(input.sessionId);
    return managed.output.run(() => {
      if (managed.session.cols === input.cols && managed.session.rows === input.rows) return null;
      managed.process.resize(input.cols, input.rows);
      managed.model.resize(input.cols, input.rows);
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        cols: input.cols,
        rows: input.rows,
      });
      return null;
    });
  }

  signal(input: TerminalSignalParams): null {
    this.require(input.sessionId).process.signal(input.signal);
    return null;
  }

  async close(
    input: TerminalCloseParams,
    reason: 'user-closed' | 'application-shutdown' = 'user-closed',
  ): Promise<TerminalCloseResult> {
    const managed = this.require(input.sessionId);
    if (managed.closePromise) return managed.closePromise;
    if (reason === 'user-closed') {
      const guard = await this.inspectClose(input);
      if (guard.requiresConfirmation && !input.confirmedRunningProcess) {
        throw new HearthRuntimeError(
          'TERMINAL_CLOSE_CONFIRMATION_REQUIRED',
          'The Terminal has a running foreground process.',
          false,
          undefined,
          guard,
        );
      }
    }
    managed.closePromise = this.closeManaged(managed, input.deleteHistory, reason);
    return managed.closePromise;
  }

  async inspectClose(input: TerminalCloseGuardParams): Promise<TerminalCloseGuardResult> {
    const managed = this.require(input.sessionId);
    if (managed.session.state === 'exited') {
      return {
        sessionId: managed.session.id,
        requiresConfirmation: false,
        cwd: managed.session.cwd,
      };
    }
    const activity = await managed.process.inspectClose();
    return {
      sessionId: managed.session.id,
      requiresConfirmation: activity.requiresConfirmation,
      ...(activity.processName ? { processName: activity.processName } : {}),
      cwd: managed.session.cwd,
    };
  }

  /** Closes every pane in one tab after pending creates settle, eliminating list/create races. */
  async closeTab(input: TerminalCloseTabParams): Promise<TerminalCloseTabResult> {
    const prefix = `${input.workspaceId}\0${input.tabId}\0`;
    for (const paneKey of this.pendingProviderLaunches.keys()) {
      if (paneKey.startsWith(prefix)) this.pendingProviderLaunches.delete(paneKey);
    }
    for (const [paneKey, launch] of this.pendingScriptLaunches) {
      if (!paneKey.startsWith(prefix)) continue;
      this.pendingScriptLaunches.delete(paneKey);
      this.scriptLifecycle?.finished(launch.runId);
    }
    await Promise.allSettled(
      [...this.creates.entries()]
        .filter(([paneKey]) => paneKey.startsWith(prefix))
        .map(([, creation]) => creation),
    );
    const managedSessions = [...this.sessions.values()].filter(
      ({ session }) => session.workspaceId === input.workspaceId && session.tabId === input.tabId,
    );
    if (!input.confirmedRunningProcess) {
      const guards = await Promise.all(
        managedSessions.map(({ session }) => this.inspectClose({ sessionId: session.id })),
      );
      const processes = guards.filter(({ requiresConfirmation }) => requiresConfirmation);
      if (processes.length > 0) return { status: 'confirmation-required', processes };
    }
    const results = await Promise.all(
      managedSessions.map(({ session }) =>
        this.close({
          sessionId: session.id,
          deleteHistory: true,
          confirmedRunningProcess: input.confirmedRunningProcess,
        }),
      ),
    );
    this.storage.deleteTerminalAgentRecovery(input.workspaceId, input.tabId);
    return {
      status: 'closed',
      sessionIds: results.map(({ sessionId }) => sessionId),
      forced: results.some(({ forced }) => forced),
    };
  }

  list(input: TerminalListParams): TerminalListResult {
    return {
      sessions: [...this.sessions.values()]
        .map(({ session }) => session)
        .filter(
          (session) =>
            (!input.workspaceId || session.workspaceId === input.workspaceId) &&
            (!input.tabId || session.tabId === input.tabId),
        ),
    };
  }

  /** Projects live Provider CLI panes into the shared Sidebar Agent summary shape. */
  listAgentSummaries(
    workspaces: readonly WorkspaceSession[],
    sessionId?: TerminalSession['id'],
  ): WorkspaceAgentSummary[] {
    const workspaceById = new Map(
      workspaces.map((workspace) => [workspace.workspaceId, workspace]),
    );
    const summaries: WorkspaceAgentSummary[] = [...this.sessions.values()].flatMap(
      ({ session }) => {
        if (sessionId && session.id !== sessionId) return [];
        if (!workspaceById.has(session.workspaceId)) return [];
        if (!session.agent || !['creating', 'running'].includes(session.state)) return [];
        const workspace = workspaceById.get(session.workspaceId);
        const tab = workspace?.tabs.find((candidate) => candidate.id === session.tabId);
        const terminal = tab ? TerminalTabSchema.safeParse(tab) : undefined;
        const pane = terminal?.success
          ? terminal.data.panes.find((candidate) => candidate.id === session.paneId)
          : undefined;
        const activity = session.state === 'creating' ? 'connecting' : session.agent.activity;
        const completedAt =
          activity === 'done' && session.agent.replayed !== true
            ? session.agent.completedAt
            : undefined;
        return [
          {
            kind: 'terminal' as const,
            executionLive: session.agent.replayed !== true,
            providerSessionId: session.agent.providerSessionId,
            workspaceId: session.workspaceId,
            tabId: session.tabId,
            paneId: session.paneId,
            sessionId: session.id,
            title: terminal?.success
              ? session.agent.customTitle?.trim() ||
                terminal.data.customTitle?.trim() ||
                session.agent.chatTitle?.trim() ||
                providerAgentDisplayName(session.agent.kind)
              : session.agent.customTitle?.trim() ||
                session.agent.chatTitle?.trim() ||
                providerAgentDisplayName(session.agent.kind),
            providerKind: session.agent.kind,
            modelId: session.agent.modelId ?? null,
            providerInstanceId: session.providerInstanceId ?? pane?.providerInstanceId ?? null,
            activity,
            createdAt: session.createdAt,
            updatedAt: session.agent.updatedAt,
            lastResponseAt: session.agent.lastResponseAt ?? null,
            completionId: completedAt ? `${session.agent.generation}:${completedAt}` : null,
            statusSequence: session.agent.statusSequence,
          },
        ];
      },
    );
    if (sessionId) return summaries;
    for (const workspace of workspaces) {
      for (const tab of workspace.tabs) {
        const terminal = TerminalTabSchema.safeParse(tab);
        if (!terminal.success) continue;
        for (const pane of terminal.data.panes) {
          if (
            [...this.sessions.values()].some(
              ({ session }) =>
                session.workspaceId === workspace.workspaceId && session.paneId === pane.id,
            )
          )
            continue;
          const record = this.storage.getTerminalAgentRecovery(
            workspace.workspaceId,
            terminal.data.id,
            pane.id,
          );
          if (!record) continue;
          summaries.push({
            kind: 'terminal',
            providerSessionId: record.providerSessionId,
            workspaceId: workspace.workspaceId,
            tabId: terminal.data.id,
            paneId: pane.id,
            sessionId: null,
            title:
              record.metadata?.customTitle ||
              terminal.data.customTitle ||
              record.metadata?.title ||
              providerAgentDisplayName(record.agentKind),
            providerKind: record.agentKind,
            providerInstanceId: pane.providerInstanceId ?? null,
            modelId: record.metadata?.modelId ?? null,
            activity: record.status === 'failed' ? 'failed' : 'unknown',
            createdAt: record.capturedAt,
            updatedAt: record.updatedAt,
            lastResponseAt: record.metadata?.lastResponseAt ?? null,
            completionId: null,
            statusSequence: 0,
          });
        }
      }
    }
    return summaries;
  }

  /** Captures model and sequence state inside the same output queue used by clear and PTY data. */
  async getSnapshot(input: TerminalGetSnapshotParams): Promise<TerminalSnapshot> {
    const managed = this.require(input.sessionId);
    try {
      return await managed.output.run(async () => {
        const ansi = await managed.model.serialize(input.scrollbackRows);
        return {
          sessionId: managed.session.id,
          ansi,
          cols: managed.session.cols,
          rows: managed.session.rows,
          throughSequence: managed.flow.latestSequence,
          screen: managed.model.screen,
          keyboardFlags: managed.model.keyboardMode.currentFlags,
          createdAt: new Date().toISOString(),
          cwd: managed.session.cwd,
        };
      });
    } catch (error) {
      if (!(error instanceof Error) || error.message !== SNAPSHOT_TOO_LARGE_MESSAGE) throw error;
      throw new HearthRuntimeError(
        'TERMINAL_SNAPSHOT_TOO_LARGE',
        'Terminal snapshot exceeds the protocol limit.',
      );
    }
  }

  acknowledge(input: TerminalAckDataParams): null {
    this.require(input.sessionId).flow.acknowledge(input.throughSequence, input.processedBytes);
    return null;
  }

  /** Releases a pending Provider CLI only while its Terminal session is still live. */
  ready(input: TerminalReadyParams): null {
    const managed = this.sessions.get(input.sessionId);
    if (managed?.session.state === 'running') managed.process.releaseAgentLaunch();
    return null;
  }

  setVisibility(input: TerminalSetVisibilityParams): null {
    // Visibility is advisory and may race with a confirmed close and session cleanup.
    const managed = this.sessions.get(input.sessionId);
    managed?.flow.setVisibility(input.visible);
    if (input.visible && managed) this.scheduleAgentInspection(managed, 'visible');
    return null;
  }

  /** Clears every retained representation so a later Renderer mount cannot restore old output. */
  async clear(input: TerminalClearParams): Promise<TerminalClearResult> {
    const managed = this.require(input.sessionId);
    const throughSequence = await managed.output.run(async () => {
      await managed.model.clear();
      const sequence = managed.flow.clear();
      this.history.delete(managed.session.workspaceId, managed.session.paneId);
      managed.process.clear();
      return sequence;
    });
    return { throughSequence };
  }

  /** Resolves paths only for local sessions and never exposes remote filesystem assumptions. */
  async classifyLinkTarget(
    input: TerminalClassifyLinkTargetParams,
  ): Promise<TerminalLinkClassification> {
    const managed = this.require(input.sessionId);
    if (managed.session.target.kind !== 'local') return { status: 'unavailable' };
    const cwd = await this.refreshLocalCwd(managed);
    const classification = await classifyTerminalLinkTarget(
      input.pathText,
      cwd,
      this.storage.listProjects().flatMap(({ workspaces }) => workspaces),
    );
    if (classification.status === 'unavailable') return classification;
    const resolutionId = TerminalLinkResolutionIdSchema.parse(randomUUID());
    this.pruneLinkResolutions(managed);
    managed.linkResolutions.set(resolutionId, {
      pathText: input.pathText,
      cwd,
      createdAt: Date.now(),
    });
    return { ...classification, resolutionId };
  }

  /** Resolves complete native targets only for privileged Main-process operations. */
  async resolveLinkTarget(input: TerminalResolveLinkTargetParams): Promise<TerminalLinkTarget> {
    const managed = this.require(input.sessionId);
    if (managed.session.target.kind !== 'local') return { status: 'unavailable' };
    this.pruneLinkResolutions(managed);
    const resolution = managed.linkResolutions.get(input.resolutionId);
    if (!resolution || resolution.pathText !== input.pathText) return { status: 'unavailable' };
    return resolveTerminalLinkTarget(
      input.pathText,
      resolution.cwd,
      this.storage.listProjects().flatMap(({ workspaces }) => workspaces),
    );
  }

  /** Late Renderer persistence cannot resurrect a terminal surface retired by bulk management. */
  reconcileWorkspace(session: WorkspaceSession): WorkspaceSession {
    let result = session;
    for (const tab of session.tabs)
      if (tab.kind === 'terminal' && this.retiredTabs.has(`${session.workspaceId}\0${tab.id}`))
        result = removeWorkspaceTabFromSession(result, tab.id) ?? result;
    return result;
  }

  /** Ends the current inventory without disabling subsequent Terminal creation. */
  terminateAll(snapshots: SessionSnapshotStore): Promise<ResourceTerminateResult> {
    if (this.termination) return this.termination;
    const targets = new Map<
      string,
      { workspaceId: TerminalSession['workspaceId']; tabId: TerminalSession['tabId'] }
    >();
    for (const workspace of snapshots.listWorkspaces())
      for (const tab of workspace.tabs)
        if (tab.kind === 'terminal')
          targets.set(`${workspace.workspaceId}\0${tab.id}`, {
            workspaceId: workspace.workspaceId,
            tabId: tab.id as TerminalSession['tabId'],
          });
    for (const { session } of this.sessions.values())
      targets.set(`${session.workspaceId}\0${session.tabId}`, {
        workspaceId: session.workspaceId,
        tabId: session.tabId,
      });
    // Defer work until the admission guard is installed, including in-flight creates.
    const operation = Promise.resolve().then(async () => {
      await Promise.allSettled([...this.creates.values()]);
      const original = [...this.sessions.values()].map(({ session }) => session);
      for (const session of original)
        targets.set(`${session.workspaceId}\0${session.tabId}`, {
          workspaceId: session.workspaceId,
          tabId: session.tabId,
        });
      const closedTabs: ResourceTerminateResult['closedTabs'] = [];
      let remainingTabs = 0;
      await Promise.all(
        [...targets.values()].map(async (target) => {
          try {
            await this.closeTab({ ...target, confirmedRunningProcess: true });
            const current = snapshots.getWorkspace(target.workspaceId);
            const next = removeWorkspaceTabFromSession(current, target.tabId);
            this.retiredTabs.add(`${target.workspaceId}\0${target.tabId}`);
            if (next) snapshots.updateWorkspace(next);
            closedTabs.push(target);
          } catch {
            remainingTabs++;
            // A rejected close promise must not permanently prevent a later retry.
            for (const managed of this.sessions.values())
              if (
                managed.session.workspaceId === target.workspaceId &&
                managed.session.tabId === target.tabId &&
                managed.session.state !== 'exited'
              )
                managed.closePromise = undefined;
          }
        }),
      );
      snapshots.flush();
      return {
        closedTabs,
        remainingTabs,
        sessions: original.map((session) => ({
          sessionId: session.id,
          state:
            !this.sessions.has(session.id) ||
            this.sessions.get(session.id)?.session.state === 'exited'
              ? ('exited' as const)
              : ('closing' as const),
        })),
      };
    });
    this.termination = operation;
    void operation
      .finally(() => {
        if (this.termination === operation) this.termination = undefined;
      })
      .catch(() => undefined);
    return operation;
  }

  async shutdownAll(): Promise<TerminalShutdownAllResult> {
    this.shuttingDown = true;
    clearInterval(this.recoveryAuditTimer);
    this.pendingProviderLaunches.clear();
    await Promise.all(
      [...this.sessions.values()].map(async (managed) => {
        if (managed.session.target.kind !== 'local') return;
        const record = this.storage.getTerminalAgentRecovery(
          managed.session.workspaceId,
          managed.session.tabId,
          managed.session.paneId,
        );
        if (!record) return;
        this.agentBridge.preserveRecoveryOnEnd(managed.bridgeToken);
        if (shouldRetainInactiveAgentRecovery(record.status)) return;
        const active = await managed.process
          .inspectClose()
          .catch(() => ({ requiresConfirmation: true }));
        if (!active.requiresConfirmation) {
          this.storage.deleteTerminalAgentRecovery(record.workspaceId, record.tabId, record.paneId);
          return;
        }
        this.storage.saveTerminalAgentRecovery({
          ...record,
          status: 'quit',
          updatedAt: new Date().toISOString(),
        });
      }),
    );
    const sessions = await Promise.all(
      [...this.sessions.values()].map(async (managed) => {
        try {
          const result = await this.close(
            { sessionId: managed.session.id, deleteHistory: false },
            'application-shutdown',
          );
          return { sessionId: result.sessionId, state: 'exited' as const, forced: result.forced };
        } catch {
          return {
            sessionId: managed.session.id,
            state: 'closing' as const,
            forced: managed.forced,
          };
        }
      }),
    );
    this.clearOrdinaryHistoryAfterShutdown();
    this.history.flush();
    return { sessions };
  }

  /** Closes Provider CLIs that still hold a managed account's credentials before it is removed. */
  async closeProviderAccount(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<void> {
    this.agentBridge.forgetProviderHooks(instanceId, accountId);
    const owned = [...this.sessions.values()].filter(
      (managed) =>
        managed.providerAccount?.instanceId === instanceId &&
        managed.providerAccount.accountId === accountId,
    );
    await Promise.allSettled(
      owned.map(async (managed) => {
        const { workspaceId, tabId, paneId } = managed.session;
        await (managed.closePromise ?? this.closeManaged(managed, false, 'user-closed'));
        this.storage.deleteTerminalAgentRecovery(workspaceId, tabId, paneId);
      }),
    );
  }

  async closeAll(): Promise<void> {
    clearInterval(this.recoveryAuditTimer);
    await this.shutdownAll();
    this.history.close();
  }

  flush(): void {
    this.history.flush();
  }

  private async createSession(
    input: TerminalCreateParams,
    paneKey: string,
  ): Promise<TerminalCreateResult> {
    await this.ensureReady?.();
    const sessionId = TerminalSessionIdSchema.parse(randomUUID());
    let persistedRecovery =
      input.target.kind === 'local' && !this.recoveryAttemptedPaneKeys.has(paneKey)
        ? this.storage.getTerminalAgentRecovery(input.workspaceId, input.tabId, input.paneId)
        : undefined;
    const skippedEphemeralPi =
      persistedRecovery?.agentKind === 'pi' && !buildAgentResumeArgv(persistedRecovery)
        ? persistedRecovery
        : undefined;
    if (skippedEphemeralPi) {
      this.storage.deleteTerminalAgentRecovery(input.workspaceId, input.tabId, input.paneId);
      persistedRecovery = undefined;
    }
    const resumeArgs = persistedRecovery ? buildAgentResumeArgv(persistedRecovery) : undefined;
    let recoveredProviderLaunch: ProviderTerminalLaunch | undefined;
    let recoveryProviderError: string | undefined;
    if (persistedRecovery?.metadata?.providerInstanceId && resumeArgs) {
      try {
        recoveredProviderLaunch = await this.resolveProviderLaunch(
          persistedRecovery.metadata.providerInstanceId,
          persistedRecovery.cwd,
          persistedRecovery.metadata.providerAccountId ?? null,
          'resume',
        );
        if (recoveredProviderLaunch.agent !== persistedRecovery.agentKind)
          throw new Error('The saved Provider no longer matches the Agent kind.');
      } catch (error) {
        recoveredProviderLaunch = undefined;
        recoveryProviderError = error instanceof Error ? error.message : String(error);
      }
    }
    const executable =
      persistedRecovery && resumeArgs
        ? persistedRecovery.metadata?.providerInstanceId
          ? recoveredProviderLaunch?.executable
          : this.agentBridge.resolveExecutable(persistedRecovery.agentKind)
        : undefined;
    let recoveryFailureMessage = persistedRecovery
      ? !resumeArgs
        ? 'The saved Agent session locator is no longer available.'
        : process.platform === 'win32'
          ? 'Agent session recovery is not available on Windows yet.'
          : recoveryProviderError
            ? `The saved Provider could not be resolved: ${recoveryProviderError}`
            : !executable
              ? `The ${persistedRecovery.agentKind} CLI could not be resolved from the login shell.`
              : undefined
      : undefined;
    let recovery =
      persistedRecovery && resumeArgs && executable && process.platform !== 'win32'
        ? { record: persistedRecovery, executable, args: resumeArgs }
        : undefined;
    if (recovery) {
      try {
        await access(recovery.record.cwd);
      } catch {
        recoveryFailureMessage = `The saved working directory is no longer available: ${recovery.record.cwd}`;
        recovery = undefined;
      }
    }
    if (persistedRecovery) this.recoveryAttemptedPaneKeys.add(paneKey);
    if (persistedRecovery && !recovery) {
      this.storage.saveTerminalAgentRecovery({
        ...persistedRecovery,
        status: 'failed',
        updatedAt: new Date().toISOString(),
      });
    }
    if (recovery) {
      this.storage.saveTerminalAgentRecovery({
        ...recovery.record,
        status: 'claimed',
        updatedAt: new Date().toISOString(),
      });
    }
    const launchDirectory = this.pendingScriptLaunches.get(paneKey)?.workingDirectory;
    const cwd =
      launchDirectory !== undefined
        ? await resolveScriptWorkingDirectory(
            this.storage.getWorkspace(input.workspaceId)?.path,
            launchDirectory,
          )
        : (recovery?.record.cwd ?? (await this.resolveCwd(input)));
    const pendingProviderInstanceId =
      input.target.kind === 'local' ? this.pendingProviderLaunches.get(paneKey) : undefined;
    this.pendingProviderLaunches.delete(paneKey);
    const pendingScriptLaunch =
      input.target.kind === 'local' ? this.pendingScriptLaunches.get(paneKey) : undefined;
    let providerLaunch: ProviderTerminalLaunch | undefined;
    let providerLaunchFailureMessage: string | undefined;
    const recoveryProviderId = recovery?.record.metadata?.providerInstanceId;
    const providerInstanceId = recoveryProviderId ?? pendingProviderInstanceId;
    if (providerInstanceId) {
      try {
        providerLaunch =
          recoveredProviderLaunch ??
          (await this.resolveProviderLaunch(
            providerInstanceId,
            cwd,
            recoveryProviderId ? (recovery?.record.metadata?.providerAccountId ?? null) : undefined,
            recovery ? 'resume' : 'new',
          ));
        if (recovery && providerLaunch.agent !== recovery.record.agentKind)
          throw new Error('The saved Provider no longer matches the Agent kind.');
        if (this.prepareProviderMcp && input.target.kind === 'local')
          providerLaunch = await this.prepareProviderMcp(
            providerInstanceId,
            providerLaunch,
            sessionId,
            cwd,
          );
      } catch (error) {
        providerLaunch = undefined;
        providerLaunchFailureMessage = `The Provider CLI could not be started: ${error instanceof Error ? error.message : String(error)}`;
        if (recovery) {
          recoveryFailureMessage = providerLaunchFailureMessage;
          this.storage.saveTerminalAgentRecovery({ ...recovery.record, status: 'failed' });
          recovery = undefined;
        }
      }
    }
    const launchKind = recovery?.record.agentKind ?? providerLaunch?.agent;
    const createdAt = new Date().toISOString();
    const creating = TerminalSessionSchema.parse({
      id: sessionId,
      runtimeInstanceId: this.runtimeInstanceId,
      workspaceId: input.workspaceId,
      tabId: input.tabId,
      paneId: input.paneId,
      target: input.target,
      state: 'creating',
      cols: input.cols,
      rows: input.rows,
      cwd,
      createdAt,
      ...(providerInstanceId ? { providerInstanceId } : {}),
      ...(launchKind
        ? {
            agent: {
              kind: launchKind,
              activity: 'connecting',
              ...(recovery ? { titleReadState: 'consumed' } : {}),
              ...(recovery?.record.metadata
                ? {
                    customTitle: recovery.record.metadata.customTitle,
                    chatTitle: recovery.record.metadata.title,
                    chatTitleSource: recovery.record.metadata.titleSource,
                    modelId: recovery.record.metadata.modelId,
                    lastResponseAt: recovery.record.metadata.lastResponseAt,
                  }
                : {}),
              generation: 1,
              statusSequence: 0,
              updatedAt: createdAt,
            },
          }
        : {}),
      ...(input.target.kind === 'ssh' ? { exit: undefined } : {}),
    });
    this.publishSession(creating);
    const adapter = this.adapters.get(input.target.kind);
    if (!adapter)
      throw new HearthRuntimeError(
        'TERMINAL_TARGET_UNAVAILABLE',
        `Terminal target ${input.target.kind} is unavailable.`,
        true,
      );
    this.pendingScriptLaunches.delete(paneKey);
    try {
      // Validate durable history before allocating a PTY or registering its ownership bridge.
      let priorHistory = shouldReplayPriorTerminalHistory(Boolean(recovery), false)
        ? this.history.read(input.workspaceId, input.paneId)
        : '';
      const recoveryEnvironment =
        !providerLaunch && recovery
          ? {
              ...providerBaseEnvironment(),
              ...readAgentConfigEnvironment(recovery.record.config, recovery.record.agentKind),
            }
          : undefined;
      // Hooks, recovery metadata, and the continuation shell must use the same launch environment.
      const launchEnvironment =
        providerLaunch?.environment ??
        (recoveryEnvironment && recovery
          ? {
              ...recoveryEnvironment,
              ...readAgentConfigEnvironment(recoveryEnvironment, recovery.record.agentKind),
            }
          : undefined);
      if (launchKind && launchEnvironment) {
        this.agentBridge.prepareProviderHooks(
          launchKind,
          launchEnvironment,
          providerLaunch?.executable ?? recovery!.executable,
          providerInstanceId && providerLaunch
            ? { instanceId: providerInstanceId, accountId: providerLaunch.accountId }
            : undefined,
        );
      }
      const bridgeInput = {
        workspaceId: input.workspaceId,
        tabId: input.tabId,
        paneId: input.paneId,
        cwd,
        config:
          launchKind && launchEnvironment
            ? readAgentConfigEnvironment(launchEnvironment, launchKind)
            : this.agentBridge.getConfigurationEnvironment(),
        ...(launchEnvironment
          ? { shellConfig: readAgentShellConfigEnvironment(launchEnvironment) }
          : {}),
        ...(launchKind ? { providerKind: launchKind } : {}),
        ...(recovery?.record.sessionFile ? { sessionFile: recovery.record.sessionFile } : {}),
        ...(providerInstanceId && providerLaunch
          ? {
              providerInstanceId,
              providerAccountId: providerLaunch.accountId,
              providerKind: providerLaunch.agent,
            }
          : {}),
      };
      const bridgeBinding =
        input.target.kind === 'local'
          ? this.agentBridge.register(bridgeInput)
          : input.target.kind === 'wsl'
            ? await this.agentBridge.registerWsl(input.target.distro, bridgeInput)
            : undefined;
      let processHandle: TerminalProcessHandle;
      let recoveryLaunchFailed = false;
      let agentLaunch = recovery
        ? {
            agent: recovery.record.agentKind,
            executable: providerLaunch?.executable ?? recovery.executable,
            args: [...(providerLaunch?.args ?? []), ...recovery.args],
          }
        : providerLaunch;
      try {
        processHandle = await adapter.spawn(input, cwd, {
          environment: {
            ...launchEnvironment,
            ...(launchEnvironment
              ? this.agentBridge.getProviderLaunchEnvironment()
              : this.agentBridge.getLaunchEnvironment()),
            ...bridgeBinding?.env,
          },
          replaceEnvironment: Boolean(agentLaunch),
          ...(agentLaunch ? { agentLaunch } : {}),
        });
      } catch (error) {
        if (!agentLaunch) {
          this.agentBridge.unregister(bridgeBinding?.token);
          throw error;
        }
        if (recovery) {
          recoveryLaunchFailed = true;
          recoveryFailureMessage = `The Agent recovery launcher could not start: ${error instanceof Error ? error.message : String(error)}`;
          this.storage.saveTerminalAgentRecovery({
            ...recovery.record,
            status: 'failed',
            updatedAt: new Date().toISOString(),
          });
        } else {
          providerLaunchFailureMessage = `The Provider CLI launcher could not start: ${error instanceof Error ? error.message : String(error)}`;
        }
        this.agentBridge.clearProviderIdentity(bridgeBinding?.token);
        providerLaunch?.releaseMcp?.();
        providerLaunch = undefined;
        agentLaunch = undefined;
        delete creating.providerInstanceId;
        delete creating.agent;
        try {
          if (recoveryLaunchFailed)
            priorHistory = this.history.read(input.workspaceId, input.paneId);
          processHandle = await adapter.spawn(input, cwd, {
            environment: { ...this.agentBridge.getLaunchEnvironment(), ...bridgeBinding?.env },
          });
        } catch (fallbackError) {
          this.agentBridge.unregister(bridgeBinding?.token);
          throw fallbackError;
        }
      }
      let managed!: ManagedSession;
      const model = new HeadlessTerminalModel(input.cols, input.rows, {
        kittyKeyboard: process.platform !== 'win32' || input.target.kind !== 'local',
        respond: (data) => {
          if (managed?.session.state === 'running') processHandle.write(data);
        },
      });
      // A Provider-native resume redraws its own conversation. Replaying the old
      // terminal ANSI first would duplicate the complete TUI and its transcript.
      if (priorHistory)
        model.write(`${priorHistory}\r\n\x1b[2m── previous session ended ──\x1b[0m\r\n`);
      if (providerLaunchFailureMessage) {
        await model.write(`\x1b[33m${providerLaunchFailureMessage}\x1b[0m\r\n`);
      }
      const flow = new TerminalOutputFlow({
        sessionId,
        publishData: (event) => this.events.publish(event),
        requireSnapshot: (event) => this.events.publish(event),
        pauseProducer: () => processHandle.pause(),
        resumeProducer: () => processHandle.resume(),
      });
      let resolveExit!: () => void;
      const exitPromise = new Promise<void>((resolve) => {
        resolveExit = resolve;
      });
      const running = TerminalSessionSchema.parse({
        ...creating,
        state: 'running',
        process: processHandle.identity,
        ...(agentLaunch
          ? {
              agent: {
                ...creating.agent,
                kind: agentLaunch.agent,
                activity: 'idle',
                generation: 1,
                statusSequence: 0,
                ...(creating.agent?.customTitle ? { customTitle: creating.agent.customTitle } : {}),
                ...(creating.agent?.lastResponseAt
                  ? { lastResponseAt: creating.agent.lastResponseAt }
                  : {}),
                // Native resume already has an exact identity; a new hook may not
                // arrive until the user submits another prompt.
                ...(recovery && !recoveryLaunchFailed
                  ? { providerSessionId: recovery.record.providerSessionId }
                  : {}),
                updatedAt: new Date().toISOString(),
              },
            }
          : {}),
        ...(input.target.kind === 'ssh' ? { remoteVerdict: 'live' } : {}),
      });
      managed = {
        releaseMcp: providerLaunch?.releaseMcp,
        session: running,
        shellName: processHandle.shellName,
        process: processHandle,
        model,
        flow,
        output: new TerminalOperationQueue(),
        exitPromise,
        resolveExit,
        exitQueued: false,
        forced: false,
        linkResolutions: new Map(),
        scriptRunId: pendingScriptLaunch?.runId,
        scriptCommand: pendingScriptLaunch?.command,
        scriptLaunchArmed: false,
        scriptPromptReady: false,
        scriptCommandStarted: false,
        scriptCompletionArmed: false,
        scriptForegroundObserved: false,
        disposeData: () => {},
        disposeExit: () => {},
        disposeTitle: () => {},
        osc133: new TerminalOsc133Scanner(
          () => {
            if (managed.scriptRunId && managed.scriptCommandStarted)
              managed.scriptCompletionArmed = true;
            this.scheduleAgentInspection(managed, 'command-started');
          },
          () => {
            if (
              managed.scriptRunId &&
              managed.scriptCommandStarted &&
              managed.scriptCompletionArmed
            ) {
              this.finishScriptRun(managed);
            }
            this.scheduleAgentInspection(managed, 'command-finished');
          },
          () => {
            managed.scriptPromptReady = true;
            managed.scriptCompletionArmed = true;
            if (managed.scriptLaunchArmed) this.submitScriptCommand(managed);
          },
        ),
        inputBoundary: new TerminalInputBoundaryScanner(),
        agentInspectionGeneration: 0,
        agentExitConfirmed: false,
        agentTitleRefreshGeneration: 0,
        agentTitleRefreshPending: false,
        ...(bridgeBinding ? { bridgeToken: bridgeBinding.token } : {}),
        ...(providerInstanceId && providerLaunch?.accountId
          ? {
              providerAccount: {
                instanceId: providerInstanceId,
                accountId: providerLaunch.accountId,
              },
            }
          : {}),
      };
      managed.disposeTitle = model.onTitleChange((rawTitle) => {
        const title = normalizeTerminalTitle(rawTitle);
        if (!title || title === managed.session.terminalTitle) return;
        managed.session = TerminalSessionSchema.parse({ ...managed.session, terminalTitle: title });
        this.publishSession(managed.session);
      });
      managed.disposeData = processHandle.onData((data) => {
        if (managed.session.state === 'failed') return;
        managed.osc133.scan(data);
        const receivedAt = terminalTrace ? performance.now() : 0;
        terminalTrace?.record('pty-output', {
          sessionId: managed.session.id,
          bytes: Buffer.byteLength(data),
        });
        const reservedBytes = flow.reserve(data);
        managed.output.enqueueOutput(data, reservedBytes, async (data, reservedBytes) => {
          try {
            terminalTrace?.record('runtime-parse-start', {
              sessionId: managed.session.id,
              bytes: reservedBytes,
              elapsedMs: performance.now() - receivedAt,
            });
            await model.write(data, { respond: true });
            terminalTrace?.record('runtime-parsed', {
              sessionId: managed.session.id,
              bytes: reservedBytes,
              elapsedMs: performance.now() - receivedAt,
            });
            flow.commit(data, reservedBytes);
          } catch (error) {
            flow.release(reservedBytes);
            managed.session = TerminalSessionSchema.parse({ ...managed.session, state: 'failed' });
            this.publishSession(managed.session);
            throw error;
          }
          try {
            this.history.append(input.workspaceId, input.paneId, data);
          } catch {
            // HistoryStore reports persistence failures and retains pending bytes for retry.
            // The authoritative model and live output must keep advancing independently.
          }
        });
      });
      managed.disposeExit = processHandle.onExit(({ code, signal }) =>
        this.queueExit(managed, code, signal),
      );
      this.sessions.set(sessionId, managed);
      this.sessionsByPane.set(paneKey, sessionId);
      this.history.setActive(input.workspaceId, input.paneId, true);
      this.ownership.register({
        workspaceId: input.workspaceId,
        tabId: input.tabId,
        paneId: input.paneId,
        sessionId,
        target: input.target,
        rootProcess: processHandle.identity,
        ownershipScope: processHandle.ownershipScope,
        state: 'running',
        createdAt: running.createdAt,
      });
      this.publishSession(running);
      if (pendingScriptLaunch && !this.cancelledScriptLaunches.delete(pendingScriptLaunch.runId)) {
        this.armScriptLaunch(managed);
      }
      this.syncFallbackInspection(managed);
      bridgeBinding?.replay();
      return {
        session: managed.session,
        shellName: processHandle.shellName,
        disposition: 'created',
        agentRecovery:
          recovery && !recoveryLaunchFailed
            ? { status: 'attempted', agent: recovery.record.agentKind }
            : persistedRecovery
              ? {
                  status: 'failed',
                  agent: persistedRecovery.agentKind,
                  message:
                    recoveryFailureMessage ?? 'The saved Agent session could not be resumed.',
                }
              : skippedEphemeralPi
                ? {
                    status: 'skipped',
                    agent: 'pi',
                    message:
                      'Pi had not created a persisted session file before the previous Terminal ended.',
                  }
                : { status: 'none' },
      };
    } catch (error) {
      providerLaunch?.releaseMcp?.();
      if (pendingScriptLaunch) {
        this.cancelledScriptLaunches.delete(pendingScriptLaunch.runId);
        this.scriptLifecycle?.finished(pendingScriptLaunch.runId);
      }
      const failed = TerminalSessionSchema.parse({
        ...creating,
        state: 'failed',
        exitedAt: new Date().toISOString(),
        exit: {
          reason: 'spawn-failed',
          ...(input.target.kind === 'ssh' ? { remoteVerdict: 'unverifiable' } : {}),
        },
      });
      this.publishSession(failed);
      if (error instanceof HearthRuntimeError) throw error;
      throw new HearthRuntimeError(
        'TERMINAL_SPAWN_FAILED',
        error instanceof Error ? error.message : String(error),
        true,
      );
    }
  }

  private async closeManaged(
    managed: ManagedSession,
    deleteHistory: boolean,
    reason: 'user-closed' | 'application-shutdown',
  ): Promise<TerminalCloseResult> {
    if (managed.session.state === 'exited') {
      if (deleteHistory) this.history.delete(managed.session.workspaceId, managed.session.paneId);
      this.cleanupManaged(managed);
      return { sessionId: managed.session.id, state: 'exited', forced: managed.forced };
    }
    managed.closingReason = reason;
    managed.session = TerminalSessionSchema.parse({
      ...managed.session,
      state: 'closing',
      ...(managed.session.target.kind === 'ssh' ? { remoteVerdict: 'unverifiable' } : {}),
    });
    this.ownership.update(managed.session.id, { state: 'closing' });
    this.publishSession(managed.session);
    try {
      managed.process.signal('SIGHUP');
    } catch (error) {
      if (!(await waitForExitOrTimeout(managed.exitPromise, 50))) throw error;
    }
    const exitedAfterHangup = await waitForExitOrTimeout(
      managed.exitPromise,
      CLOSE_HANGUP_GRACE_MS,
    );
    if (!exitedAfterHangup) {
      try {
        managed.process.signal('SIGTERM');
      } catch (error) {
        if (!(await waitForExitOrTimeout(managed.exitPromise, 50))) throw error;
      }
      const exitedDuringGrace = await waitForExitOrTimeout(
        managed.exitPromise,
        CLOSE_GRACE_MS - CLOSE_HANGUP_GRACE_MS,
      );
      if (exitedDuringGrace) {
        if (deleteHistory) this.history.delete(managed.session.workspaceId, managed.session.paneId);
        this.cleanupManaged(managed);
        return { sessionId: managed.session.id, state: 'exited', forced: managed.forced };
      }
      try {
        managed.process.signal('SIGKILL');
        managed.forced = true;
      } catch {
        /* Exit confirmation below handles an unavailable ownership boundary. */
      }
      const confirmed = await waitForExitOrTimeout(
        managed.exitPromise,
        CLOSE_CONFIRM_MS - CLOSE_GRACE_MS,
      );
      if (!confirmed) {
        throw new HearthRuntimeError(
          'TERMINAL_SHUTDOWN_INCOMPLETE',
          'Terminal process did not exit.',
          true,
        );
      }
    }
    if (deleteHistory) this.history.delete(managed.session.workspaceId, managed.session.paneId);
    this.cleanupManaged(managed);
    return { sessionId: managed.session.id, state: 'exited', forced: managed.forced };
  }

  /** Stops accepting PTY data and orders exit publication after every observed output chunk. */
  private queueExit(managed: ManagedSession, code: number, signal?: number): void {
    if (managed.exitQueued || managed.session.state === 'exited') return;
    managed.exitQueued = true;
    managed.releaseMcp?.();
    managed.disposeData();
    managed.disposeData = () => {};
    managed.output.enqueue(() => this.finishExited(managed, code, signal));
  }

  /** Publishes the final sequence only after queued output has reached all retained representations. */
  private finishExited(managed: ManagedSession, code: number, signal?: number): void {
    if (managed.session.state === 'exited') return;
    this.finishScriptRun(managed);
    const inferred = inferTerminalExit(managed.session.target, code, signal);
    const exit = managed.closingReason
      ? {
          code,
          ...(signal !== undefined ? { signal: String(signal) } : {}),
          reason: managed.closingReason,
          ...(managed.session.target.kind === 'ssh'
            ? { remoteVerdict: 'unverifiable' as const }
            : {}),
        }
      : inferred;
    managed.session = TerminalSessionSchema.parse({
      ...managed.session,
      agent: undefined,
      state: 'exited',
      exitedAt: new Date().toISOString(),
      exit,
      ...(managed.session.target.kind === 'ssh'
        ? { remoteVerdict: exit.remoteVerdict ?? 'unverifiable' }
        : {}),
    });
    try {
      this.ownership.update(managed.session.id, { state: 'exited' });
    } catch {
      /* Spawn failures never register ownership. */
    }
    this.events.publish({
      eventId: randomUUID(),
      createdAt: new Date().toISOString(),
      type: 'terminal.exit',
      sessionId: managed.session.id,
      lastSequence: managed.flow.latestSequence,
      exit,
    });
    this.publishSession(managed.session);
    managed.process.releaseOwnershipHelper(true);
    managed.resolveExit();
  }

  private cleanupManaged(managed: ManagedSession): void {
    managed.releaseMcp?.();
    this.finishScriptRun(managed);
    managed.disposeData();
    managed.disposeExit();
    managed.disposeTitle();
    if (managed.agentInspectionTimer) clearTimeout(managed.agentInspectionTimer);
    if (managed.agentFallbackTimer) clearTimeout(managed.agentFallbackTimer);
    if (managed.scriptInspectionTimer) clearTimeout(managed.scriptInspectionTimer);
    managed.agentTitleRefreshGeneration += 1;
    managed.model.dispose();
    managed.process.releaseOwnershipHelper();
    this.agentBridge.unregister(managed.bridgeToken);
    this.sessions.delete(managed.session.id);
    this.sessionsByPane.delete(this.paneKey(managed.session));
    this.ownership.remove(managed.session.id);
    try {
      this.history.setActive(managed.session.workspaceId, managed.session.paneId, false);
    } catch {
      // HistoryStore reports the failure and retains pending bytes for retry.
      // Persistence must not turn completed process cleanup into a failed close.
    }
  }

  private finishScriptRun(managed: ManagedSession): void {
    const runId = managed.scriptRunId;
    if (!runId) return;
    if (managed.scriptSubmitTimer) {
      clearTimeout(managed.scriptSubmitTimer);
      managed.scriptSubmitTimer = undefined;
    }
    if (managed.scriptInspectionTimer) {
      clearTimeout(managed.scriptInspectionTimer);
      managed.scriptInspectionTimer = undefined;
    }
    managed.scriptRunId = undefined;
    managed.scriptCommand = undefined;
    managed.scriptLaunchArmed = false;
    managed.scriptPromptReady = false;
    managed.scriptCommandStarted = false;
    managed.scriptCompletionArmed = false;
    managed.scriptForegroundObserved = false;
    this.scriptLifecycle?.finished(runId);
  }

  /** Waits for the first prompt before submitting, with a bounded fallback for unknown shells. */
  private armScriptLaunch(managed: ManagedSession): void {
    managed.scriptLaunchArmed = true;
    if (managed.scriptPromptReady) {
      this.submitScriptCommand(managed);
      return;
    }
    managed.scriptSubmitTimer = setTimeout(() => {
      managed.scriptSubmitTimer = undefined;
      this.submitScriptCommand(managed);
    }, SCRIPT_SHELL_READY_TIMEOUT_MS);
    managed.scriptSubmitTimer.unref?.();
  }

  private submitScriptCommand(managed: ManagedSession): void {
    const runId = managed.scriptRunId;
    const command = managed.scriptCommand;
    if (!runId || command === undefined || managed.scriptCommandStarted) return;
    if (managed.scriptSubmitTimer) {
      clearTimeout(managed.scriptSubmitTimer);
      managed.scriptSubmitTimer = undefined;
    }
    managed.scriptCommandStarted = true;
    this.scriptLifecycle?.started(runId, managed.session.id);
    managed.process.write(buildScriptCommandSubmission(command, managed.shellName));
    if (!managed.process.commandMarkers) this.scheduleScriptInspection(managed);
  }

  /** Detects foreground completion when the local shell cannot emit command markers. */
  private scheduleScriptInspection(managed: ManagedSession): void {
    if (
      managed.process.commandMarkers ||
      managed.session.target.kind !== 'local' ||
      managed.session.state !== 'running' ||
      !managed.scriptRunId ||
      this.sessions.get(managed.session.id) !== managed
    )
      return;
    if (managed.scriptInspectionTimer) clearTimeout(managed.scriptInspectionTimer);
    managed.scriptInspectionTimer = setTimeout(() => {
      managed.scriptInspectionTimer = undefined;
      void managed.process
        .inspectForeground()
        .then((observed) => {
          if (!managed.scriptRunId || managed.session.state !== 'running') return;
          const transition = observeMarkerlessScriptForeground(
            managed.scriptForegroundObserved,
            observed.kind,
          );
          managed.scriptForegroundObserved = transition.foregroundObserved;
          if (transition.finished) {
            this.finishScriptRun(managed);
            return;
          }
          this.scheduleScriptInspection(managed);
        })
        .catch(() => this.scheduleScriptInspection(managed));
    }, SCRIPT_FALLBACK_INSPECTION_MS);
    managed.scriptInspectionTimer.unref?.();
  }

  private publishSession(session: TerminalSession): void {
    const agent = session.agent;
    if (agent?.providerSessionId) {
      const record = this.storage.getTerminalAgentRecovery?.(
        session.workspaceId,
        session.tabId,
        session.paneId,
      );
      if (
        record?.providerSessionId === agent.providerSessionId &&
        record.agentKind === agent.kind
      ) {
        const metadata = {
          ...record.metadata,
          title: agent.chatTitle,
          titleSource: agent.chatTitleSource,
          titleReadState: agent.titleReadState,
          customTitle: agent.customTitle,
          modelId: agent.modelId,
          lastResponseAt: agent.lastResponseAt,
        };
        if (JSON.stringify(record.metadata) !== JSON.stringify(metadata))
          this.storage.saveTerminalAgentRecovery({ ...record, metadata });
      }
    }
    this.events.publish({
      eventId: randomUUID(),
      createdAt: new Date().toISOString(),
      type: 'terminal.sessionChanged',
      session,
    });
  }

  /** Removes normal-shell scrollback after a graceful app quit while retaining Agent recovery context. */
  private clearOrdinaryHistoryAfterShutdown(): void {
    for (const persisted of this.storage.listWorkspaceSessions()) {
      let session: WorkspaceSession;
      try {
        session = normalizeWorkspaceSession(persisted);
      } catch {
        continue;
      }
      for (const candidate of session.tabs) {
        const parsed = TerminalTabSchema.safeParse(candidate);
        if (!parsed.success) continue;
        for (const pane of parsed.data.panes) {
          const recovery = this.storage.getTerminalAgentRecovery(
            session.workspaceId,
            parsed.data.id,
            pane.id,
          );
          if (!recovery) this.history.delete(session.workspaceId, pane.id);
        }
      }
    }
  }

  /** Checks only owned panes with an existing recovery record; it never scans system processes. */
  private async auditAgentRecoveryRecords(): Promise<void> {
    if (this.recoveryAuditRunning || this.shuttingDown) return;
    this.recoveryAuditRunning = true;
    try {
      await Promise.all(
        [...this.sessions.values()].map(async (managed) => {
          if (managed.session.target.kind !== 'local' || managed.session.state !== 'running')
            return;
          if (
            managed.session.agent &&
            Date.now() - Date.parse(managed.session.agent.updatedAt) >= 30 * 60_000 &&
            managed.session.agent.activity !== 'unknown'
          ) {
            managed.session = TerminalSessionSchema.parse({
              ...managed.session,
              agent: {
                ...managed.session.agent,
                activity: 'unknown',
                statusSequence: managed.session.agent.statusSequence + 1,
                updatedAt: new Date().toISOString(),
              },
            });
            this.publishSession(managed.session);
          }
          if (managed.session.agent)
            await this.inspectAgentForeground(managed, managed.session.agent.generation, 'audit');
          if (this.shuttingDown || managed.session.state !== 'running') return;
          const record = this.storage.getTerminalAgentRecovery(
            managed.session.workspaceId,
            managed.session.tabId,
            managed.session.paneId,
          );
          if (!record) return;
          if (shouldRetainInactiveAgentRecovery(record.status)) return;
          const activity = await managed.process
            .inspectClose()
            .catch(() => ({ requiresConfirmation: true }));
          // An inspection started while running may complete after shutdown has
          // saved a checkpoint and terminated the process. It is no longer exit evidence.
          if (this.shuttingDown || managed.session.state !== 'running') return;
          if (!activity.requiresConfirmation) {
            this.storage.deleteTerminalAgentRecovery(
              record.workspaceId,
              record.tabId,
              record.paneId,
            );
            return;
          }
          this.storage.saveTerminalAgentRecovery({
            ...record,
            status: 'live',
            updatedAt: new Date().toISOString(),
          });
        }),
      );
    } finally {
      this.recoveryAuditRunning = false;
    }
  }

  /** Schedules a bounded process-table confirmation after a shell or input boundary settles. */
  private scheduleAgentInspection(managed: ManagedSession, reason: AgentInspectionReason): void {
    if (managed.session.target.kind !== 'local' || managed.session.state !== 'running') return;
    if (reason === 'command-finished' && !managed.session.agent) return;
    if (reason === 'command-started' || reason === 'input-boundary')
      managed.agentExitConfirmed = false;
    if (managed.agentInspectionTimer) clearTimeout(managed.agentInspectionTimer);
    const expectedGeneration = managed.session.agent?.generation ?? 0;
    managed.agentInspectionTimer = setTimeout(() => {
      managed.agentInspectionTimer = undefined;
      const retries = reason === 'audit' || reason === 'fallback' ? [] : [1_200, 6_000];
      void this.inspectAgentForeground(managed, expectedGeneration, reason, retries);
    }, 350);
    managed.agentInspectionTimer.unref?.();
  }

  /** Applies only conclusive foreground evidence and fences stale asynchronous observations. */
  private async inspectAgentForeground(
    managed: ManagedSession,
    expectedGeneration: number,
    reason: AgentInspectionReason,
    retryDelays: readonly number[] = [],
  ): Promise<void> {
    const inspection = ++managed.agentInspectionGeneration;
    const observed = await managed.process
      .inspectForeground()
      .catch(() => ({ kind: 'unknown' as const }));
    if (
      managed.session.state !== 'running' ||
      inspection !== managed.agentInspectionGeneration ||
      (managed.session.agent?.generation ?? 0) !== expectedGeneration
    )
      return;
    const launchMayStillBeStarting =
      observed.kind === 'shell' &&
      !managed.session.agent &&
      (reason === 'command-started' || reason === 'input-boundary');
    if (
      (observed.kind === 'unknown' || observed.kind === 'other' || launchMayStillBeStarting) &&
      retryDelays.length > 0
    ) {
      managed.agentInspectionTimer = setTimeout(() => {
        managed.agentInspectionTimer = undefined;
        void this.inspectAgentForeground(managed, expectedGeneration, reason, retryDelays.slice(1));
      }, retryDelays[0]);
      managed.agentInspectionTimer.unref?.();
      return;
    }
    if (observed.kind === 'agent' && observed.agent && !managed.session.agent) {
      managed.agentExitConfirmed = false;
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        ...(isShellFallbackTitle(
          managed.session.terminalTitle,
          managed.shellName,
          managed.session.cwd,
        )
          ? { terminalTitle: undefined }
          : {}),
        agent: {
          kind: observed.agent,
          activity: 'unknown',
          generation: expectedGeneration + 1,
          statusSequence: 0,
          updatedAt: new Date().toISOString(),
        },
      });
      this.publishSession(managed.session);
      this.syncFallbackInspection(managed);
      return;
    }
    if (observed.kind !== 'shell' || !managed.session.agent || reason === 'command-started') return;
    const exitingAgent = managed.session.agent.kind;
    managed.agentExitConfirmed = true;
    managed.releaseMcp?.();
    managed.session = TerminalSessionSchema.parse({
      ...managed.session,
      agent: undefined,
      terminalTitle: terminalTitleAfterAgentExit(
        managed.session.terminalTitle,
        exitingAgent,
        managed.shellName,
        managed.session.cwd,
      ),
    });
    this.publishSession(managed.session);
    this.syncFallbackInspection(managed);
  }

  /** Keeps markerless local shells accurate without polling panes that cannot currently show an Agent. */
  private syncFallbackInspection(managed: ManagedSession): void {
    if (managed.agentFallbackTimer) {
      clearTimeout(managed.agentFallbackTimer);
      managed.agentFallbackTimer = undefined;
    }
    if (
      managed.process.commandMarkers ||
      managed.session.target.kind !== 'local' ||
      managed.session.state !== 'running' ||
      !managed.session.agent ||
      this.sessions.get(managed.session.id) !== managed
    )
      return;
    managed.agentFallbackTimer = setTimeout(() => {
      managed.agentFallbackTimer = undefined;
      void this.inspectAgentForeground(
        managed,
        managed.session.agent?.generation ?? 0,
        'fallback',
      ).finally(() => this.syncFallbackInspection(managed));
    }, AGENT_FALLBACK_INSPECTION_MS);
    managed.agentFallbackTimer.unref?.();
  }

  private require(sessionId: string): ManagedSession {
    const managed = this.sessions.get(sessionId);
    if (!managed)
      throw new HearthRuntimeError(
        'TERMINAL_SESSION_NOT_FOUND',
        `Terminal session ${sessionId} does not exist.`,
      );
    return managed;
  }

  /** Refreshes local CWD from the owned process before classifying relative paths. */
  private async refreshLocalCwd(managed: ManagedSession): Promise<string> {
    const cwd = await managed.process.resolveCwd().catch(() => undefined);
    if (!cwd || cwd === managed.session.cwd) return managed.session.cwd;
    managed.session = TerminalSessionSchema.parse({ ...managed.session, cwd });
    this.publishSession(managed.session);
    return cwd;
  }

  /** Bounds short-lived link contexts and removes entries that can no longer be activated. */
  private pruneLinkResolutions(managed: ManagedSession): void {
    const oldestAllowed = Date.now() - TERMINAL_LINK_RESOLUTION_TTL_MS;
    for (const [id, resolution] of managed.linkResolutions) {
      if (resolution.createdAt < oldestAllowed) managed.linkResolutions.delete(id);
    }
    while (managed.linkResolutions.size >= MAX_TERMINAL_LINK_RESOLUTIONS) {
      const oldestId = managed.linkResolutions.keys().next().value;
      if (!oldestId) break;
      managed.linkResolutions.delete(oldestId);
    }
  }

  private paneKey(
    input: Pick<TerminalCreateParams | TerminalSession, 'workspaceId' | 'tabId' | 'paneId'>,
  ): string {
    return `${input.workspaceId}\0${input.tabId}\0${input.paneId}`;
  }

  /** Refreshes a live Agent title while fencing exits, replacements, and stale asynchronous reads. */
  private async refreshAgentChatTitle(managed: ManagedSession): Promise<void> {
    const agent = managed.session.agent;
    if (!agent?.providerSessionId || !managed.bridgeToken || managed.agentTitleRefreshPending)
      return;
    managed.agentTitleRefreshPending = true;
    const requestGeneration = ++managed.agentTitleRefreshGeneration;
    const expectedAgentGeneration = agent.generation;
    const expectedProviderSessionId = agent.providerSessionId;
    try {
      const resolved = await this.agentBridge.resolveSessionTitle(
        managed.bridgeToken,
        agent.kind,
        expectedProviderSessionId,
      );
      const current = managed.session.agent;
      if (
        !resolved ||
        requestGeneration !== managed.agentTitleRefreshGeneration ||
        current?.generation !== expectedAgentGeneration ||
        current.providerSessionId !== expectedProviderSessionId ||
        managed.session.state !== 'running' ||
        current.customTitle ||
        (current.chatTitleSource === 'native' && nativeSessionTitle(current.chatTitle))
      )
        return;
      const title = mergeAgentChatTitle(
        current.chatTitle && current.chatTitleSource
          ? { title: current.chatTitle, source: current.chatTitleSource }
          : undefined,
        resolved.title,
        false,
      );
      const metadata = {
        ...current,
        ...(title ? { chatTitle: title.title, chatTitleSource: title.source } : {}),
        ...(resolved.modelId ? { modelId: resolved.modelId } : {}),
        ...(resolved.lastResponseAt &&
        (!current.lastResponseAt || resolved.lastResponseAt > current.lastResponseAt)
          ? { lastResponseAt: resolved.lastResponseAt }
          : {}),
      };
      if (JSON.stringify(metadata) === JSON.stringify(current)) return;
      managed.session = TerminalSessionSchema.parse({
        ...managed.session,
        agent: metadata,
      });
      this.publishSession(managed.session);
    } finally {
      if (requestGeneration === managed.agentTitleRefreshGeneration) {
        managed.agentTitleRefreshPending = false;
      }
    }
  }

  private async resolveCwd(input: TerminalCreateParams): Promise<string> {
    if (input.target.kind === 'ssh') return homedir();
    const cwd =
      input.cwd.kind === 'fixed'
        ? input.cwd.path
        : this.storage.getWorkspace(input.workspaceId)?.path;
    if (!cwd)
      throw new HearthRuntimeError(
        'TERMINAL_CWD_UNAVAILABLE',
        'Terminal workspace directory is unavailable.',
        true,
      );
    if (input.target.kind === 'local') {
      try {
        await access(cwd);
      } catch {
        throw new HearthRuntimeError(
          'TERMINAL_CWD_UNAVAILABLE',
          `Cannot access terminal cwd ${cwd}.`,
          true,
        );
      }
    }
    return cwd;
  }
}

const PROVIDER_TERMINAL_TITLES: Record<
  NonNullable<TerminalSession['agent']>['kind'],
  readonly string[]
> = {
  codex: ['codex'],
  claude: ['claude', 'claude code'],
  opencode: ['opencode'],
  pi: ['pi', 'π'],
};

/** Returns the stable product name shared by Runtime summaries and Renderer rows. */
function providerAgentDisplayName(kind: NonNullable<TerminalSession['agent']>['kind']): string {
  if (kind === 'claude') return 'Claude Code';
  if (kind === 'opencode') return 'OpenCode';
  if (kind === 'pi') return 'Pi';
  return 'Codex';
}

/** Preserves a shell-owned title and replaces only an absent or Provider-owned title after Agent exit. */
export function terminalTitleAfterAgentExit(
  currentTitle: string | undefined,
  agent: NonNullable<TerminalSession['agent']>['kind'],
  shellName: string,
  cwd: string,
): string {
  const normalized = currentTitle?.trim().toLowerCase();
  if (currentTitle && normalized && !PROVIDER_TERMINAL_TITLES[agent].includes(normalized))
    return currentTitle;
  return `${basename(shellName)} in ${basename(cwd) || cwd}`;
}

function isShellFallbackTitle(title: string | undefined, shellName: string, cwd: string): boolean {
  return title === `${basename(shellName)} in ${basename(cwd) || cwd}`;
}
