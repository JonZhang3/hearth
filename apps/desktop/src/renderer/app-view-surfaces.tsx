import { useCallback, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { AnimatePresence, motion, useIsPresent, useReducedMotion } from 'motion/react';
import { EASE_OUT, MOTION_MS } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

function SettingsSurface({
  visible,
  duration,
  children,
}: {
  visible: boolean;
  duration: number;
  children: ReactNode;
}) {
  const present = useIsPresent();
  const interactive = visible && present;
  return (
    <motion.div
      className={cn(
        'z-50 col-start-1 row-start-1 h-svh min-h-0 bg-canvas',
        !interactive && 'pointer-events-none',
      )}
      initial={{ opacity: 0 }}
      animate={{ opacity: visible ? 1 : 0 }}
      exit={{ opacity: 0 }}
      transition={{ duration, ease: EASE_OUT }}
      aria-hidden={!interactive}
      inert={!interactive}
      data-app-surface="settings"
    >
      {children}
    </motion.div>
  );
}

/** Crossfades complete surfaces after Settings commits, preserving Workbench DOM and geometry. */
export function AppViewSurfaces({
  settingsOpen,
  workbench,
  settings,
  className,
}: {
  settingsOpen: boolean;
  workbench: ReactNode;
  settings: (onReady: () => void) => ReactNode;
  className?: string;
}) {
  const [settingsReady, setSettingsReady] = useState(false);
  const onReady = useCallback(() => setSettingsReady(true), []);
  const openRef = useRef(settingsOpen);
  useLayoutEffect(() => {
    openRef.current = settingsOpen;
  }, [settingsOpen]);
  const onExitComplete = useCallback(() => {
    // A reversal reuses the mounted Settings page, which will not signal readiness again.
    if (!openRef.current) setSettingsReady(false);
  }, []);
  const reduceMotion = useReducedMotion();
  const duration = reduceMotion ? 0 : MOTION_MS.base / 1000;
  const showSettings = settingsOpen && settingsReady;
  return (
    <div className={cn('grid h-svh min-h-0 overflow-hidden bg-canvas', className)}>
      {/* Opacity hides descendants with explicit visibility without changing retained layout. */}
      <motion.div
        className={cn(
          'col-start-1 row-start-1 h-svh min-h-0',
          showSettings && 'pointer-events-none',
        )}
        initial={false}
        animate={{ opacity: showSettings ? 0 : 1 }}
        transition={{ duration, ease: EASE_OUT }}
        aria-hidden={showSettings}
        inert={showSettings}
        data-app-surface="workbench"
      >
        {workbench}
      </motion.div>
      <AnimatePresence onExitComplete={onExitComplete}>
        {settingsOpen ? (
          <SettingsSurface key="settings" visible={showSettings} duration={duration}>
            {settings(onReady)}
          </SettingsSurface>
        ) : null}
      </AnimatePresence>
    </div>
  );
}
