'use client';

import * as React from 'react';
import * as SliderPrimitive from '@radix-ui/react-slider';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';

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
}

// Hue stays flat blue through the middle of the range and only escalates to a
// vivid pink/violet near the very top step — a still, per-step tone (no
// animation), so only the highest effort reads as dramatically more intense.
const TONE_STOPS: Array<{ at: number; h: number; s: number; l: number }> = [
  { at: 0, h: 217, s: 90, l: 58 },
  { at: 0.65, h: 217, s: 90, l: 58 },
  { at: 1, h: 322, s: 88, l: 62 },
];

/** Interpolates the base HSL tone for a relative position (0-1) along the escalation ramp. */
function toneAt(t: number) {
  const clamped = Math.min(1, Math.max(0, t));
  for (let i = 0; i < TONE_STOPS.length - 1; i++) {
    const a = TONE_STOPS[i]!;
    const b = TONE_STOPS[i + 1]!;
    if (clamped >= a.at && clamped <= b.at) {
      const local = (clamped - a.at) / (b.at - a.at || 1);
      return {
        h: a.h + (b.h - a.h) * local,
        s: a.s + (b.s - a.s) * local,
        l: a.l + (b.l - a.l) * local,
      };
    }
  }
  const last = TONE_STOPS[TONE_STOPS.length - 1]!;
  return { h: last.h, s: last.s, l: last.l };
}

function hsl(h: number, s: number, l: number) {
  return `hsl(${h.toFixed(1)} ${s.toFixed(1)}% ${Math.min(94, Math.max(6, l)).toFixed(1)}%)`;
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
 * step alone renders as true zero progress — every other step's fill/position is unaffected
 * either way (the classic domain reproduces the exact same relative percentages for them).
 */
function SegmentedSlider({
  steps,
  value,
  onValueChange,
  disabled,
  className,
  emptyValue,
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

  const fillRef = React.useRef<HTMLSpanElement>(null);
  const labelRef = React.useRef<HTMLSpanElement>(null);
  const [labelFits, setLabelFits] = React.useState(false);

  // The observer only needs to exist once per mounted fill node; only the measurement
  // itself needs to re-run per step, so it's a separate, lighter-weight effect.
  const measureLabelFit = React.useCallback(() => {
    const fill = fillRef.current;
    const label = labelRef.current;
    if (fill && label) setLabelFits(label.scrollWidth + 20 <= fill.clientWidth);
  }, []);
  React.useEffect(() => {
    const fill = fillRef.current;
    if (!fill) return;
    const observer = new ResizeObserver(measureLabelFit);
    observer.observe(fill);
    return () => observer.disconnect();
  }, [measureLabelFit]);
  React.useEffect(() => measureLabelFit(), [liveIndex, measureLabelFit]);

  const activeStep = steps[liveIndex];
  const isEmpty = hasEmptyFirstStep && liveIndex === 0;
  const t = lastIndex > 0 ? liveIndex / lastIndex : 1;
  const tone = toneAt(t);
  const hueSpread = 24 * t;
  const gradient = `linear-gradient(100deg, ${hsl(tone.h - hueSpread, tone.s, tone.l - 4)}, ${hsl(tone.h + hueSpread, tone.s, tone.l + 6)})`;

  const clampIndex = (index: number | undefined) => Math.min(lastIndex, Math.max(0, index ?? 0));
  // The same ratio Radix computes internally to place the Range/Thumb — ticks call this
  // directly instead of re-deriving it, so both stay in lockstep if the domain ever changes.
  const percentAt = (index: number) =>
    ((index - domainMin) / (Math.max(lastIndex, 1) - domainMin)) * 100;

  return (
    <div className={cn('w-full', className)}>
      <SliderPrimitive.Root
        data-slot="segmented-slider"
        min={domainMin}
        max={Math.max(lastIndex, 1)}
        step={1}
        value={[liveIndex]}
        disabled={disabled || stepCount < 2}
        aria-label={ariaLabel}
        onValueChange={([index]) => setLiveIndex(clampIndex(index))}
        onValueCommit={([index]) => onValueChange(steps[clampIndex(index)]?.value ?? value)}
        className="relative flex w-full touch-none items-center select-none data-disabled:cursor-not-allowed data-disabled:opacity-50"
      >
        <SliderPrimitive.Track
          data-slot="segmented-slider-track"
          className="relative h-7 w-full grow overflow-hidden rounded-full bg-state-hover shadow-[inset_0_0_0_1px_var(--edge)]"
        >
          {stepCount > 1 &&
            Array.from({ length: lastIndex - liveIndex }, (_, i) => liveIndex + 1 + i).map(
              (stepIndex) => (
                <span
                  key={steps[stepIndex]?.value ?? stepIndex}
                  aria-hidden="true"
                  className="pointer-events-none absolute inset-y-0 flex items-center"
                  style={{ left: `${percentAt(stepIndex)}%` }}
                >
                  <span className="h-3 w-px bg-foreground/25" />
                </span>
              ),
            )}
          <SliderPrimitive.Range
            ref={fillRef}
            data-slot="segmented-slider-range"
            className="absolute inset-y-0 left-0 h-full overflow-hidden"
            style={{ backgroundImage: isEmpty ? 'none' : gradient }}
          >
            {/* Invisible measuring copy — always the current label, never animated — so
                `labelFits` reflects the real text width regardless of the animated layer below. */}
            <span
              ref={labelRef}
              aria-hidden="true"
              className="invisible absolute top-0 left-3.5 whitespace-nowrap text-[length:var(--ui-font-size)] font-medium"
            >
              {activeStep?.label}
            </span>
          </SliderPrimitive.Range>
          {/* One shared label overlay, clipped to the current step's fill width (the same percent
              Radix gives the Range above; 100% for the empty "Off" step, which has no fill of its
              own). Keeping a single AnimatedStepLabel instance across the isEmpty boundary — instead
              of two separately mounted copies — lets the Off <-> Low transition slide/fade like any
              other step change, rather than hard-swapping components. */}
          <div
            className="pointer-events-none absolute inset-y-0 left-0 h-full overflow-hidden"
            style={{ width: `${isEmpty ? 100 : percentAt(liveIndex)}%` }}
          >
            {isEmpty || labelFits ? (
              <AnimatedStepLabel
                stepKey={liveIndex}
                text={activeStep?.label}
                direction={direction}
                reduceMotion={reduceMotion}
                className={cn('pl-3.5', isEmpty ? 'text-foreground' : 'text-white')}
              />
            ) : null}
          </div>
        </SliderPrimitive.Track>
        <SliderPrimitive.Thumb
          data-slot="segmented-slider-thumb"
          className={cn(
            'block h-4 w-[3px] shrink-0 rounded-full bg-white shadow-[0_0_2px_rgba(0,0,0,0.35)] transition-transform focus-visible:scale-125 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50',
            // At index 0 with the classic domain, Radix centers the thumb exactly on the track's
            // left edge (0%) — half its width would poke out past the boundary on its own, and the
            // usual left-shift (used everywhere else to nestle the thumb inside the colored fill)
            // would push it out further still. Nudge right instead, just enough to sit fully inside.
            isEmpty ? 'translate-x-1' : '-translate-x-2',
          )}
        />
      </SliderPrimitive.Root>
    </div>
  );
}

export { SegmentedSlider };
