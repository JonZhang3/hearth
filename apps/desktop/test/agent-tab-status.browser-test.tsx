import { ProviderIcon } from '../src/renderer/features/providers/provider-icons';
import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { StrictMode } from 'react';
import {
  AgentActivitySchema,
  ChatTabSchema,
  TerminalTabSchema,
  WorkspaceAgentSummarySchema,
  type AgentActivity,
} from '@hearth/contracts';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';
import { agentKey } from '../src/renderer/store/agent-navigation';
import {
  AgentTabStatusIcon,
  ChatProviderTabIcon,
  TerminalAgentTabIcon,
} from '../src/renderer/features/shell/workspace-agent-tab-icon';
import { agentActivityColor } from '../src/renderer/features/shell/agent-activity-presentation';

const at = '2026-10-20T00:00:00.000Z';
const chat = ChatTabSchema.parse({
  id: 'chat',
  kind: 'chat',
  title: 'Chat',
  status: 'ready',
  workspaceId: 'workspace',
  threadId: 'thread',
  createdAt: at,
});
const terminal = TerminalTabSchema.parse({
  id: 'terminal',
  kind: 'terminal',
  title: 'Terminal',
  createdAt: at,
  activePaneId: 'pane',
  layout: { kind: 'leaf', paneId: 'pane' },
  panes: [{ id: 'pane', target: { kind: 'local' }, cwd: { kind: 'workspace' }, createdAt: at }],
});
const summary = (activity: AgentActivity, paneId?: string) =>
  WorkspaceAgentSummarySchema.parse({
    kind: paneId ? 'terminal' : 'chat',
    workspaceId: 'workspace',
    title: 'Agent',
    providerKind: 'codex',
    providerInstanceId: 'codex',
    activity,
    createdAt: at,
    updatedAt: at,
    lastResponseAt: null,
    completionId: 'completion',
    ...(paneId
      ? { tabId: 'terminal', paneId, sessionId: null, statusSequence: 1 }
      : { threadId: 'thread', tabId: 'chat', sequence: 1, sortAt: at }),
  });
async function run() {
  await initializeI18n(['zh-CN']);
  const host = document.createElement('div');
  document.body.append(host);
  const root = createRoot(host);
  const checks: string[] = [];
  const check = (name: string, condition: unknown) => {
    if (!condition) throw Error(name);
    checks.push(name);
  };
  const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  const probe = document.createElement('div');
  host.append(probe);
  const probeRoot = createRoot(probe);
  const renderProbe = (activity: AgentActivity, key: string) =>
    flushSync(() =>
      probeRoot.render(
        <StrictMode>
          <AgentTabStatusIcon key={key} activity={activity}>
            <span>Agent</span>
          </AgentTabStatusIcon>
        </StrictMode>,
      ),
    );
  try {
    for (const activity of ['connecting', 'working'] as const) {
      renderProbe(activity, activity);
      await wait(300);
      const svg = probe.querySelector('svg')!;
      const path = svg.querySelector('path')!;
      const before =
        activity === 'working' ? getComputedStyle(path).d : getComputedStyle(svg).transform;
      await wait(100);
      const after =
        activity === 'working' ? getComputedStyle(path).d : getComputedStyle(svg).transform;
      check(`StrictMode restores ${activity} animation`, before !== after);
    }
    renderProbe('connecting', 'transition');
    await wait(100);
    const path = probe.querySelector('path')!;
    const flat = getComputedStyle(path).d;
    renderProbe('working', 'transition');
    const growth = path.getAnimations().find((animation) => {
      const effect = animation.effect as KeyframeEffect;
      return effect.getTiming().iterations === 1 && 'd' in effect.getKeyframes()[0]!;
    });
    const frames = (growth?.effect as KeyframeEffect | undefined)?.getKeyframes();
    check('wave growth starts from the displayed circle', frames?.[0]?.d === flat);
    check('wave growth has distinct start and end shapes', frames?.[0]?.d !== frames?.at(-1)?.d);
    await wait(60);
    check(
      'wave growth renders an intermediate shape',
      getComputedStyle(path).d !== flat && growth?.playState === 'running',
    );
    await wait(300);
    const grown = getComputedStyle(path).d;
    await wait(100);
    check('wave travels after growth completes', getComputedStyle(path).d !== grown);
  } finally {
    flushSync(() => probeRoot.unmount());
    probe.remove();
  }
  flushSync(() =>
    root.render(
      <div className="flex gap-4 p-8">
        <div data-chat>
          <ChatProviderTabIcon tab={chat} />
        </div>
        <div data-terminal>
          <TerminalAgentTabIcon tab={terminal} />
        </div>
      </div>,
    ),
  );
  const icon = (kind: string) => host.querySelector(`[data-${kind}] [data-tab-activity]`)!;
  const set = (entries: ReturnType<typeof summary>[], receipts: Record<string, string> = {}) =>
    flushSync(() =>
      useAppStore.setState({
        workspaceAgentSummaries: entries,
        agentCompletionReadIds: receipts,
        terminalSessions: {},
      }),
    );
  for (const activity of AgentActivitySchema.options) {
    set([summary(activity), summary(activity, 'pane')]);
    for (const kind of ['chat', 'terminal']) {
      check(
        `${kind} projects ${activity}`,
        icon(kind).getAttribute('data-tab-activity') === activity,
      );
      const ring = icon(kind).querySelector('[data-tab-status-ring]');
      check(
        `${kind} ring visibility ${activity}`,
        Boolean(ring) === (activity !== 'idle' && activity !== 'unknown'),
      );
      if (ring) {
        const expected =
          activity === 'working'
            ? 'flow'
            : activity === 'waiting-input' || activity === 'waiting-permission'
              ? 'hold'
              : 'flat';
        const spinning = ring
          .getAnimations()
          .some(
            (animation) =>
              animation.playState === 'running' &&
              (animation.effect as KeyframeEffect)
                .getKeyframes()
                .some((frame) => 'transform' in frame),
          );
        check(
          `${kind} motion ${activity}`,
          ring.getAttribute('data-wave') === expected && spinning === (activity === 'connecting'),
        );
      }
      check(
        `${kind} stable icon width ${activity}`,
        icon(kind).getBoundingClientRect().width === 20,
      );
    }
  }
  const completed = summary('done');
  set([completed], { [agentKey(completed)]: 'completion' });
  check(
    'acknowledged completion clears ring',
    icon('chat').getAttribute('data-tab-activity') === 'idle',
  );
  set([summary('working', 'pane'), summary('waiting-permission', 'background')]);
  check(
    'background pane attention outranks active work',
    icon('terminal').getAttribute('data-tab-activity') === 'waiting-permission',
  );
  set([]);
  check(
    'plain terminal has no activity ring',
    icon('terminal').getAttribute('data-tab-activity') === 'idle',
  );
  set([summary('working')]);
  await wait(300);
  const ring = icon('chat').querySelector('[data-tab-status-ring]')!;
  const path = ring.querySelector('path')!;
  const wave = getComputedStyle(path).d;
  const rotation = getComputedStyle(ring).transform;
  await wait(100);
  check(
    'working wave deforms without rotating its container',
    getComputedStyle(path).d !== wave && getComputedStyle(ring).transform === rotation,
  );
  set([summary('waiting-input')]);
  // The wave decelerates into the hold before freezing.
  await wait(450);
  const paused = getComputedStyle(path).d;
  await wait(100);
  check('waiting wave freezes its phase', getComputedStyle(path).d === paused);
  set([summary('done')]);
  await wait(60);
  const intermediate = getComputedStyle(path).d;
  await wait(300);
  const flat = getComputedStyle(path).d;
  check(
    'completion smoothly flattens the wave',
    intermediate !== wave && intermediate !== flat && flat !== wave,
  );
  check('completion closes the ring', path.getAttribute('stroke-dasharray') === '100 0');
  flushSync(() =>
    root.render(
      <div className="flex gap-5 p-8">
        {AgentActivitySchema.options.map((activity) => (
          <div key={activity} data-state={activity}>
            <AgentTabStatusIcon activity={activity}>
              <ProviderIcon
                kind="codex"
                displayName="Codex"
                showTitle={false}
                className="size-3.5"
              />
            </AgentTabStatusIcon>
            <span className={agentActivityColor[activity]} data-color>
              {activity}
            </span>
          </div>
        ))}
      </div>,
    ),
  );
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle('dark', dark);
    await wait(300);
    for (const node of host.querySelectorAll('[data-state]')) {
      const ring = node.querySelector('[data-tab-status-ring]');
      if (!ring) continue;
      check(
        `shared Sidebar color ${dark} ${node.getAttribute('data-state')}`,
        getComputedStyle(ring).color ===
          getComputedStyle(node.querySelector('[data-color]')!).color,
      );
    }
  }
  return checks;
}
Object.assign(window, { runAgentTabStatusChecks: run });
