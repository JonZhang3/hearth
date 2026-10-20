import { useCallback, useEffect, useRef, useState, type PointerEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon, type IconSvgElement } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowLeft01Icon,
  Camera01Icon,
  CheckmarkCircle02Icon,
  Home01Icon,
  Layers01Icon,
  LockIcon,
  MoreHorizontalIcon,
  PowerIcon,
  RulerIcon,
  SearchFocusIcon,
  SmartPhone01Icon,
  TouchInteraction01Icon,
  Unlink02Icon,
  VolumeHighIcon,
  VolumeLowIcon,
  ZoomInIcon,
  ZoomOutIcon,
} from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import {
  Empty,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  EmptyDescription,
} from '@hearth/ui/components/empty';
import { toast } from '@hearth/ui/components/sonner';
import { userErrorMessage } from '../../user-error-message';
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from '@hearth/ui/components/alert-dialog';
import {
  Command,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} from '@hearth/ui/components/command';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { Tooltip, TooltipTrigger, TooltipContent } from '@hearth/ui/components/tooltip';
import { Popover, PopoverTrigger, PopoverContent } from '@hearth/ui/components/popover';
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuGroup,
  DropdownMenuSeparator,
  DropdownMenuCheckboxItem,
} from '@hearth/ui/components/dropdown-menu';
import type {
  SimulatorSnapshot,
  SimulatorTarget,
  SimulatorPreferences,
  SimulatorDevice,
  SimulatorAction,
  ThreadId,
} from '@hearth/contracts';
import { simulatorPoint, simulatorPhysicalZoom, stepSimulatorZoom } from '@hearth/core';
import { connectDeviceVideo } from './device-video';
import './simulator-panel.css';
import { DeviceFrame } from './device-frame';
import {
  deviceFrameLayout,
  deviceFrameFitZoom,
  supportsHardwareButton,
  type HardwareButton,
} from './device-frame-layout';

const HARDWARE_BUTTON_ICONS: Record<HardwareButton, IconSvgElement> = {
  home: Home01Icon,
  lock: LockIcon,
  volumeUp: VolumeHighIcon,
  volumeDown: VolumeLowIcon,
};

function IconButton({
  label,
  icon,
  onClick,
  disabled,
  active,
}: {
  label: string;
  icon: typeof SmartPhone01Icon;
  onClick(): void;
  disabled?: boolean;
  active?: boolean;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant={active ? 'secondary' : 'ghost'}
          size="icon-sm"
          aria-label={label}
          aria-pressed={active}
          disabled={disabled}
          onClick={onClick}
        >
          <HugeiconsIcon icon={icon} aria-hidden="true" />
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

/** Device content hosted by the Workspace Sidebar; visibility owns the preview lifetime. */
export function SimulatorSidebarPanel({
  threadId,
  active,
}: {
  threadId: ThreadId;
  active: boolean;
}) {
  const { t } = useTranslation();
  const [snapshot, setSnapshot] = useState<SimulatorSnapshot>();
  const [busy, setBusy] = useState(false);
  const mounted = useRef(true);
  const preferenceQueue = useRef(Promise.resolve());
  const busyRef = useRef(false);
  const refreshFailed = useRef(false);
  const refreshSequence = useRef(0);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const refresh = useCallback(async () => {
    const sequence = ++refreshSequence.current;
    try {
      const value = await window.hearth.simulator.snapshot(threadId);
      if (mounted.current && sequence === refreshSequence.current) {
        setSnapshot(value);
        refreshFailed.current = false;
      }
    } catch (error) {
      if (mounted.current && sequence === refreshSequence.current && !refreshFailed.current) {
        refreshFailed.current = true;
        toast.error(userErrorMessage(error, 'userErrors.simulator'), {
          id: `simulator-${threadId}`,
        });
      }
    }
  }, [threadId]);
  useEffect(() => {
    void refresh();
    const unsubscribe = window.hearth.simulator.onChanged((changedThread) => {
      if (changedThread === threadId) void refresh();
    });
    return () => {
      ++refreshSequence.current;
      unsubscribe();
    };
  }, [threadId, refresh]);
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => {
      void refresh();
    }, 5000);
    return () => clearInterval(timer);
  }, [active, refresh]);
  const preferences = useCallback(
    (patch: Partial<SimulatorPreferences>) => {
      setSnapshot((value) =>
        value ? { ...value, preferences: { ...value.preferences, ...patch } } : value,
      );
      preferenceQueue.current = preferenceQueue.current
        .catch(() => undefined)
        .then(async () => {
          await window.hearth.simulator.preferences(threadId, patch);
        })
        .catch((error: unknown) => {
          if (mounted.current)
            toast.error(userErrorMessage(error, 'userErrors.simulator'), {
              id: `simulator-${threadId}`,
            });
        });
    },
    [threadId],
  );
  const run = useCallback(
    async (operation: () => Promise<SimulatorSnapshot | void>) => {
      if (busyRef.current) return;
      busyRef.current = true;
      setBusy(true);
      try {
        const value = await operation();
        if (value && mounted.current) setSnapshot(value);
      } catch (error) {
        if (mounted.current)
          toast.error(userErrorMessage(error, 'userErrors.simulator'), {
            id: `simulator-${threadId}`,
          });
      } finally {
        busyRef.current = false;
        if (mounted.current) {
          setBusy(false);
          void refresh();
        }
      }
    },
    [refresh, threadId],
  );
  return (
    <section className="simulator-panel" aria-label={t('simulator.title')}>
      <DevicePanel
        threadId={threadId}
        snapshot={snapshot}
        active={active}
        busy={busy}
        refresh={refresh}
        run={run}
        preferences={preferences}
      />
    </section>
  );
}

function DevicePanel({
  threadId,
  snapshot,
  active,
  busy,
  refresh,
  run,
  preferences,
}: {
  threadId: ThreadId;
  snapshot?: SimulatorSnapshot;
  active: boolean;
  busy: boolean;
  refresh(): Promise<void>;
  run(operation: () => Promise<SimulatorSnapshot | void>): Promise<void>;
  preferences(patch: Partial<SimulatorPreferences>): void;
}) {
  const { t } = useTranslation();
  const [shutdownRequest, setShutdownRequest] = useState<{
    target: SimulatorTarget;
    name: string;
  }>();
  const [picker, setPicker] = useState(false);
  const selected = snapshot?.preferences.selectedDeviceId;
  const attachment =
    snapshot?.attachments.find((item) => item.deviceId === selected) ?? snapshot?.attachments[0];
  const device = snapshot?.devices.find((item) => item.id === attachment?.deviceId);
  const target: SimulatorTarget | undefined = attachment
    ? { threadId, deviceId: attachment.deviceId, generation: attachment.generation }
    : undefined;
  const [displayDensity, setDisplayDensity] = useState<number | null>(null);
  useEffect(() => {
    if (!active) return;
    let disposed = false;
    const update = async () => {
      const metrics = await window.hearth.simulator.displayMetrics().catch(() => null);
      if (!disposed) setDisplayDensity(metrics?.cssPixelsPerMillimeter ?? null);
    };
    void update();
    const timer = window.setInterval(update, 2000);
    window.addEventListener('resize', update);
    return () => {
      disposed = true;
      clearInterval(timer);
      window.removeEventListener('resize', update);
    };
  }, [active]);
  const physicalAvailable = !!device?.screenMillimeters && displayDensity != null;
  const zoom = snapshot?.preferences.zoom ?? 'fit';
  const [measuredZoom, setMeasuredZoom] = useState<{ deviceId: string; value: number | null }>();
  const reportZoom = useCallback(
    (value: number | null) => {
      if (device) setMeasuredZoom({ deviceId: device.id, value });
    },
    [device?.id],
  );
  const currentZoom =
    typeof zoom === 'number'
      ? zoom
      : measuredZoom?.deviceId === device?.id
        ? measuredZoom?.value
        : null;
  const zoomReady = attachment?.state === 'attached' && currentZoom != null;

  const attach = (device: SimulatorDevice) => {
    setPicker(false);
    if (
      snapshot?.attachments.some((item) => item.deviceId === device.id && item.state === 'attached')
    )
      preferences({ selectedDeviceId: device.id });
    else
      void run(() =>
        window.hearth.simulator.attach(threadId, device.id, device.state === 'stopped'),
      );
  };
  const input = (action: SimulatorAction) => {
    if (target)
      void run(async () => {
        await window.hearth.simulator.input(target, action);
      });
  };
  return (
    <>
      <header className="simulator-toolbar">
        <Popover open={picker} onOpenChange={setPicker}>
          <PopoverTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              className="h-auto min-w-0 max-w-56 shrink justify-between gap-3 rounded-lg px-2 py-0.5 text-left"
              aria-label={t('simulator.choose')}
            >
              <span className="simulator-device-label">
                <strong>{device?.name ?? t('simulator.choose')}</strong>
                <small>
                  {device
                    ? `${device.platform === 'ios' ? 'iOS' : 'Android'} ${device.osVersion}`
                    : 'iOS · Android'}
                </small>
              </span>
              <HugeiconsIcon icon={ArrowDown01Icon} aria-hidden="true" />
            </Button>
          </PopoverTrigger>
          <PopoverContent align="start" className="w-80 max-w-[calc(100vw-2rem)] p-0">
            <Command>
              <CommandInput
                placeholder={t('simulator.search')}
                aria-label={t('simulator.search')}
              />
              <CommandList className="max-h-[min(440px,60vh)]">
                <CommandEmpty>{t('simulator.nothing')}</CommandEmpty>
                {(['attached', 'running', 'available'] as const).map((group) => {
                  const devices =
                    snapshot?.devices.filter((item) => {
                      if (item.state === 'unavailable') return false;
                      const own = snapshot.attachments.some((entry) => entry.deviceId === item.id);
                      const bucket = own
                        ? 'attached'
                        : item.state === 'running' || item.state === 'booting'
                          ? 'running'
                          : 'available';
                      return bucket === group;
                    }) ?? [];
                  if (!devices.length) return null;
                  return (
                    <CommandGroup key={group} heading={t(`simulator.${group}`)}>
                      {devices.map((item) => {
                        const occupied = snapshot?.claims.some(
                          (claim) => claim.deviceId === item.id && claim.threadId !== threadId,
                        );
                        const limit =
                          snapshot!.attachments.length >= 4 &&
                          !snapshot!.attachments.some((entry) => entry.deviceId === item.id);
                        return (
                          <CommandItem
                            key={item.id}
                            value={item.id}
                            keywords={[item.name, item.osVersion, item.platform]}
                            disabled={busy || occupied || limit || item.state === 'booting'}
                            title={
                              occupied
                                ? t('simulator.occupied')
                                : limit
                                  ? t('simulator.limit')
                                  : item.reason
                            }
                            onSelect={() => attach(item)}
                          >
                            <span className="simulator-device-label">
                              <strong>{item.name}</strong>
                              <small>
                                {item.platform === 'ios' ? 'iOS' : 'Android'} {item.osVersion}
                              </small>
                            </span>
                            {item.id === device?.id && (
                              <HugeiconsIcon
                                icon={CheckmarkCircle02Icon}
                                aria-hidden="true"
                                className="size-4 text-primary"
                              />
                            )}
                          </CommandItem>
                        );
                      })}
                    </CommandGroup>
                  );
                })}
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
        <div className="min-w-0 flex-1" aria-hidden="true" />
        <IconButton
          icon={ZoomOutIcon}
          label={t('simulator.zoomOut')}
          disabled={!zoomReady || currentZoom! <= 0.25}
          onClick={() => {
            if (currentZoom != null) preferences({ zoom: stepSimulatorZoom(currentZoom, 'out') });
          }}
        />
        <IconButton
          icon={SearchFocusIcon}
          label={t('simulator.fit')}
          active={zoom === 'fit' || (zoom === 'physical' && !physicalAvailable)}
          disabled={!device}
          onClick={() => preferences({ zoom: 'fit' })}
        />
        <IconButton
          icon={RulerIcon}
          label={t(physicalAvailable ? 'simulator.physical' : 'simulator.physicalUnavailable')}
          active={zoom === 'physical' && physicalAvailable}
          disabled={!physicalAvailable}
          onClick={() => preferences({ zoom: 'physical' })}
        />
        <IconButton
          icon={ZoomInIcon}
          label={t('simulator.zoomIn')}
          disabled={!zoomReady || currentZoom! >= 2}
          onClick={() => {
            if (currentZoom != null) preferences({ zoom: stepSimulatorZoom(currentZoom, 'in') });
          }}
        />
      </header>
      {snapshot && snapshot.attachments.length > 1 && (
        <ToggleGroup
          type="single"
          size="sm"
          segmented={false}
          className="w-full justify-start overflow-x-auto rounded-none border-b border-border px-3 py-2"
          aria-label={t('simulator.title')}
          value={attachment?.deviceId ?? ''}
          onValueChange={(deviceId) => {
            if (deviceId) preferences({ selectedDeviceId: deviceId });
          }}
        >
          {snapshot.attachments.map((item) => (
            <ToggleGroupItem key={item.id} value={item.deviceId}>
              {snapshot.devices.find((device) => device.id === item.deviceId)?.name ??
                item.deviceId}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      )}
      {device && target && attachment?.state === 'attached' ? (
        <DeviceSurface
          key={`${attachment.id}:${attachment.generation}`}
          target={target}
          device={device}
          active={active}
          zoom={zoom}
          onZoomChange={reportZoom}
          displayDensity={displayDensity}
          onStateChanged={refresh}
          frame={snapshot?.preferences.frame ?? true}
        />
      ) : (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <HugeiconsIcon icon={SmartPhone01Icon} aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{device?.name ?? t('simulator.empty')}</EmptyTitle>
            <EmptyDescription>
              {device
                ? t(device.state === 'stopped' ? 'simulator.deviceStopped' : 'simulator.paused')
                : t('simulator.emptyDescription')}
            </EmptyDescription>
          </EmptyHeader>
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => (device ? attach(device) : setPicker(true))}
          >
            {t(device ? 'simulator.reconnect' : 'simulator.choose')}
          </Button>
          {!device && target && (
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => void run(() => window.hearth.simulator.detach(target))}
            >
              {t('simulator.detach')}
            </Button>
          )}
          <div className="simulator-setup">
            {snapshot?.environments
              .filter((item) => item.issues.length)
              .map((item) => (
                <section key={item.platform}>
                  <strong className="font-medium">
                    {item.platform === 'ios' ? 'iOS' : 'Android'}
                  </strong>
                  <p>
                    {t(item.platform === 'ios' ? 'simulator.setupIos' : 'simulator.setupAndroid')}
                  </p>
                </section>
              ))}
          </div>
        </Empty>
      )}
      {device && target && (
        <footer className="simulator-controls">
          <div className="simulator-controls-inner">
            {device.capabilities.includes('back') && (
              <IconButton
                icon={ArrowLeft01Icon}
                label={t('simulator.back')}
                disabled={busy}
                onClick={() => input({ kind: 'button', button: 'back' })}
              />
            )}
            {device.capabilities.includes('home') && (
              <IconButton
                icon={Home01Icon}
                label={t('simulator.home')}
                disabled={busy}
                onClick={() => input({ kind: 'button', button: 'home' })}
              />
            )}
            <IconButton
              icon={Camera01Icon}
              label={t('simulator.screenshot')}
              disabled={busy || attachment?.state !== 'attached'}
              onClick={() =>
                void run(async () => {
                  if (await window.hearth.simulator.saveScreenshot(target))
                    toast.success(t('simulator.saved'));
                })
              }
            />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('simulator.more')}
                >
                  <HugeiconsIcon icon={MoreHorizontalIcon} aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuGroup>
                  <DropdownMenuCheckboxItem
                    checked={snapshot?.preferences.frame}
                    onCheckedChange={(frame) => preferences({ frame })}
                  >
                    <HugeiconsIcon icon={SmartPhone01Icon} />
                    {t('simulator.frame')}
                  </DropdownMenuCheckboxItem>
                  {device.capabilities.includes('recents') && (
                    <DropdownMenuItem onSelect={() => input({ kind: 'button', button: 'recents' })}>
                      <HugeiconsIcon icon={Layers01Icon} />
                      {t('simulator.recents')}
                    </DropdownMenuItem>
                  )}
                  {(['lock', 'volumeUp', 'volumeDown'] as HardwareButton[])
                    .filter((button) => supportsHardwareButton(device, button))
                    .map((button) => (
                      <DropdownMenuItem
                        key={button}
                        onSelect={() => input({ kind: 'button', button })}
                      >
                        <HugeiconsIcon icon={HARDWARE_BUTTON_ICONS[button]} />
                        {t(`simulator.${button}`)}
                      </DropdownMenuItem>
                    ))}
                  {device.longPressButtons?.map((button) => (
                    <DropdownMenuItem
                      key={`long-${button}`}
                      onSelect={() => input({ kind: 'button', button, press: 'long' })}
                    >
                      <HugeiconsIcon icon={TouchInteraction01Icon} />
                      {t('simulator.longPressButton', { button: t(`simulator.${button}`) })}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuItem
                    disabled={busy}
                    onSelect={() => void run(() => window.hearth.simulator.detach(target))}
                  >
                    <HugeiconsIcon icon={Unlink02Icon} />
                    {t('simulator.detach')}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    disabled={busy || device.state === 'stopped'}
                    variant="destructive"
                    onSelect={() => setShutdownRequest({ target, name: device.name })}
                  >
                    <HugeiconsIcon icon={PowerIcon} />
                    {t('simulator.shutdown')}
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </footer>
      )}
      <AlertDialog
        open={Boolean(shutdownRequest)}
        onOpenChange={(open) => {
          if (!open) setShutdownRequest(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('simulator.shutdown')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('simulator.shutdownConfirm', { name: shutdownRequest?.name ?? '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={() => {
                if (shutdownRequest) {
                  const { target } = shutdownRequest;
                  void run(() => window.hearth.simulator.shutdown(target));
                }
              }}
            >
              {t('simulator.shutdown')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

function DeviceSurface({
  target,
  device,
  active,
  zoom,
  frame,
  onZoomChange,
  displayDensity,
  onStateChanged,
}: {
  target: SimulatorTarget;
  device: SimulatorDevice;
  active: boolean;
  zoom: SimulatorPreferences['zoom'];
  frame: boolean;
  onZoomChange(value: number | null): void;
  displayDensity: number | null;
  onStateChanged(): Promise<void>;
}) {
  const { t } = useTranslation();
  const stage = useRef<HTMLDivElement>(null),
    canvas = useRef<HTMLCanvasElement>(null);
  const [pixelRatio, setPixelRatio] = useState(window.devicePixelRatio);
  const [bounds, setBounds] = useState({ width: 280, height: 540 });
  const [pixels, setPixels] = useState({ width: 390, height: 844 });
  const [ready, setReady] = useState(false),
    [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  const inputQueue = useRef(Promise.resolve());
  const touching = useRef(false),
    pendingMove = useRef<SimulatorAction | null>(null),
    moving = useRef(false);
  const input = useCallback(
    (action: SimulatorAction) => {
      inputQueue.current = inputQueue.current
        .catch(() => undefined)
        .then(async () => {
          const result = await window.hearth.simulator.input(target, action);
          if (result.dropped)
            toast.warning(t('simulator.textDropped', { count: result.dropped }), {
              id: `simulator-${target.threadId}`,
            });
        })
        .catch((error: unknown) => {
          toast.error(userErrorMessage(error, 'userErrors.simulator'), {
            id: `simulator-${target.threadId}`,
          });
          void onStateChanged();
        });
      return inputQueue.current;
    },
    [target.threadId, target.deviceId, target.generation, onStateChanged, t],
  );
  useEffect(() => {
    if (!stage.current) return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry)
        setBounds({
          width: Math.max(1, entry.contentRect.width),
          height: Math.max(1, entry.contentRect.height),
        });
    });
    observer.observe(stage.current);
    const updatePixelRatio = () => setPixelRatio(window.devicePixelRatio);
    window.addEventListener('resize', updatePixelRatio);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', updatePixelRatio);
    };
  }, []);
  useEffect(() => {
    setReady(false);
    setError('');
    if (!active || !canvas.current || !device.capabilities.includes('video')) return;
    return connectDeviceVideo(
      target,
      canvas.current,
      (width, height) => {
        setPixels({ width, height });
        setReady(true);
      },
      (reason) => {
        setError(t('simulator.paused'));
        toast.error(userErrorMessage(reason, 'userErrors.simulatorPreview'), {
          id: `simulator-${target.threadId}`,
        });
        void onStateChanged();
      },
    );
  }, [
    active,
    target.threadId,
    target.deviceId,
    target.generation,
    device.capabilities.includes('video'),
    attempt,
    onStateChanged,
    t,
  ]);
  const release = useCallback(() => {
    pendingMove.current = null;
    if (touching.current) {
      touching.current = false;
      void input({ kind: 'release' });
    }
  }, [input]);
  useEffect(() => {
    window.addEventListener('blur', release);
    return () => {
      window.removeEventListener('blur', release);
      release();
    };
  }, [release]);
  useEffect(() => {
    if (error || !active) release();
  }, [error, active, release]);
  function pointer(event: PointerEvent<HTMLCanvasElement>, phase: 'down' | 'move' | 'up') {
    if (
      !ready ||
      error ||
      !device.capabilities.includes('touch') ||
      (phase === 'down' && event.button !== 0)
    )
      return;
    if (phase === 'down') {
      event.currentTarget.focus();
      event.currentTarget.setPointerCapture(event.pointerId);
      touching.current = true;
    }
    if (!touching.current) return;
    event.preventDefault();
    const point = simulatorPoint(
      event.clientX,
      event.clientY,
      event.currentTarget.getBoundingClientRect(),
      pixels,
    );
    if (!point) {
      if (phase === 'up') release();
      return;
    }
    const action: SimulatorAction = { kind: 'touch', phase, ...point, ...pixels };
    if (phase === 'move') {
      pendingMove.current = action;
      if (!moving.current) {
        moving.current = true;
        void (async () => {
          while (pendingMove.current && touching.current) {
            const next = pendingMove.current;
            pendingMove.current = null;
            await input(next);
          }
          moving.current = false;
        })();
      }
    } else {
      if (phase === 'up') {
        touching.current = false;
        pendingMove.current = null;
      }
      void input(action);
    }
  }
  const layout = deviceFrameLayout(device, pixels, frame);
  const fitZoom = deviceFrameFitZoom(bounds, pixels, pixelRatio, layout);
  const physicalZoom =
    device.screenMillimeters && displayDensity
      ? simulatorPhysicalZoom(device.screenMillimeters, pixels, displayDensity, pixelRatio)
      : null;
  const resolvedZoom =
    typeof zoom === 'number'
      ? zoom
      : zoom === 'physical' && physicalZoom != null
        ? physicalZoom
        : fitZoom;
  const scale = resolvedZoom / pixelRatio;
  useEffect(() => {
    onZoomChange(ready && active && !error ? resolvedZoom : null);
  }, [ready, active, error, resolvedZoom, onZoomChange]);
  useEffect(() => () => onZoomChange(null), [onZoomChange]);
  return (
    <div className="simulator-stage" ref={stage}>
      <DeviceFrame
        layout={layout}
        screenScale={scale}
        pixels={pixels}
        device={device}
        enabled={ready && active && !error}
        visible={ready}
        input={input}
      >
        <canvas
          ref={canvas}
          tabIndex={ready && !error ? 0 : -1}
          aria-label={device.name}
          onPointerDown={(event) => pointer(event, 'down')}
          onPointerMove={(event) => pointer(event, 'move')}
          onPointerUp={(event) => pointer(event, 'up')}
          onPointerCancel={release}
          onLostPointerCapture={release}
          onBlur={release}
          onKeyDown={(event) => {
            if (
              !ready ||
              error ||
              event.metaKey ||
              event.ctrlKey ||
              event.altKey ||
              !device.capabilities.includes('text') ||
              event.nativeEvent.isComposing
            )
              return;
            const keys = [
              'Enter',
              'Backspace',
              'Escape',
              'ArrowUp',
              'ArrowDown',
              'ArrowLeft',
              'ArrowRight',
            ] as const;
            if (keys.includes(event.key as (typeof keys)[number])) {
              event.preventDefault();
              void input({ kind: 'key', key: event.key as (typeof keys)[number] });
            } else if ([...event.key].length === 1) {
              event.preventDefault();
              void input({ kind: 'text', text: event.key });
            }
          }}
        />
        {error && (
          <div
            className="absolute inset-0 flex items-center justify-center bg-background/90 p-5 text-center"
            role="status"
          >
            <div>
              {error}
              <Button variant="outline" size="sm" onClick={() => setAttempt((value) => value + 1)}>
                {t('simulator.reconnect')}
              </Button>
            </div>
          </div>
        )}
      </DeviceFrame>
      {!ready && (
        <Empty role="status">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <HugeiconsIcon icon={SmartPhone01Icon} aria-hidden="true" />
            </EmptyMedia>
            <EmptyDescription>
              {error ||
                t(
                  !active
                    ? 'simulator.paused'
                    : device.capabilities.includes('video')
                      ? 'simulator.waiting'
                      : 'simulator.noVideo',
                )}
            </EmptyDescription>
          </EmptyHeader>
          {error && (
            <Button variant="outline" size="sm" onClick={() => setAttempt((value) => value + 1)}>
              {t('simulator.reconnect')}
            </Button>
          )}
        </Empty>
      )}
    </div>
  );
}
