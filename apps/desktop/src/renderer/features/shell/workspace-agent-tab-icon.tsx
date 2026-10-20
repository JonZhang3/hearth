import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { EASE_STANDARD_CSS, MOTION_MS } from '@hearth/ui/lib/ease';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { HugeiconsIcon } from '@hugeicons/react';
import { Chat01Icon, ComputerTerminal01Icon } from '@hugeicons/core-free-icons';
import type { AgentActivity, ChatTab, TerminalTab } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';
import { useAppStore } from '../../store/app-store';
import {
  COLLAPSED_AGENT_ACTIVITY_PRIORITY,
  visibleAgentActivity,
} from '../../store/agent-navigation';
import { ProviderIcon } from '../providers/provider-icons';
import { providerDisplayName } from '../providers/provider-presentation';
import { agentActivityColor } from './agent-activity-presentation';
import './workspace-agent-tab-icon.css';

/** Matching cubic segments keep both the traveling wave and completion morph smooth. */
function ringPath(amplitude: number, phase = 0): string {
  const step = (Math.PI * 2) / 48;
  const point = (angle: number) => {
    const radius = 10.3 + amplitude * Math.sin(6 * angle - phase);
    const slope = amplitude * 6 * Math.cos(6 * angle - phase);
    return {
      x: 12 + radius * Math.cos(angle),
      y: 12 + radius * Math.sin(angle),
      dx: slope * Math.cos(angle) - radius * Math.sin(angle),
      dy: slope * Math.sin(angle) + radius * Math.cos(angle),
    };
  };
  const pair = (x: number, y: number) => `${x.toFixed(3)},${y.toFixed(3)}`;
  let previous = point(-Math.PI / 2);
  let path = `M${pair(previous.x, previous.y)}`;
  for (let index = 1; index <= 48; index++) {
    const next = point(-Math.PI / 2 + index * step);
    path += ` C${pair(previous.x + (previous.dx * step) / 3, previous.y + (previous.dy * step) / 3)} ${pair(next.x - (next.dx * step) / 3, next.y - (next.dy * step) / 3)} ${pair(next.x, next.y)}`;
    previous = next;
  }
  return `${path} Z`;
}

const FLAT_RING = ringPath(0);
// Dense phases keep linear path interpolation from visibly flattening the crests between frames.
const WAVE_PHASES = Array.from({ length: 24 }, (_, index) =>
  ringPath(0.55, (index * Math.PI) / 12),
);
const WAVE_FRAMES = [...WAVE_PHASES, WAVE_PHASES[0]].map((path) => ({ d: `path("${path}")` }));
const WAVE_MS = 1_200;
const FLOW_MS = 4_000;
const SPIN_MS = 2_400;

/**
 * Ring motion per activity. `wave` drives the outline: `flow` travels, `hold` freezes the current
 * phase, `flat` settles into a circle. `anchor` places the static gaps (in pathLength units from the
 * top) or closes the remaining gap symmetrically; without one the gap stays where it is.
 */
interface RingMotion {
  wave: 'flow' | 'hold' | 'flat';
  spin?: boolean;
  dash: readonly [number, number];
  anchor?: number | 'close';
}
const RING_MOTION: Partial<Record<AgentActivity, RingMotion>> = {
  connecting: { wave: 'flat', spin: true, dash: [62, 38] },
  working: { wave: 'flow', dash: [78, 22] },
  'waiting-input': { wave: 'hold', dash: [78, 22] },
  'waiting-permission': { wave: 'hold', dash: [78, 22] },
  // Four arcs centered on the axes, with gaps on the diagonals.
  'plan-ready': { wave: 'flat', dash: [16, 9], anchor: 8 },
  done: { wave: 'flat', dash: [100, 0], anchor: 'close' },
  // One gap centered at the top; two opposed gaps for an interruption.
  failed: { wave: 'flat', dash: [90, 10], anchor: -5 },
  interrupted: { wave: 'flat', dash: [38, 12], anchor: -6 },
};

interface RingState {
  path: SVGPathElement;
  svg: SVGSVGElement;
  motion?: RingMotion;
  wave?: Animation;
  flow?: Animation;
  spin?: Animation;
  transitions: Animation[];
  stopRamp?: () => void;
}

const numbers = (value: string) => value.match(/-?[\d.]+/g)?.map(Number) ?? [];

/** Eases playback rate so the wave and gap decelerate into a hold or accelerate out of one. */
function rampRate(
  view: Window,
  animations: Animation[],
  from: number,
  to: number,
  done?: () => void,
): () => void {
  const duration = to > from ? MOTION_MS.emphasis : MOTION_MS.spring;
  const start = view.performance.now();
  let frame = 0;
  const tick = (now: number) => {
    const t = Math.min(1, (now - start) / duration);
    const eased = to > from ? t * t : 1 - (1 - t) * (1 - t);
    for (const animation of animations) animation.playbackRate = from + (to - from) * eased;
    if (t < 1) frame = view.requestAnimationFrame(tick);
    else done?.();
  };
  frame = view.requestAnimationFrame(tick);
  return () => view.cancelAnimationFrame(frame);
}

/** Moves between activities from the exact on-screen phase, gap position, and rotation. */
function applyRingMotion(state: RingState, next: RingMotion, view: Window) {
  const { path, svg } = state;
  const previous = state.motion;
  state.motion = next;
  state.stopRamp?.();
  state.stopRamp = undefined;
  const reduce = view.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Fold rigid rotation into the dash offset so leaving `connecting` keeps the arc in place.
  const style = view.getComputedStyle(path);
  // Snapshot before cancelling transitions or replacing the underlying path.
  const outline = style.d;
  let offset = numbers(style.strokeDashoffset)[0] ?? 0;
  const [dash = 100, gap = 0] = numbers(style.strokeDasharray);
  if (state.spin && !next.spin) {
    const time = Number(state.spin.currentTime ?? 0);
    offset -= ((time % SPIN_MS) / SPIN_MS) * 100;
    state.spin.cancel();
    state.spin = undefined;
  }
  if (state.flow && next.wave !== 'flow' && next.wave !== 'hold') {
    state.flow.cancel();
    state.flow = undefined;
  }
  for (const animation of state.transitions) animation.cancel();
  state.transitions = [];

  const target =
    next.anchor === 'close'
      ? offset + gap / 2
      : next.anchor === undefined
        ? offset
        : next.anchor + 100 * Math.round((offset - next.anchor) / 100);
  const commit = () => {
    path.setAttribute('stroke-dasharray', `${next.dash[0]} ${next.dash[1]}`);
    if (!state.flow) path.setAttribute('stroke-dashoffset', String(target));
  };

  if (reduce) {
    state.wave?.cancel();
    state.wave = undefined;
    state.flow?.cancel();
    state.flow = undefined;
    state.spin?.cancel();
    state.spin = undefined;
    path.setAttribute('d', next.wave === 'flat' ? FLAT_RING : WAVE_PHASES[0]!);
    commit();
    return;
  }

  // Outline: travel, freeze in place, or settle flat from the displayed phase.
  if (next.wave === 'flat') {
    if (state.wave) {
      state.wave.cancel();
      state.wave = undefined;
      path.setAttribute('d', FLAT_RING);
      state.transitions.push(
        path.animate([{ d: outline }, { d: `path("${FLAT_RING}")` }], {
          duration: MOTION_MS.emphasis,
          easing: EASE_STANDARD_CSS,
        }),
      );
    } else path.setAttribute('d', FLAT_RING);
  } else if (!state.wave) {
    path.setAttribute('d', WAVE_PHASES[0]!);
    const wave = path.animate(WAVE_FRAMES, { duration: WAVE_MS, iterations: Infinity });
    state.wave = wave;
    if (previous) {
      // Grow the crests out of the current circle before they start to travel.
      wave.pause();
      const grow = path.animate([{ d: outline }, { d: `path("${WAVE_PHASES[0]}")` }], {
        duration: MOTION_MS.emphasis,
        easing: EASE_STANDARD_CSS,
      });
      state.transitions.push(grow);
      if (next.wave === 'flow')
        grow.finished.then(
          () => state.wave === wave && wave.play(),
          () => {},
        );
    } else if (next.wave === 'hold') wave.pause();
  }

  // Gap travel follows the wave so a hold freezes both together.
  if (next.wave === 'flow' && !state.flow) {
    path.setAttribute('stroke-dashoffset', String(offset));
    state.flow = path.animate([{ strokeDashoffset: offset }, { strokeDashoffset: offset - 100 }], {
      duration: FLOW_MS,
      iterations: Infinity,
    });
  }
  const travelling = [state.wave, state.flow].filter(
    (animation): animation is Animation => animation !== undefined,
  );
  if (next.wave === 'flow' && previous?.wave === 'hold') {
    for (const animation of travelling) {
      animation.playbackRate = 0;
      animation.play();
    }
    state.stopRamp = rampRate(view, travelling, 0, 1);
  } else if (next.wave === 'hold' && previous?.wave === 'flow') {
    state.stopRamp = rampRate(view, travelling, 1, 0, () => {
      for (const animation of travelling) {
        animation.pause();
        animation.playbackRate = 1;
      }
    });
  } else if (next.wave === 'hold') {
    for (const animation of travelling) animation.pause();
  }

  // Dash pattern and anchor; a close grows both ends of the arc toward the gap's center.
  if (previous && (dash !== next.dash[0] || gap !== next.dash[1] || target !== offset)) {
    const frames: Keyframe[] = [
      { strokeDasharray: `${dash} ${gap}` },
      { strokeDasharray: `${next.dash[0]} ${next.dash[1]}` },
    ];
    if (!state.flow) {
      frames[0]!.strokeDashoffset = offset;
      frames[1]!.strokeDashoffset = target;
    }
    state.transitions.push(
      path.animate(frames, { duration: MOTION_MS.emphasis, easing: EASE_STANDARD_CSS }),
    );
  }
  commit();

  if (next.spin && !state.spin) {
    state.spin = svg.animate([{ transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }], {
      duration: SPIN_MS,
      iterations: Infinity,
    });
  }
}

/** Owns every ring motion so state changes continue from what is on screen. */
function useRingMotion(activity: AgentActivity) {
  const svgRef = useRef<SVGSVGElement>(null);
  const pathRef = useRef<SVGPathElement>(null);
  const state = useRef<RingState | null>(null);
  const motion = RING_MOTION[activity];
  useLayoutEffect(() => {
    const svg = svgRef.current;
    const path = pathRef.current;
    const view = path?.ownerDocument.defaultView;
    if (!svg || !path || !view || !motion) {
      state.current = null;
      return;
    }
    if (state.current?.path !== path) state.current = { path, svg, transitions: [] };
    const current = state.current;
    applyRingMotion(current, motion, view);
    const preference = view.matchMedia('(prefers-reduced-motion: reduce)');
    const reapply = () => {
      current.motion = undefined;
      applyRingMotion(current, motion, view);
    };
    preference.addEventListener('change', reapply);
    return () => preference.removeEventListener('change', reapply);
  }, [motion]);
  useLayoutEffect(
    () => () => {
      const current = state.current;
      current?.stopRamp?.();
      for (const animation of [
        current?.wave,
        current?.flow,
        current?.spin,
        ...(current?.transitions ?? []),
      ])
        animation?.cancel();
      // StrictMode replays setup against the same DOM; cancelled handles cannot be reused.
      if (current) current.wave = undefined;
      state.current = null;
    },
    [],
  );
  return { svgRef, pathRef };
}

/** Keeps Provider identity and tab geometry stable while displaying Runtime activity. */
export function AgentTabStatusIcon({
  activity,
  children,
}: {
  activity: AgentActivity;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const visible = activity !== 'idle' && activity !== 'unknown';
  const { svgRef, pathRef } = useRingMotion(activity);
  const label = visible ? t(`navigation.agentActivity.${activity}`) : undefined;
  return (
    <span
      className="relative grid size-5 shrink-0 place-items-center"
      data-tab-activity={activity}
      role={visible ? 'img' : undefined}
      aria-label={label}
      title={label}
    >
      {children}
      {visible ? (
        <svg
          ref={svgRef}
          data-tab-status-ring
          data-wave={RING_MOTION[activity]?.wave}
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className={cn(
            'agent-tab-status-ring pointer-events-none absolute size-6',
            agentActivityColor[activity],
          )}
        >
          <path
            ref={pathRef}
            d={FLAT_RING}
            pathLength="100"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      ) : null}
    </span>
  );
}

/** Uses the same activity projection and completion receipts as the Sidebar Chat row. */
export function ChatProviderTabIcon({ tab }: { tab: ChatTab }) {
  const { kind, activity } = useAppStore(
    useShallow((state) => {
      const summary = state.workspaceAgentSummaries.find(
        (agent) => agent.kind === 'chat' && agent.threadId === tab.threadId,
      );
      const instanceId = state.chatThreads[tab.threadId]?.snapshot?.thread.providerInstanceId;
      return {
        kind:
          summary?.providerKind ??
          state.providerEntries.find((entry) => entry.config.instanceId === instanceId)?.config
            .kind,
        activity: summary
          ? visibleAgentActivity(summary, state.agentCompletionReadIds)
          : ('idle' as const),
      };
    }),
  );
  return (
    <AgentTabStatusIcon activity={activity}>
      {kind ? (
        <ProviderIcon
          kind={kind}
          displayName={providerDisplayName(kind)}
          showTitle={false}
          className="size-3.5"
        />
      ) : (
        <HugeiconsIcon icon={Chat01Icon} className="size-3.5" aria-hidden="true" />
      )}
    </AgentTabStatusIcon>
  );
}

/** Keeps active-pane identity while surfacing work or attention in any pane of the tab. */
export function TerminalAgentTabIcon({ tab }: { tab: TerminalTab }) {
  const { kind, activity } = useAppStore(
    useShallow((state) => {
      const summaries = state.workspaceAgentSummaries.filter(
        (agent) => agent.kind === 'terminal' && agent.tabId === tab.id,
      );
      const sessions = Object.values(state.terminalSessions).filter(
        (candidate) => candidate.tabId === tab.id,
      );
      const summary = summaries.find(
        (agent) => agent.kind === 'terminal' && agent.paneId === tab.activePaneId,
      );
      const session = sessions.find((candidate) => candidate.paneId === tab.activePaneId);
      const activities = summaries.map((agent) =>
        visibleAgentActivity(agent, state.agentCompletionReadIds),
      );
      for (const candidate of sessions) {
        if (
          !summaries.some(
            (agent) => agent.kind === 'terminal' && agent.paneId === candidate.paneId,
          ) &&
          candidate.agent
        ) {
          // Completion badges need the summary's durable receipt identity.
          activities.push(candidate.agent.activity === 'done' ? 'idle' : candidate.agent.activity);
        }
      }
      return {
        kind: summary?.providerKind ?? session?.agent?.kind,
        activity:
          COLLAPSED_AGENT_ACTIVITY_PRIORITY.find((activity) => activities.includes(activity)) ??
          'idle',
      };
    }),
  );
  return (
    <AgentTabStatusIcon activity={activity}>
      {kind ? (
        <ProviderIcon
          kind={kind}
          displayName={providerDisplayName(kind)}
          showTitle={false}
          className="size-3.5"
        />
      ) : (
        <HugeiconsIcon icon={ComputerTerminal01Icon} className="size-3.5" aria-hidden="true" />
      )}
    </AgentTabStatusIcon>
  );
}
