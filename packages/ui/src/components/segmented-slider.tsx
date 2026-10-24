'use client';

import * as React from 'react';
import * as SliderPrimitive from '@radix-ui/react-slider';
import { ZapIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { AnimatePresence, motion, useAnimate, useReducedMotion } from 'motion/react';

import { SPRING_SWAP } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

export interface SegmentedSliderStep {
  value: string;
  label: string;
}

export interface SegmentedSliderProps {
  steps: SegmentedSliderStep[];
  value: string;
  onValueChange: (value: string) => void;
  disabled?: boolean;
  className?: string;
  'aria-label'?: string;
  /**
   * When `steps[0].value` matches this, that first step renders as true zero
   * progress (an empty track, thumb at the far left) instead of the usual
   * non-zero starting fill — for a genuine "Off" state, as opposed to a real
   * lowest-effort level like "Low" that should still read as partially filled.
   */
  emptyValue?: string;
  /** Fast mode: streaks and speed lines run through the fill, and the knob carries a glowing bolt. */
  boost?: boolean;
  /** Adaptive reasoning: the slider locks, the track breathes, and the fill shows `autoLabel`. */
  auto?: boolean;
  /** Label shown in the fill while `auto` is on. */
  autoLabel?: string;
}

/** Knob diameter (`size-6.5`), deliberately taller than the `h-6` track so it overhangs the bar. */
const KNOB_SIZE = 26;
const KNOB_RADIUS = KNOB_SIZE / 2;
/** Half the track height: the center of the track's rounded end caps, in px. */
const TRACK_CAP = 12;
/** Room the fill label needs on top of its own text: left padding, knob, insets, and a small gap. */
const LABEL_RESERVED = 12 + KNOB_RADIUS + 6;
/** Gap between the knob and a label set outside the fill, in px. */
const OUTSIDE_LABEL_GAP = 8;
/** Clearance kept between an outside label and the next tick mark, in px. */
const TICK_CLEARANCE = 6;

/** Staggered speed lines drawn through a boosted fill. */
const SPEED_LINES = [
  { top: '28%', duration: '1.05s', delay: '0s' },
  { top: '52%', duration: '0.85s', delay: '0.35s' },
  { top: '72%', duration: '1.25s', delay: '0.6s' },
  { top: '40%', duration: '1.4s', delay: '0.9s' },
];

// A cool-to-hot "heat" ramp, defined in OKLCH so lightness stays even and white labels keep their
// contrast at every step: calm teal-blue at low effort, saturated azure and indigo through the
// middle, violet-magenta near the top, and a magenta-to-coral glow only at the very highest step.
// Each stop is a two-tone gradient (start -> end); hues are unwrapped (390 = 30) so interpolation
// always travels the short way round the wheel.
interface Tone {
  l: number;
  c: number;
  h: number;
}
const TONE_STOPS: Array<{ at: number; from: Tone; to: Tone }> = [
  { at: 0, from: { l: 0.64, c: 0.12, h: 215 }, to: { l: 0.66, c: 0.14, h: 240 } },
  { at: 0.34, from: { l: 0.6, c: 0.19, h: 255 }, to: { l: 0.62, c: 0.2, h: 268 } },
  { at: 0.67, from: { l: 0.56, c: 0.23, h: 285 }, to: { l: 0.6, c: 0.24, h: 315 } },
  { at: 1, from: { l: 0.6, c: 0.25, h: 335 }, to: { l: 0.7, c: 0.19, h: 395 } },
];

function mixTone(a: Tone, b: Tone, k: number): Tone {
  return { l: a.l + (b.l - a.l) * k, c: a.c + (b.c - a.c) * k, h: a.h + (b.h - a.h) * k };
}

/** Interpolates the two-tone gradient for a relative position (0-1) along the heat ramp. */
function toneAt(t: number) {
  const clamped = Math.min(1, Math.max(0, t));
  for (let i = 0; i < TONE_STOPS.length - 1; i++) {
    const a = TONE_STOPS[i]!;
    const b = TONE_STOPS[i + 1]!;
    if (clamped >= a.at && clamped <= b.at) {
      const k = (clamped - a.at) / (b.at - a.at || 1);
      return { from: mixTone(a.from, b.from, k), to: mixTone(a.to, b.to, k) };
    }
  }
  const last = TONE_STOPS[TONE_STOPS.length - 1]!;
  return { from: last.from, to: last.to };
}

function oklch({ l, c, h }: Tone) {
  return `oklch(${l.toFixed(3)} ${c.toFixed(3)} ${(h % 360).toFixed(1)})`;
}

// Directional label swap, odometer-style: moving to a *higher* step slides the
// old label up and out while the new one rises in from below; moving to a
// *lower* step reverses both — old label down and out, new one drops in from above.
const LABEL_VARIANTS = {
  enter: (direction: number) => ({ y: direction >= 0 ? 10 : -10, opacity: 0 }),
  center: { y: 0, opacity: 1 },
  exit: (direction: number) => ({ y: direction >= 0 ? -10 : 10, opacity: 0 }),
};

interface AnimatedStepLabelProps {
  stepKey: number;
  text: string | undefined;
  direction: number;
  reduceMotion: boolean;
  className?: string;
}

/** One step's label, cross-fading/sliding into the same spot whenever `stepKey` changes. */
function AnimatedStepLabel({
  stepKey,
  text,
  direction,
  reduceMotion,
  className,
}: AnimatedStepLabelProps) {
  return (
    <AnimatePresence custom={direction} initial={false}>
      <motion.span
        key={stepKey}
        custom={direction}
        variants={reduceMotion ? undefined : LABEL_VARIANTS}
        initial={reduceMotion ? false : 'enter'}
        animate="center"
        exit={reduceMotion ? undefined : 'exit'}
        transition={reduceMotion ? { duration: 0 } : SPRING_SWAP}
        className={cn(
          'absolute inset-0 flex items-center truncate text-[length:var(--ui-font-size)] font-medium whitespace-nowrap',
          className,
        )}
      >
        {text}
      </motion.span>
    </AnimatePresence>
  );
}

/**
 * A discrete, labeled slider that snaps to named steps (e.g. Low/Medium/High/Extra High).
 * Drag and keyboard both move in whole steps; the caller's `onValueChange` fires once per
 * drag (at release) and once per keypress, never per intermediate frame.
 *
 * The domain is normally shifted (`min=-1`) so the *first* step already fills a full `1/n`
 * share of the bar — not zero — matching the reference design where even the lowest level
 * shows a solid, labeled block rather than an empty track. When `emptyValue` matches the
 * first step (a genuine "Off"), the domain reverts to the classic `min=0` instead, so that
 * step alone renders as true zero progress.
 *
 * The thumb is a round knob nested inside the fill's leading edge (or the track's left edge for
 * an empty "Off" step), so it reads as part of the bar rather than a generic web slider handle.
 */
function SegmentedSlider({
  steps,
  value,
  onValueChange,
  disabled,
  className,
  emptyValue,
  boost = false,
  auto = false,
  autoLabel,
  'aria-label': ariaLabel,
}: SegmentedSliderProps) {
  const reduceMotion = useReducedMotion() ?? false;
  const stepCount = steps.length;
  const lastIndex = Math.max(stepCount - 1, 0);
  const hasEmptyFirstStep = stepCount > 0 && steps[0]?.value === emptyValue;
  const domainMin = hasEmptyFirstStep ? 0 : -1;
  const valueIndex = Math.max(
    0,
    steps.findIndex((step) => step.value === value),
  );
  const [liveIndex, setLiveIndex] = React.useState(valueIndex);
  React.useEffect(() => setLiveIndex(valueIndex), [valueIndex]);
  const locked = Boolean(disabled) || auto || stepCount < 2;

  // Derives drag/step direction from the change itself (no extra render): read and
  // update a ref during render, the same pattern React's docs use for adjusting
  // state from a prop/value change without an effect round-trip.
  const dragRef = React.useRef({ prevIndex: liveIndex, direction: 1 });
  if (liveIndex !== dragRef.current.prevIndex) {
    dragRef.current = {
      prevIndex: liveIndex,
      direction: liveIndex > dragRef.current.prevIndex ? 1 : -1,
    };
  }
  const direction = dragRef.current.direction;

  const clampIndex = (index: number | undefined) => Math.min(lastIndex, Math.max(0, index ?? 0));
  // The same ratio Radix computes internally to place the Range/Thumb — ticks, labels, and the
  // knob offset all call this directly so they stay in lockstep if the domain ever changes.
  const percentAt = (index: number) =>
    ((index - domainMin) / (Math.max(lastIndex, 1) - domainMin)) * 100;

  const activeStep = steps[liveIndex];
  const isEmpty = hasEmptyFirstStep && liveIndex === 0;
  const isPeak = !isEmpty && stepCount >= 3 && liveIndex === lastIndex;
  const fillPercent = isEmpty ? 0 : percentAt(liveIndex);
  const fillLabel = auto && autoLabel ? autoLabel : activeStep?.label;

  // The fill animates its width, so the label fit is judged against the *target* fill width
  // (track width x target percent) rather than the mid-transition DOM width.
  const trackRef = React.useRef<HTMLSpanElement>(null);
  const labelRef = React.useRef<HTMLSpanElement>(null);
  const [trackWidth, setTrackWidth] = React.useState(0);
  const [labelWidth, setLabelWidth] = React.useState(0);
  React.useEffect(() => {
    const track = trackRef.current;
    if (!track) return;
    const observer = new ResizeObserver(() => setTrackWidth(track.clientWidth));
    observer.observe(track);
    setTrackWidth(track.clientWidth);
    return () => observer.disconnect();
  }, []);
  React.useLayoutEffect(() => {
    setLabelWidth(labelRef.current?.scrollWidth ?? 0);
  }, [fillLabel]);
  const fillWidth = (trackWidth * fillPercent) / 100;
  const labelFits = !isEmpty && fillWidth >= labelWidth + LABEL_RESERVED;
  // A label that cannot fit inside the fill (the "Off"/default step, or a short low-effort fill)
  // sits on the empty track right after the knob instead of disappearing.
  const labelOutside = !labelFits;
  const outsideStart = isEmpty
    ? TRACK_CAP + KNOB_RADIUS + OUTSIDE_LABEL_GAP
    : fillWidth + KNOB_RADIUS + OUTSIDE_LABEL_GAP;
  const outsideEnd = outsideStart + labelWidth + TICK_CLEARANCE;

  // Radix centers the knob at `percent% + inBoundsOffset`, where the in-bounds offset slides
  // linearly from +radius to -radius across the track. Cancel that offset so the knob's center
  // lands exactly on the fill's end: being larger than the track, the circle then covers the fill's
  // square trailing corners. At the very top the fill is the track's own rounded cap, so the knob
  // centers on that cap instead of overhanging the end; when empty it centers on the left cap.
  const ratio = fillPercent / 100;
  const inBoundsOffset = KNOB_RADIUS * (1 - 2 * ratio);
  const knobCenterOffset = isEmpty ? TRACK_CAP : ratio >= 1 ? -TRACK_CAP : 0;
  const knobShift = knobCenterOffset - inBoundsOffset;

  // A soft "click" squash whenever the knob lands on a new step.
  const [knobScope, animateKnob] = useAnimate<HTMLSpanElement>();
  const firstIndexRef = React.useRef(true);
  React.useEffect(() => {
    if (firstIndexRef.current) {
      firstIndexRef.current = false;
      return;
    }
    if (reduceMotion || !knobScope.current) return;
    void animateKnob(
      knobScope.current,
      { scaleX: [1, 1.22, 1], scaleY: [1, 0.84, 1] },
      { duration: 0.32, ease: 'easeOut' },
    );
  }, [liveIndex, reduceMotion, animateKnob, knobScope]);

  // Replays a one-shot flash across the bar each time boost switches on.
  const [flashKey, setFlashKey] = React.useState<number | null>(null);
  const prevBoostRef = React.useRef(boost);
  React.useEffect(() => {
    if (boost && !prevBoostRef.current && !reduceMotion) setFlashKey(Date.now());
    if (!boost) setFlashKey(null);
    prevBoostRef.current = boost;
  }, [boost, reduceMotion]);

  const [pressed, setPressed] = React.useState(false);

  const t = lastIndex > 0 ? liveIndex / lastIndex : 1;
  const tone = toneAt(t);
  const gradient = `linear-gradient(100deg in oklch, ${oklch(tone.from)}, ${oklch(tone.to)})`;

  return (
    <div className={cn('w-full', className)}>
      <SliderPrimitive.Root
        data-slot="segmented-slider"
        data-boost={boost ? '' : undefined}
        data-auto={auto ? '' : undefined}
        min={domainMin}
        max={Math.max(lastIndex, 1)}
        step={1}
        value={[liveIndex]}
        disabled={locked}
        aria-label={ariaLabel}
        onValueChange={([index]) => setLiveIndex(clampIndex(index))}
        onValueCommit={([index]) => onValueChange(steps[clampIndex(index)]?.value ?? value)}
        onPointerDown={() => !locked && setPressed(true)}
        onPointerUp={() => setPressed(false)}
        onLostPointerCapture={() => setPressed(false)}
        className={cn(
          'relative flex w-full touch-none items-center select-none data-disabled:cursor-not-allowed',
          disabled && !auto && 'data-disabled:opacity-50',
          // Open hand over the bar, closed hand while dragging. The root holds pointer capture
          // during a drag, so the grabbing cursor stays even when the pointer leaves the bar.
          !locked && (pressed ? 'cursor-grabbing' : 'cursor-grab'),
          // Glide the knob's Radix-owned positioning wrapper (the only child without a data-slot)
          // between steps, in step with the fill's own width transition.
          !reduceMotion &&
            '[&>span:not([data-slot])]:transition-[left] [&>span:not([data-slot])]:duration-150 [&>span:not([data-slot])]:ease-standard',
        )}
      >
        <SliderPrimitive.Track
          ref={trackRef}
          data-slot="segmented-slider-track"
          className="relative h-6 w-full grow overflow-hidden rounded-full bg-state-hover shadow-inset-edge"
        >
          {stepCount > 1 &&
            Array.from({ length: lastIndex - liveIndex }, (_, i) => liveIndex + 1 + i).map(
              (stepIndex) => (
                <span
                  key={steps[stepIndex]?.value ?? stepIndex}
                  aria-hidden="true"
                  className={cn(
                    'pointer-events-none absolute inset-y-0 flex items-center transition-opacity duration-150 ease-standard',
                    // Fade ticks the outside label would run into, so text never sits on a mark.
                    labelOutside &&
                      (trackWidth * percentAt(stepIndex)) / 100 < outsideEnd &&
                      'opacity-0',
                  )}
                  style={{ left: `${percentAt(stepIndex)}%` }}
                >
                  <span className="h-2.5 w-px bg-foreground/25" />
                </span>
              ),
            )}
          <SliderPrimitive.Range
            data-slot="segmented-slider-range"
            className={cn(
              'absolute inset-y-0 left-0 h-full overflow-hidden shadow-inset-highlight',
              !reduceMotion && 'transition-[right] duration-150 ease-standard',
              auto && 'opacity-60',
            )}
            style={{ backgroundImage: isEmpty ? 'none' : gradient }}
          >
            {isPeak && !auto ? (
              <span
                aria-hidden="true"
                className="effort-peak pointer-events-none absolute inset-0"
              />
            ) : null}
            {boost && !isEmpty && !auto ? (
              <>
                <span
                  aria-hidden="true"
                  className="fast-streak pointer-events-none absolute inset-0"
                />
                {SPEED_LINES.map((line) => (
                  <span
                    key={line.top}
                    aria-hidden="true"
                    className="fast-speedline pointer-events-none absolute left-0"
                    style={{
                      top: line.top,
                      animationDuration: line.duration,
                      animationDelay: line.delay,
                    }}
                  />
                ))}
              </>
            ) : null}
          </SliderPrimitive.Range>
          {auto ? (
            <span
              aria-hidden="true"
              className="auto-breathe pointer-events-none absolute inset-0"
            />
          ) : null}
          {flashKey !== null ? (
            <span
              key={flashKey}
              aria-hidden="true"
              className="fast-flash pointer-events-none absolute inset-0"
              onAnimationEnd={() => setFlashKey(null)}
            />
          ) : null}
          {/* Invisible measuring copy — always the current label, never animated. */}
          <span
            ref={labelRef}
            aria-hidden="true"
            className="pointer-events-none invisible absolute top-0 left-0 text-[length:var(--ui-font-size)] font-medium whitespace-nowrap"
          >
            {fillLabel}
          </span>
          {/* One shared label overlay. Inside the fill it is clipped to the fill's width and drawn
              in white; when the label cannot fit (the empty "Off"/default step or a narrow low step)
              the same overlay moves onto the empty track just past the knob. Keeping a single
              AnimatedStepLabel instance across both placements lets every change slide alike. */}
          <div
            className={cn(
              'pointer-events-none absolute inset-y-0 h-full overflow-hidden',
              !reduceMotion && 'transition-[left,width] duration-150 ease-standard',
            )}
            style={
              labelOutside
                ? { left: outsideStart, width: `calc(100% - ${outsideStart}px)` }
                : { left: 0, width: `${fillPercent}%` }
            }
          >
            <AnimatedStepLabel
              stepKey={auto ? -1 : liveIndex}
              text={fillLabel}
              direction={direction}
              reduceMotion={reduceMotion}
              className={cn(
                labelOutside ? 'pl-0' : 'pl-3 text-white',
                labelOutside && (isEmpty || auto ? 'text-muted-foreground' : 'text-foreground'),
              )}
            />
          </div>
        </SliderPrimitive.Track>
        <SliderPrimitive.Thumb
          data-slot="segmented-slider-thumb"
          className={cn(
            'group/knob relative block size-6.5 shrink-0 rounded-full focus-ring disabled:pointer-events-none',
            // The app's base layer gives every `role="slider"` a pointer cursor; restate the grab
            // cursors on the knob itself so it matches the bar instead of showing a pointing hand.
            !locked && (pressed ? 'cursor-grabbing' : 'cursor-grab'),
          )}
          style={{
            translate: `${knobShift}px 0`,
            transition: reduceMotion
              ? undefined
              : 'translate var(--motion-base) var(--easing-standard)',
          }}
        >
          {boost && !auto ? (
            <span
              aria-hidden="true"
              className="fast-pulse pointer-events-none absolute inset-0 rounded-full shadow-glow-fast"
            />
          ) : null}
          {/* Radix recognizes the thumb by the pointer target; decorations must not intercept it. */}
          <span
            ref={knobScope}
            aria-hidden="true"
            className={cn(
              'pointer-events-none relative flex size-full items-center justify-center rounded-full transition-press',
              auto ? 'border-2 border-white/70 bg-transparent' : 'bg-white shadow-thumb',
              pressed && !auto && 'scale-110 shadow-thumb-active',
            )}
          >
            <AnimatePresence initial={false}>
              {boost && !auto ? (
                <motion.span
                  key="bolt"
                  className="flex text-fast"
                  initial={reduceMotion ? false : { scale: 0, rotate: -30, opacity: 0 }}
                  animate={{ scale: 1, rotate: 0, opacity: 1 }}
                  exit={reduceMotion ? undefined : { scale: 0, opacity: 0 }}
                  transition={reduceMotion ? { duration: 0 } : SPRING_SWAP}
                >
                  <HugeiconsIcon icon={ZapIcon} strokeWidth={2} className="size-3.5 fill-current" />
                </motion.span>
              ) : null}
            </AnimatePresence>
          </span>
        </SliderPrimitive.Thumb>
      </SliderPrimitive.Root>
    </div>
  );
}

export { SegmentedSlider };
