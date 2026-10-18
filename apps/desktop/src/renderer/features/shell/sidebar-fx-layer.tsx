import { animate, useReducedMotion } from 'motion/react';
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { ARCHIVE_BIN_HEIGHT, ArchiveBinLayers, type ArchiveBinHandle } from './sidebar-archive-bin';
import {
  DISSOLVE_BOUNDS,
  DISSOLVE_DURATION,
  createDissolveParticles,
  dissolveFront,
  paintDissolveFrame,
  resolveCssColor,
} from './sidebar-dissolve';
import {
  SIDEBAR_AGENT_META_ATTRIBUTE,
  collapseSidebarFxSlot,
  finishSidebarFxGhost,
  registerSidebarFxRoot,
  useSidebarFx,
  visibleSidebarElement,
  type SidebarFxGhost,
} from './sidebar-fx';

interface BinController {
  /** Shows the bin and opens its lid; resolves once ghosts may enter. */
  acquire(): Promise<void>;
  /** Closes and hides the bin after the last ghost has entered or returned. */
  release(entered: boolean): void;
  mouth(): { x: number; y: number };
}

/** Seconds from the capsule leaving its row to coming to rest inside the bin. */
const THROW_DURATION = 0.72;

const wait = (milliseconds: number) =>
  new Promise<void>((resolve) => setTimeout(resolve, milliseconds));

/** Places the bin over the Sidebar's lower-left corner, just above its footer. */
function binPlacement(): { left: number; top: number } {
  const sidebar = visibleSidebarElement();
  const rect = sidebar?.getBoundingClientRect();
  const footer = sidebar?.querySelector<HTMLElement>('[data-slot="sidebar-footer"]');
  const bottom = footer?.getBoundingClientRect().top ?? rect?.bottom ?? window.innerHeight;
  return { left: (rect?.left ?? 0) + 14, top: bottom - 8 - ARCHIVE_BIN_HEIGHT };
}

/** Applies the row's original geometry and inherited typography to a fixed ghost container. */
function ghostStyle(ghost: SidebarFxGhost): CSSProperties {
  return {
    position: 'fixed',
    left: ghost.rect.left,
    top: ghost.rect.top,
    width: ghost.rect.width,
    height: ghost.rect.height,
    color: ghost.typography.color,
    font: ghost.typography.font,
    lineHeight: ghost.typography.lineHeight,
  };
}

/** Mounts the static row copy into the returned container. */
function useGhostNode(ghost: SidebarFxGhost) {
  const container = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    container.current?.append(ghost.node);
  }, [ghost.node]);
  return container;
}

/** CSS-pixel rectangle of the particle field around a removed row. */
function dissolveField(ghost: SidebarFxGhost) {
  return {
    left: ghost.rect.left - DISSOLVE_BOUNDS.left,
    top: ghost.rect.top - DISSOLVE_BOUNDS.top,
    width: ghost.rect.width + DISSOLVE_BOUNDS.left + DISSOLVE_BOUNDS.right,
    height: ghost.rect.height + DISSOLVE_BOUNDS.top + DISSOLVE_BOUNDS.bottom,
  };
}

/** Shrinks a row into a capsule and throws it into the bin, returning it if the action fails. */
function ArchiveGhost({
  ghost,
  bin,
  reducedMotion,
  onFinish,
}: {
  ghost: SidebarFxGhost;
  bin: BinController;
  reducedMotion: boolean;
  onFinish(ghost: SidebarFxGhost, restore: boolean): void;
}) {
  const container = useGhostNode(ghost);
  // StrictMode replays effects; each ghost's sequence must start exactly once.
  const started = useRef(false);
  useEffect(() => {
    const element = container.current;
    if (!element || started.current) return;
    started.current = true;
    void (async () => {
      if (reducedMotion) {
        const opened = bin.acquire();
        await animate(element, { opacity: 0 }, { duration: 0.15 });
        await opened;
        const succeeded = await ghost.outcome;
        if (!succeeded) await animate(element, { opacity: 1 }, { duration: 0.15 });
        bin.release(succeeded);
        onFinish(ghost, !succeeded);
        return;
      }
      void bin.acquire();
      const capsuleWidth = Math.min(ghost.rect.width, 150);
      for (const meta of element.querySelectorAll<HTMLElement>(`[${SIDEBAR_AGENT_META_ATTRIBUTE}]`))
        meta.style.display = 'none';
      await animate(
        element,
        {
          width: capsuleWidth,
          borderRadius: 999,
          // Matches the bin; unlike --sidebar-accent it stays above the Sidebar surface in dark.
          backgroundColor: 'var(--secondary)',
          boxShadow: '0 6px 18px -6px rgb(0 0 0 / 0.35)',
        },
        { duration: 0.14, ease: [0.22, 1, 0.36, 1] },
      );
      const mouth = bin.mouth();
      const dx = mouth.x - (ghost.rect.left + capsuleWidth / 2);
      const dy = mouth.y - 16 - (ghost.rect.top + ghost.rect.height / 2);
      // One continuous throw: x settles over the mouth while y keeps accelerating through the
      // rim, so the capsule never stops above the bin. The stop happens behind the front wall.
      const peak = Math.min(0, dy) - 30;
      const bottom = dy + 34;
      await animate(
        element,
        {
          x: [0, dx, dx],
          y: [0, peak, bottom],
          scale: [1, 0.6, 0.26],
          rotate: [0, -6, -10],
        },
        {
          // Value-specific transitions replace rather than inherit the shared duration.
          x: { duration: THROW_DURATION, times: [0, 0.78, 1], ease: ['easeInOut', 'linear'] },
          y: {
            duration: THROW_DURATION,
            times: [0, 0.38, 1],
            ease: ['easeOut', [0.5, 0, 0.9, 0.6]],
          },
          scale: { duration: THROW_DURATION, times: [0, 0.38, 1], ease: ['easeOut', 'easeIn'] },
          rotate: { duration: THROW_DURATION, times: [0, 0.38, 1], ease: 'easeInOut' },
        },
      );
      element.style.opacity = '0';
      bin.release(true);
      // Archive optimistically; a late failure reopens the bin and returns the row.
      if (await ghost.outcome) {
        onFinish(ghost, false);
        return;
      }
      await bin.acquire();
      element.style.opacity = '1';
      await animate(
        element,
        { y: [bottom, dy - 22], scale: [0.26, 0.4], rotate: [-10, 0] },
        { duration: 0.22, ease: [0.22, 1, 0.36, 1] },
      );
      bin.release(false);
      await animate(
        element,
        { x: 0, y: 0, scale: 1, rotate: 0, opacity: 1 },
        { duration: 0.36, ease: [0.22, 1, 0.36, 1] },
      );
      await animate(
        element,
        {
          width: ghost.rect.width,
          borderRadius: 0,
          backgroundColor: 'rgba(0, 0, 0, 0)',
          boxShadow: '0 0 0 0 rgb(0 0 0 / 0)',
        },
        { duration: 0.14 },
      );
      onFinish(ghost, true);
    })();
  }, []);
  return <div ref={container} style={ghostStyle(ghost)} className="overflow-hidden" />;
}

/** Turns a removed row into drifting ash, reversing back into the row if removal fails. */
function DissolveGhost({
  ghost,
  reducedMotion,
  onFinish,
}: {
  ghost: SidebarFxGhost;
  reducedMotion: boolean;
  onFinish(ghost: SidebarFxGhost, restore: boolean): void;
}) {
  const container = useGhostNode(ghost);
  const started = useRef(false);
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const element = container.current;
    const field = canvas.current;
    if (!element || !field || started.current) return;
    started.current = true;
    void (async () => {
      const raster = reducedMotion
        ? undefined
        : await Promise.race([ghost.raster, wait(160).then(() => undefined)]);
      if (!raster) {
        await animate(element, { opacity: 0, filter: 'blur(2px)' }, { duration: 0.15 });
        const succeeded = await ghost.outcome;
        if (!succeeded)
          await animate(element, { opacity: 1, filter: 'blur(0px)' }, { duration: 0.15 });
        onFinish(ghost, !succeeded);
        return;
      }
      const scale = window.devicePixelRatio || 1;
      const fieldRect = dissolveField(ghost);
      const width = Math.round(fieldRect.width * scale);
      const height = Math.round(fieldRect.height * scale);
      field.width = width;
      field.height = height;
      const context = field.getContext('2d')!;
      const source = raster
        .getContext('2d', { willReadFrequently: true })!
        .getImageData(0, 0, raster.width, raster.height);
      const ashColor = getComputedStyle(document.documentElement)
        .getPropertyValue('--muted-foreground')
        .trim();
      const ash = resolveCssColor(ashColor || 'gray');
      const originX = DISSOLVE_BOUNDS.left * scale;
      const originY = DISSOLVE_BOUNDS.top * scale;
      const particles = createDissolveParticles(source, {
        step: 2 * scale,
        offsetX: originX,
        offsetY: originY,
        scale,
        ash,
        seed: ghost.id * 7919,
      });
      const frame = context.createImageData(width, height);
      const pixels = new Uint32Array(frame.data.buffer);
      let collapsed = false;
      // Particles carry the launched part; the untouched remainder stays a crisp snapshot.
      const draw = (t: number) => {
        const front = Math.floor(dissolveFront(t, raster.width));
        paintDissolveFrame(particles, t, frame, pixels, originX + front);
        context.putImageData(frame, 0, 0);
        if (front < raster.width)
          context.drawImage(
            raster,
            front,
            0,
            raster.width - front,
            raster.height,
            originX + front,
            originY,
            raster.width - front,
            raster.height,
          );
        if (!collapsed && t >= 0.5) {
          collapsed = true;
          void ghost.outcome.then((succeeded) => succeeded && collapseSidebarFxSlot(ghost.key));
        }
      };
      draw(0);
      element.style.visibility = 'hidden';
      let failed = false;
      void ghost.outcome.then((succeeded) => {
        failed = !succeeded;
      });
      // Plays forward, or backwards into the row as soon as the removal is known to have failed.
      let t = 0;
      const play = () =>
        new Promise<void>((resolve) => {
          let last = performance.now();
          const tick = (now: number) => {
            const delta = (now - last) / DISSOLVE_DURATION;
            last = now;
            t = failed ? t - delta * 1.6 : Math.min(1, t + delta);
            draw(Math.max(0, t));
            if (failed ? t <= 0 : t >= 1) return resolve();
            requestAnimationFrame(tick);
          };
          requestAnimationFrame(tick);
        });
      await play();
      if (!failed) {
        // The outcome handler above has already updated `failed` when this resumes.
        await ghost.outcome;
        if (failed) await play();
      }
      if (failed) element.style.visibility = 'visible';
      context.clearRect(0, 0, width, height);
      onFinish(ghost, failed);
    })();
  }, []);
  return (
    <>
      <canvas ref={canvas} style={{ position: 'fixed', ...dissolveField(ghost) }} />
      <div ref={container} style={ghostStyle(ghost)} />
    </>
  );
}

/** Hosts Sidebar departure effects above the shell without intercepting pointer input. */
export function SidebarFxLayer() {
  const { t } = useTranslation();
  const reducedMotion = useReducedMotion() ?? false;
  const ghosts = useSidebarFx((state) => state.ghosts);
  const binPulses = useSidebarFx((state) => state.binPulses);
  const [announcement, setAnnouncement] = useState('');
  const binHandle = useRef<ArchiveBinHandle>(null);
  const users = useRef(0);
  const shown = useRef(false);
  const hideTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  // Rendered inside the Sidebar, the anchor tells effects which Sidebar owns them.
  const anchor = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    registerSidebarFxRoot(anchor.current?.closest<HTMLElement>('[data-sidebar="sidebar"]') ?? null);
    return () => {
      clearTimeout(hideTimer.current);
      registerSidebarFxRoot(null);
    };
  }, []);

  const bin = useMemo<BinController>(
    () => ({
      acquire() {
        users.current++;
        clearTimeout(hideTimer.current);
        const handle = binHandle.current;
        if (!handle) return Promise.resolve();
        if (!shown.current) {
          shown.current = true;
          const { left, top } = binPlacement();
          handle.place(left, top);
          void handle.appear();
          return wait(reducedMotion ? 0 : 160).then(() => handle.setLid(true));
        }
        return handle.setLid(true);
      },
      release(entered) {
        users.current = Math.max(0, users.current - 1);
        const handle = binHandle.current;
        if (users.current > 0 || !handle) return;
        void (async () => {
          await handle.setLid(false);
          if (users.current > 0) return;
          if (entered) await handle.squish();
          if (users.current > 0) return;
          hideTimer.current = setTimeout(() => {
            if (users.current > 0) return;
            shown.current = false;
            void handle.disappear();
          }, 240);
        })();
      },
      mouth: () => binHandle.current?.mouth() ?? { x: 0, y: 0 },
    }),
    [reducedMotion],
  );

  // Keyboard archives of off-screen rows still acknowledge where the Chat went.
  const handledPulses = useRef(binPulses);
  useEffect(() => {
    if (binPulses <= handledPulses.current) return;
    handledPulses.current = binPulses;
    void bin
      .acquire()
      .then(() => wait(reducedMotion ? 300 : 260))
      .then(() => bin.release(true));
  }, [binPulses, bin, reducedMotion]);

  const finish = (ghost: SidebarFxGhost, restore: boolean) => {
    if (!restore)
      setAnnouncement(
        t(
          ghost.kind === 'archive'
            ? 'navigation.archivedAnnouncement'
            : 'navigation.removedAnnouncement',
          { title: ghost.title },
        ),
      );
    finishSidebarFxGhost(ghost, restore);
  };

  return (
    <>
      <span ref={anchor} hidden />
      {createPortal(
        <>
          <div aria-hidden className="pointer-events-none fixed inset-0 z-40 overflow-hidden" inert>
            <ArchiveBinLayers handleRef={binHandle} reducedMotion={reducedMotion}>
              {ghosts
                .filter((ghost) => ghost.kind === 'archive')
                .map((ghost) => (
                  <ArchiveGhost
                    key={ghost.id}
                    ghost={ghost}
                    bin={bin}
                    reducedMotion={reducedMotion}
                    onFinish={finish}
                  />
                ))}
            </ArchiveBinLayers>
            {ghosts
              .filter((ghost) => ghost.kind === 'remove')
              .map((ghost) => (
                <DissolveGhost
                  key={ghost.id}
                  ghost={ghost}
                  reducedMotion={reducedMotion}
                  onFinish={finish}
                />
              ))}
          </div>
          <div role="status" aria-live="polite" className="sr-only">
            {announcement}
          </div>
        </>,
        document.body,
      )}
    </>
  );
}
