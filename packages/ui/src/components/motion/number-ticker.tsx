'use client';

// Adapted from beUI Number Ticker: https://beui.dev/components/motion/number
import { animate, motion, useInView, useReducedMotion } from 'motion/react';
import { useEffect, useMemo, useRef, useState } from 'react';

import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

export interface NumberTickerProps {
  value: number;
  /** Digits to pad to on the left. */
  pad?: number;
  /** Per-digit roll duration in seconds. */
  duration?: number;
  /** Delay between digits during the initial reveal. */
  stagger?: number;
  /** Defers the initial reveal until the ticker enters the viewport. */
  startOnView?: boolean;
  prefix?: string;
  suffix?: string;
  /** Adds a small blur during digit rolls. */
  blur?: boolean;
  className?: string;
  digitClassName?: string;
  locale?: boolean;
  format?: (value: number) => string;
}

const DIGIT_HEIGHT_EM = 1.1;
const DIGITS = Array.from({ length: 10 }, (_, number) => number);

/** Renders accessible slot-machine digits that animate whenever the value changes. */
export function NumberTicker({
  value,
  pad,
  duration = 0.9,
  stagger = 0.04,
  startOnView = true,
  prefix,
  suffix,
  blur = false,
  className,
  digitClassName,
  locale,
  format,
}: NumberTickerProps) {
  const containerRef = useRef<HTMLSpanElement>(null);
  const inView = useInView(containerRef, { once: true, amount: 0.6 });
  const [armed, setArmed] = useState(!startOnView);

  useEffect(() => {
    if (startOnView && inView) setArmed(true);
  }, [inView, startOnView]);

  const text = useMemo(() => {
    const rounded = Math.round(value);
    const formatted = format
      ? format(rounded)
      : locale
        ? rounded.toLocaleString()
        : rounded.toString();
    return pad ? formatted.padStart(pad, '0') : formatted;
  }, [format, locale, pad, value]);
  const glyphs = useMemo(() => {
    const characters = text.split('');
    // Place-value keys preserve each rolling digit when the formatted value changes length.
    return characters.map((character, index) => ({
      character,
      id: `g-${characters.length - 1 - index}`,
    }));
  }, [text]);
  const readableText = `${prefix ?? ''}${text}${suffix ?? ''}`;
  const [entered, setEntered] = useState(false);

  useEffect(() => {
    if (!armed || entered) return;
    const timer = window.setTimeout(
      () => setEntered(true),
      (duration + glyphs.length * stagger) * 1_000,
    );
    return () => window.clearTimeout(timer);
  }, [armed, duration, entered, glyphs.length, stagger]);

  return (
    <span ref={containerRef} className={cn('inline-flex items-center tabular-nums', className)}>
      <span className="sr-only">{readableText}</span>
      <span aria-hidden="true" className="inline-flex items-center">
        {prefix ? <span>{prefix}</span> : null}
        {glyphs.map(({ character, id }, index) => {
          if (!/\d/.test(character))
            return (
              <span key={id} className="inline-block">
                {character}
              </span>
            );
          return (
            <Digit
              key={id}
              digit={armed ? Number(character) : 0}
              delay={entered ? 0 : index * stagger}
              duration={duration}
              blur={blur}
              className={digitClassName}
            />
          );
        })}
        {suffix ? <span>{suffix}</span> : null}
      </span>
    </span>
  );
}

/** Animates one decimal place while respecting reduced-motion preferences. */
function Digit({
  digit,
  delay,
  duration,
  blur,
  className,
}: {
  digit: number;
  delay: number;
  duration: number;
  blur: boolean;
  className?: string;
}) {
  const reduceMotion = useReducedMotion();
  const columnRef = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    if (reduceMotion || !blur || !columnRef.current || !Number.isFinite(digit)) return;
    const node = columnRef.current;
    const controls = animate(
      node,
      { filter: ['blur(10px)', 'blur(0px)'] },
      { duration: Math.min(duration * 0.75, 0.32), delay, ease: EASE_OUT },
    );
    return () => {
      controls.stop();
      node.style.filter = 'blur(0px)';
    };
  }, [blur, delay, digit, duration, reduceMotion]);

  return (
    <span
      className={cn('relative inline-block overflow-hidden', className)}
      style={{ height: `${DIGIT_HEIGHT_EM}em`, width: '1ch' }}
    >
      <motion.span
        ref={columnRef}
        initial={{ y: 0 }}
        animate={{ y: `-${digit * DIGIT_HEIGHT_EM}em` }}
        transition={reduceMotion ? { duration: 0 } : { duration, delay, ease: EASE_OUT }}
        className="absolute inset-x-0 top-0 flex flex-col items-center will-change-[transform,filter]"
      >
        {DIGITS.map((number) => (
          <span key={number} className="flex h-[1.1em] items-center justify-center leading-none">
            {number}
          </span>
        ))}
      </motion.span>
    </span>
  );
}
