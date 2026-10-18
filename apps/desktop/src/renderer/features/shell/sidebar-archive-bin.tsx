import { animate, motionValue } from 'motion/react';
import { useEffect, useImperativeHandle, useMemo, useRef, type ReactNode, type Ref } from 'react';

const ARCHIVE_BIN_WIDTH = 64;
export const ARCHIVE_BIN_HEIGHT = 58;
/** Entry point in bin-local coordinates, nudged toward the side the raised lid leaves open. */
const MOUTH_X = ARCHIVE_BIN_WIDTH / 2 + 4;
const MOUTH_Y = 26;
/** Fully open lid angle around its left hinge. */
const LID_OPEN_ANGLE = (68 * Math.PI) / 180;
/** Foreshortening of vertical lift in the slightly top-down view. */
const LID_LIFT = 0.85;

export interface ArchiveBinHandle {
  place(left: number, top: number): void;
  appear(): Promise<void>;
  disappear(): Promise<void>;
  setLid(open: boolean): Promise<void>;
  squish(): Promise<void>;
  /** Viewport point where ghosts should enter the bin. */
  mouth(): { x: number; y: number };
}

const spring = { type: 'spring', stiffness: 520, damping: 30, mass: 0.8 } as const;

/**
 * Draws the floating archive bin as two stacked layers so ghosts can pass between its back
 * interior and front wall, which makes them read as falling into the box.
 */
export function ArchiveBinLayers({
  handleRef,
  reducedMotion,
  children,
}: {
  handleRef: Ref<ArchiveBinHandle>;
  reducedMotion: boolean;
  children: ReactNode;
}) {
  const back = useRef<HTMLDivElement>(null);
  const front = useRef<HTMLDivElement>(null);
  const lid = useRef<HTMLDivElement>(null);
  const interior = useRef<HTMLDivElement>(null);
  const lidUnderside = useRef<HTMLDivElement>(null);
  const position = useRef({ left: 0, top: 0 });
  /** 0 is closed and 1 is open; the spring may briefly overshoot. */
  const lidProgress = useMemo(() => motionValue(0), []);

  // Projects a rotation about the left hinge: the lid narrows while its right edge rises.
  useEffect(
    () =>
      lidProgress.on('change', (progress) => {
        const angle = progress * LID_OPEN_ANGLE;
        const opened = Math.max(0, Math.min(1, progress));
        lid.current!.style.transform = `matrix(${Math.cos(angle)}, ${-Math.sin(angle) * LID_LIFT}, 0, 1, 0, 0)`;
        lidUnderside.current!.style.opacity = String(opened);
        interior.current!.style.opacity = String(Math.min(1, opened * 1.6));
      }),
    [lidProgress],
  );

  useImperativeHandle(handleRef, () => {
    const layers = () => [back.current!, front.current!];
    // Interrupted motion animations never settle, so every step is bounded for the controller.
    const done = (animation: { finished: Promise<unknown> }, limit = 450) =>
      Promise.race([
        animation.finished.then(() => undefined),
        new Promise<void>((resolve) => setTimeout(resolve, limit)),
      ]);
    return {
      place(left, top) {
        position.current = { left, top };
        for (const layer of layers()) {
          layer.style.left = `${left}px`;
          layer.style.top = `${top}px`;
        }
      },
      appear: () =>
        done(
          reducedMotion
            ? animate(layers(), { opacity: [0, 1] }, { duration: 0.15 })
            : animate(
                layers(),
                { opacity: [0, 1], y: [16, 0], scale: [0.8, 1] },
                { ...spring, opacity: { duration: 0.16, ease: 'easeOut' } },
              ),
        ),
      disappear: () =>
        done(
          reducedMotion
            ? animate(layers(), { opacity: 0 }, { duration: 0.15 })
            : animate(
                layers(),
                { opacity: 0, y: 12, scale: 0.9 },
                { duration: 0.2, ease: [0.4, 0, 1, 1] },
              ),
        ),
      setLid: async (open) => {
        if (reducedMotion) return;
        await done(
          animate(
            lidProgress,
            open ? 1 : 0,
            open
              ? { type: 'spring', stiffness: 380, damping: 20, mass: 0.6 }
              : { duration: 0.16, ease: [0.55, 0, 1, 0.45] },
          ),
          320,
        );
      },
      squish: async () => {
        if (reducedMotion) return;
        await done(
          animate(
            layers(),
            { scaleY: [1, 0.88, 1.04, 1], scaleX: [1, 1.06, 0.98, 1] },
            {
              duration: 0.26,
              times: [0, 0.35, 0.7, 1],
              ease: 'easeOut',
            },
          ),
        );
      },
      mouth: () => ({ x: position.current.left + MOUTH_X, y: position.current.top + MOUTH_Y }),
    };
  }, [reducedMotion, lidProgress]);

  const layerClass = 'pointer-events-none fixed origin-bottom opacity-0';
  const layerStyle = { width: ARCHIVE_BIN_WIDTH, height: ARCHIVE_BIN_HEIGHT };
  return (
    <>
      <div ref={back} className={layerClass} style={layerStyle}>
        {/* Grounding shadow stays behind every falling ghost. */}
        <div className="absolute inset-x-[14px] -bottom-px h-[4px] rounded-[50%] bg-black/12 blur-[2px] dark:bg-black/30" />
        {/* Back wall and the opening seen slightly from above. */}
        <div className="absolute inset-x-[6px] top-[20px] bottom-[2px] rounded-[7px] bg-secondary shadow-[0_2px_5px_-2px_rgb(0_0_0/0.16)]" />
        <div
          ref={interior}
          className="absolute inset-x-[8px] top-[22px] h-[10px] rounded-[3px] bg-gradient-to-b from-black/45 to-black/20 opacity-0 dark:from-black/70 dark:to-black/40"
        />
        {/* The lid is the top face of the box; it flips open on its left edge like a flap. */}
        <div
          ref={lid}
          className="absolute inset-x-[6px] top-[20px] h-[12px] origin-left overflow-hidden rounded-[4px] border border-sidebar-foreground/20 bg-secondary dark:border-white/12"
        >
          <div className="absolute inset-0 bg-gradient-to-b from-white/45 to-white/10 dark:from-white/15 dark:to-white/5" />
          <div
            ref={lidUnderside}
            className="absolute inset-0 bg-gradient-to-r from-black/30 to-black/10 opacity-0 dark:from-black/25 dark:to-black/5"
          />
        </div>
      </div>
      {children}
      <div ref={front} className={layerClass} style={layerStyle}>
        {/* Front wall hides the lower half of anything falling into the bin. */}
        <div className="absolute inset-x-[6px] top-[31px] bottom-[2px] overflow-hidden rounded-t-[2px] rounded-b-[7px] border border-sidebar-foreground/20 bg-secondary dark:border-white/12">
          <div className="absolute inset-0 bg-gradient-to-b from-white/25 to-black/5 dark:from-white/10 dark:to-transparent" />
          <div className="absolute top-[7px] left-1/2 h-[5px] w-[22px] -translate-x-1/2 rounded-full bg-sidebar-foreground/25 shadow-[inset_0_1px_1px_rgb(0_0_0/0.25)] dark:bg-black/35 dark:shadow-[inset_0_1px_1px_rgb(0_0_0/0.4),0_1px_0_rgb(255_255_255/0.06)]" />
        </div>
      </div>
    </>
  );
}
