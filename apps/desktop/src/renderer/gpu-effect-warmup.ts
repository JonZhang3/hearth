/** Long enough to sweep every blur radius the UI animates through the GPU. */
const WARMUP_DURATION_MS = 320;
/** Menus can be opened soon after launch, so a busy Renderer must not postpone warm-up forever. */
const WARMUP_IDLE_TIMEOUT_MS = 3_000;

type WarmupWindow = Pick<Window, 'document' | 'requestAnimationFrame' | 'requestIdleCallback'>;

/**
 * Each probe reproduces one GPU effect family used by animated UI surfaces, with the same utilities
 * and value ranges, so Skia compiles and persists the matching pipelines before a user opens a
 * Select, Context Menu, Popover, or Dialog on a cold shader cache. Keep them in sync with those
 * components when their effects change.
 */
const WARMUP_PROBES: readonly {
  className: string;
  keyframes: Keyframe[];
  wrapperClassName?: string;
}[] = [
  // Select items, Inputs, Checkboxes, ActionSwap, Stateful buttons, and interaction panels.
  { className: 'bg-popover', keyframes: [{ filter: 'blur(10px)' }, { filter: 'blur(0px)' }] },
  // Context Menu and PopoverMorph: a rounded clip-path morph inside a drop-shadow positioner.
  {
    className: 'rounded-xl border border-border/80 bg-popover',
    wrapperClassName: 'drop-shadow-md',
    keyframes: [
      { clipPath: 'inset(45% 45% 45% 45% round 10px)' },
      { clipPath: 'inset(0 0 0 0 round 12px)' },
    ],
  },
  // Disclosure reveals that clip from the bottom edge.
  {
    className: 'bg-card',
    keyframes: [{ clipPath: 'inset(0 0 100% 0)' }, { clipPath: 'inset(0 0 0% 0)' }],
  },
  // Dialog, AlertDialog, and Sheet overlays fade over a backdrop blur.
  { className: 'bg-black/10 backdrop-blur-xs', keyframes: [{ opacity: 0 }, { opacity: 1 }] },
  // Sticky Plan card headers.
  { className: 'bg-card/95 backdrop-blur-md', keyframes: [{ opacity: 0 }, { opacity: 1 }] },
  // Composer menus.
  {
    className:
      'bg-[color-mix(in_oklab,var(--popover)_66%,transparent)] shadow-lg shadow-foreground/5 backdrop-blur-xl',
    keyframes: [{ opacity: 0 }, { opacity: 1 }],
  },
];

/** Runs once the document is visible, because hidden windows produce no frames to compile. */
function whenVisible(document: Document, callback: () => void): void {
  if (document.visibilityState === 'visible') {
    callback();
    return;
  }
  const listener = () => {
    if (document.visibilityState !== 'visible') return;
    document.removeEventListener('visibilitychange', listener);
    callback();
  };
  document.addEventListener('visibilitychange', listener);
}

/** Renders the probes in a visually imperceptible layer, then removes it after the animations end. */
function runWarmup(target: WarmupWindow): void {
  const { document } = target;
  const host = document.createElement('div');
  host.setAttribute('aria-hidden', 'true');
  // The layer must stay inside the viewport and above opaque content, otherwise the compositor
  // culls it and no pipeline is compiled; a 1% opacity 40px corner is not perceptible.
  host.style.cssText =
    'position:fixed;left:0;top:0;width:40px;height:40px;opacity:0.01;pointer-events:none;z-index:2147483647;contain:strict;overflow:hidden';

  const animations = WARMUP_PROBES.map(({ className, keyframes, wrapperClassName }) => {
    const element = document.createElement('div');
    element.className = className;
    element.style.cssText = 'position:absolute;inset:0';
    const wrapper = wrapperClassName ? document.createElement('div') : element;
    if (wrapper !== element) {
      wrapper.className = wrapperClassName!;
      wrapper.append(element);
    }
    wrapper.style.cssText = 'position:absolute;inset:4px';
    host.append(wrapper);
    return element.animate(keyframes, WARMUP_DURATION_MS);
  });
  document.body.append(host);

  void Promise.allSettled(animations.map((animation) => animation.finished)).then(() => {
    // Let the final keyframe reach the GPU before the probes disappear.
    target.requestAnimationFrame(() => target.requestAnimationFrame(() => host.remove()));
  });
}

/**
 * Pre-compiles GPU pipelines for animated blur, drop-shadow, clip-path, and backdrop effects once
 * per launch. After a fresh install the shader caches are empty, and compiling them during the first
 * menu animation drops frames; warm launches find the pipelines on disk and finish almost instantly.
 * It runs on every launch because Chromium and GPU driver updates invalidate those caches silently.
 */
export function scheduleGpuEffectWarmup(target: WarmupWindow = window): void {
  target.requestIdleCallback(() => whenVisible(target.document, () => runWarmup(target)), {
    timeout: WARMUP_IDLE_TIMEOUT_MS,
  });
}
