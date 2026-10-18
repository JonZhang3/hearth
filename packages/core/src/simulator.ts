import type { SimulatorAttachment, SimulatorDevice } from '@hearth/contracts';

/** Never silently takes a device from another Thread. */
export function simulatorAttachConflict(
  attachments: readonly SimulatorAttachment[],
  threadId: string,
  deviceId: string,
): 'device_in_use' | 'attachment_limit' | null {
  if (attachments.some((item) => item.deviceId === deviceId && item.threadId !== threadId))
    return 'device_in_use';
  if (attachments.some((item) => item.deviceId === deviceId && item.threadId === threadId))
    return null;
  return attachments.filter((item) => item.threadId === threadId).length >= 4
    ? 'attachment_limit'
    : null;
}

/** Returns no implicit target when choosing would require booting or stealing a device. */
export function selectSimulatorDevice(
  devices: readonly SimulatorDevice[],
  attachments: readonly SimulatorAttachment[],
  threadId: string,
  platform: SimulatorDevice['platform'],
  selectedId?: string | null,
): SimulatorDevice | undefined {
  const compatible = devices.filter(
    (device) => device.platform === platform && device.state !== 'unavailable',
  );
  const owned = attachments.filter((item) => item.threadId === threadId);
  const selected = compatible.find(
    (device) => device.id === selectedId && owned.some((item) => item.deviceId === device.id),
  );
  if (selected) return selected;
  const free = compatible.filter(
    (device) =>
      device.state === 'running' && !attachments.some((item) => item.deviceId === device.id),
  );
  return free.length === 1 ? free[0] : undefined;
}

/** Maps a point inside the actual content rectangle, excluding letterboxing and bezels. */
export function simulatorPoint(
  x: number,
  y: number,
  rect: { left: number; top: number; width: number; height: number },
  pixels: { width: number; height: number },
): { x: number; y: number } | null {
  if (
    ![x, y, rect.left, rect.top, rect.width, rect.height, pixels.width, pixels.height].every(
      Number.isFinite,
    ) ||
    rect.width <= 0 ||
    rect.height <= 0 ||
    pixels.width <= 0 ||
    pixels.height <= 0
  )
    return null;
  const dx = x - rect.left,
    dy = y - rect.top;
  if (dx < 0 || dy < 0 || dx >= rect.width || dy >= rect.height) return null;
  return {
    x: Math.min(pixels.width - 1, Math.floor((dx * pixels.width) / rect.width)),
    y: Math.min(pixels.height - 1, Math.floor((dy * pixels.height) / rect.height)),
  };
}

/** Zoom 1 maps each preview pixel to one host physical pixel; Fit uses the content box. */
export function simulatorFitZoom(
  viewport: { width: number; height: number },
  pixels: { width: number; height: number },
  devicePixelRatio: number,
  border: number,
): number {
  return (
    Math.max(
      0.001,
      Math.min(
        Math.max(1, viewport.width - border) / pixels.width,
        Math.max(1, viewport.height - border) / pixels.height,
      ),
    ) * devicePixelRatio
  );
}

/** Relative steps preserve direction even when Fit falls outside the manual zoom range. */
export function stepSimulatorZoom(current: number, direction: 'in' | 'out'): number {
  const next = Math.max(0.25, Math.min(2, direction === 'in' ? current * 1.25 : current / 1.25));
  return direction === 'in' ? Math.max(current, next) : Math.min(current, next);
}

/** Physical sizing uses screen millimeters, independent of preview downsampling and orientation. */
export function simulatorPhysicalZoom(
  millimeters: { width: number; height: number },
  pixels: { width: number; height: number },
  cssPixelsPerMillimeter: number,
  devicePixelRatio: number,
): number {
  return (
    ((Math.min(millimeters.width, millimeters.height) * cssPixelsPerMillimeter) /
      Math.min(pixels.width, pixels.height)) *
    devicePixelRatio
  );
}
