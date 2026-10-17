import { animate } from 'motion/react';
import { useImperativeHandle, useRef, type ReactNode, type Ref } from 'react';

export const ARCHIVE_BIN_WIDTH = 64;
export const ARCHIVE_BIN_HEIGHT = 58;
/** Center of the opening in bin-local coordinates. */
const MOUTH_X = ARCHIVE_BIN_WIDTH / 2;
const MOUTH_Y = 24;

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
  const position = useRef({ left: 0, top: 0 });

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
        await Promise.all([
          done(
            animate(
              lid.current!,
              open ? { rotateX: -156, rotateZ: -5 } : { rotateX: 0, rotateZ: 0 },
              open
                ? { type: 'spring', stiffness: 420, damping: 18, mass: 0.6 }
                : { duration: 0.14, ease: [0.55, 0, 1, 0.45] },
            ),
            320,
          ),
          done(
            animate(
              interior.current!,
              { opacity: open ? 1 : 0 },
              { duration: open ? 0.12 : 0.1, delay: 0.04 },
            ),
            320,
          ),
        ]);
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
  }, [reducedMotion]);

  const layerClass = 'pointer-events-none fixed origin-bottom opacity-0';
  const layerStyle = { width: ARCHIVE_BIN_WIDTH, height: ARCHIVE_BIN_HEIGHT };
  return (
    <>
      <div ref={back} className={layerClass} style={layerStyle}>
        {/* Grounding shadow stays behind every falling ghost. */}
        <div className="absolute inset-x-[14px] -bottom-px h-[4px] rounded-[50%] bg-black/12 blur-[2px] dark:bg-black/30" />
        <div className="absolute inset-x-[5px] top-[19px] bottom-[2px] rounded-[7px] bg-sidebar-accent shadow-[0_2px_5px_-2px_rgb(0_0_0/0.16)]" />
        <div
          ref={interior}
          className="absolute inset-x-[8px] top-[19px] h-[11px] rounded-t-[4px] rounded-b-[1px] bg-gradient-to-b from-sidebar-foreground/45 to-sidebar-foreground/25 opacity-0"
        />
        <div className="absolute inset-x-[2px] top-[17px] h-[9px] [perspective:110px]">
          {/* Opened, the lid leans back behind falling ghosts and shows its darker underside. */}
          <div ref={lid} className="absolute inset-0 origin-top [transform-style:preserve-3d]">
            <div className="absolute inset-0 rounded-[4px] border border-sidebar-foreground/25 bg-sidebar shadow-[0_1px_2px_rgb(0_0_0/0.14)] [backface-visibility:hidden]">
              <div className="absolute inset-0 rounded-[2px] bg-gradient-to-b from-white/35 to-transparent dark:from-white/10" />
            </div>
            <div className="absolute inset-0 rounded-[4px] border border-sidebar-foreground/25 bg-sidebar-accent [backface-visibility:hidden] [transform:rotateX(180deg)]">
              <div className="absolute inset-0 rounded-[2px] bg-gradient-to-t from-black/15 to-black/5 dark:from-black/35 dark:to-black/15" />
            </div>
          </div>
        </div>
      </div>
      {children}
      <div ref={front} className={layerClass} style={layerStyle}>
        {/* Front wall hides the lower half of anything falling into the bin. */}
        <div className="absolute inset-x-[5px] top-[27px] bottom-[2px] overflow-hidden rounded-t-[3px] rounded-b-[7px] border border-sidebar-foreground/20 bg-sidebar-accent">
          <div className="absolute inset-0 bg-gradient-to-b from-white/25 to-black/5 dark:from-white/10 dark:to-black/20" />
          <div className="absolute top-[8px] left-1/2 h-[5px] w-[22px] -translate-x-1/2 rounded-full bg-sidebar-foreground/25 shadow-[inset_0_1px_1px_rgb(0_0_0/0.25)]" />
        </div>
      </div>
    </>
  );
}
