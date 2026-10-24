import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { MOTION_MS } from '@hearth/ui/lib/ease';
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

const RADIUS = 10.3;
const SAMPLES = 72;
/** Peak radial displacement of the liquid edge, in viewBox units (24 = icon size). */
const WAVE_AMPLITUDE = 0.42;
const TAU = Math.PI * 2;

/**
 * Liquid edge: two counter-travelling harmonics at different speeds, so the outline keeps
 * changing shape instead of reading as a rotating polygon. `envelope` calms the edge near the
 * arc tips; `time` is in seconds.
 */
function edgeOffset(angle: number, time: number, envelope: number): number {
  return (
    WAVE_AMPLITUDE *
    envelope *
    (0.62 * Math.sin(3 * angle - 2.2 * time) + 0.38 * Math.sin(5 * angle + 1.4 * time))
  );
}

/**
 * Closed ring starting at the top and running clockwise, built from cubic segments whose handles
 * follow the sampled tangent. `arcStart` and `arc` are pathLength units (0-100) of the visible
 * arc; the wave fades to zero at both tips and peaks mid-arc.
 */
function ringPath(time: number, amplitude: number, arcStart: number, arc: number): string {
  const step = TAU / SAMPLES;
  const radiusAt = (angle: number) => {
    if (amplitude === 0 || arc <= 0) return RADIUS;
    const along = (((((angle + Math.PI / 2) / TAU) * 100 - arcStart) % 100) + 100) % 100;
    const envelope = along < arc ? Math.sin((Math.PI * along) / arc) ** 1.5 : 0;
    return RADIUS + amplitude * edgeOffset(angle, time, envelope);
  };
  const point = (angle: number) => {
    const radius = radiusAt(angle);
    const slope = (radiusAt(angle + 1e-3) - radiusAt(angle - 1e-3)) / 2e-3;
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
  for (let index = 1; index <= SAMPLES; index++) {
    const next = point(-Math.PI / 2 + index * step);
    path += ` C${pair(previous.x + (previous.dx * step) / 3, previous.y + (previous.dy * step) / 3)} ${pair(next.x - (next.dx * step) / 3, next.y - (next.dy * step) / 3)} ${pair(next.x, next.y)}`;
    previous = next;
  }
  return `${path} Z`;
}

const FLAT_RING = ringPath(0, 0, 0, 100);

/**
 * Ring motion per activity. `flow` is how fast the liquid edge and the gap travel (0 freezes
 * them in place); `drift` is gap travel in pathLength units per second; `wave` scales the edge;
 * `comet` brightens the leading tip over a fading tail. `anchor` places static gaps (pathLength
 * units from the top) or closes the remaining gap from both ends.
 */
interface RingMotion {
  flow: number;
  drift: number;
  wave: number;
  comet: number;
  dash: readonly [number, number];
  anchor?: number | 'close';
}
const RING_MOTION: Partial<Record<AgentActivity, RingMotion>> = {
  connecting: { flow: 1, drift: 42, wave: 0, comet: 1, dash: [62, 38] },
  working: { flow: 1, drift: 25, wave: 1, comet: 1, dash: [78, 22] },
  'waiting-input': { flow: 0, drift: 25, wave: 1, comet: 0, dash: [78, 22] },
  'waiting-permission': { flow: 0, drift: 25, wave: 1, comet: 0, dash: [78, 22] },
  // Four arcs centered on the axes, with gaps on the diagonals.
  'plan-ready': { flow: 0, drift: 0, wave: 0, comet: 0, dash: [16, 9], anchor: 8 },
  done: { flow: 0, drift: 0, wave: 0, comet: 0, dash: [100, 0], anchor: 'close' },
  // One gap centered at the top; two opposed gaps for an interruption.
  failed: { flow: 0, drift: 0, wave: 0, comet: 0, dash: [90, 10], anchor: -5 },
  interrupted: { flow: 0, drift: 0, wave: 0, comet: 0, dash: [38, 12], anchor: -6 },
};
const ringWaveState = (motion: RingMotion | undefined) =>
  !motion ? undefined : motion.wave === 0 ? 'flat' : motion.flow > 0 ? 'flow' : 'hold';

/** Approximates `--easing-standard` for frame-driven tweens. */
const easeStandard = (t: number) => 1 - (1 - t) ** 4;

interface Tween {
  from: number;
  to: number;
  start: number;
  duration: number;
}
const tweenValue = (tween: Tween, now: number) => {
  const t = Math.min(1, (now - tween.start) / tween.duration);
  return tween.from + (tween.to - tween.from) * easeStandard(t);
};
const tweenDone = (tween: Tween, now: number) => now - tween.start >= tween.duration;

type RingChannel = 'flow' | 'wave' | 'comet' | 'dash' | 'gap' | 'offset';

/** Frame-driven ring state: every channel moves continuously from its on-screen value. */
class RingController {
  private values: Record<RingChannel, number> = {
    flow: 0,
    wave: 0,
    comet: 0,
    dash: 100,
    gap: 0,
    offset: 0,
  };
  private tweens: Partial<Record<RingChannel, Tween>> = {};
  private time = 0;
  private drift = 0;
  private frame = 0;
  private last = 0;
  private onScreen = true;
  private readonly observer: IntersectionObserver | undefined;
  private readonly reduce: MediaQueryList;

  constructor(
    private readonly view: Window,
    private readonly svg: SVGSVGElement,
    private readonly path: SVGPathElement,
  ) {
    this.reduce = view.matchMedia('(prefers-reduced-motion: reduce)');
    this.reduce.addEventListener('change', this.wake);
    // Pause the loop while the ring is scrolled or collapsed out of view.
    const Observer = (view as Window & { IntersectionObserver?: typeof IntersectionObserver })
      .IntersectionObserver;
    this.observer = Observer
      ? new Observer((entries) => {
          this.onScreen = entries[0]?.isIntersecting ?? true;
          this.wake();
        })
      : undefined;
    this.observer?.observe(svg);
  }

  /** Retargets every channel; the first call places the ring without animating. */
  set(motion: RingMotion, initial: boolean) {
    const now = this.view.performance.now();
    const { offset, gap } = this.values;
    const anchor =
      motion.anchor === 'close'
        ? offset + gap / 2
        : motion.anchor === undefined
          ? undefined
          : motion.anchor + 100 * Math.round((offset - motion.anchor) / 100);
    const targets: Partial<Record<RingChannel, number>> = {
      flow: motion.flow,
      wave: motion.wave,
      comet: motion.comet,
      dash: motion.dash[0],
      gap: motion.dash[1],
      ...(anchor === undefined ? {} : { offset: anchor }),
    };
    this.drift = motion.drift;
    for (const [channel, to] of Object.entries(targets) as [RingChannel, number][]) {
      if (initial || this.reduce.matches) {
        this.values[channel] = to;
        delete this.tweens[channel];
        continue;
      }
      // Decelerating into a hold takes longer than speeding up out of one.
      const duration =
        channel === 'flow' && to < this.values.flow ? MOTION_MS.spring : MOTION_MS.emphasis;
      this.tweens[channel] = { from: this.values[channel], to, start: now, duration };
    }
    this.wake();
  }

  dispose() {
    this.view.cancelAnimationFrame(this.frame);
    this.frame = 0;
    this.observer?.disconnect();
    this.reduce.removeEventListener('change', this.wake);
  }

  private readonly wake = () => {
    if (this.frame) return;
    this.last = this.view.performance.now();
    this.render();
    if (this.active()) this.frame = this.view.requestAnimationFrame(this.tick);
  };

  private active() {
    if (this.reduce.matches || !this.onScreen) return false;
    return Object.keys(this.tweens).length > 0 || this.values.flow > 0;
  }

  private readonly tick = (now: number) => {
    const dt = Math.min(0.05, (now - this.last) / 1000);
    this.last = now;
    for (const [channel, tween] of Object.entries(this.tweens) as [RingChannel, Tween][]) {
      if (channel === 'offset') continue;
      this.values[channel] = tweenValue(tween, now);
      if (tweenDone(tween, now)) delete this.tweens[channel];
    }
    const flow = this.values.flow;
    this.time += dt * flow;
    const offsetTween = this.tweens.offset;
    if (offsetTween) {
      this.values.offset = tweenValue(offsetTween, now);
      if (tweenDone(offsetTween, now)) delete this.tweens.offset;
    } else {
      this.values.offset -= dt * flow * this.drift;
    }
    this.render();
    this.frame = this.active() ? this.view.requestAnimationFrame(this.tick) : 0;
  };

  private render() {
    const { wave, comet, dash, gap, offset } = this.values;
    const arcStart = ((-offset % 100) + 100) % 100;
    this.path.setAttribute(
      'd',
      wave > 0.001 ? ringPath(this.time, wave, arcStart, dash) : FLAT_RING,
    );
    const round = (value: number) => Math.round(value * 1000) / 1000;
    this.path.setAttribute('stroke-dasharray', `${round(dash)} ${round(gap)}`);
    this.path.setAttribute('stroke-dashoffset', String(round(offset)));
    // Comet: full strength at the leading tip, fading toward the tail of the arc.
    if (comet > 0.01 && gap > 0.5) {
      const tail = 1 - 0.7 * comet;
      const from = (arcStart / 100) * 360;
      const span = (dash / 100) * 360;
      const mask = `conic-gradient(from ${from.toFixed(2)}deg, rgb(0 0 0 / ${tail.toFixed(3)}) 0deg, #000 ${span.toFixed(2)}deg, #000 ${(span + 12).toFixed(2)}deg, rgb(0 0 0 / ${tail.toFixed(3)}) ${(span + 14).toFixed(2)}deg)`;
      this.svg.style.setProperty('mask-image', mask);
    } else {
      this.svg.style.removeProperty('mask-image');
    }
  }
}

/** Owns ring motion so activity changes continue from what is on screen. */
function useRingMotion(activity: AgentActivity) {
  const svgRef = useRef<SVGSVGElement>(null);
  const pathRef = useRef<SVGPathElement>(null);
  const controller = useRef<{ path: SVGPathElement; ring: RingController } | null>(null);
  const motion = RING_MOTION[activity];
  useLayoutEffect(() => {
    const svg = svgRef.current;
    const path = pathRef.current;
    const view = path?.ownerDocument.defaultView;
    if (!svg || !path || !view || !motion) {
      controller.current?.ring.dispose();
      controller.current = null;
      return;
    }
    let initial = false;
    if (controller.current?.path !== path) {
      controller.current?.ring.dispose();
      controller.current = { path, ring: new RingController(view, svg, path) };
      initial = true;
    }
    controller.current.ring.set(motion, initial);
  }, [motion]);
  useLayoutEffect(
    () => () => {
      controller.current?.ring.dispose();
      controller.current = null;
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
          data-wave={ringWaveState(RING_MOTION[activity])}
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
