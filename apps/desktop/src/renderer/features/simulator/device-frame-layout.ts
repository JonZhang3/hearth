import type { SimulatorDevice } from '@hearth/contracts';
import { simulatorFitZoom } from '@hearth/core';

export type HardwareButton = 'home' | 'lock' | 'volumeUp' | 'volumeDown';
export interface FrameButton {
  button?: HardwareButton;
  edge: 'left' | 'right' | 'top' | 'bottom';
  offset: number;
  length: number;
}

/** Authored frame families use stable hardware IDs, never user-editable device names. */
export function deviceFrameLayout(
  device: SimulatorDevice,
  pixels: { width: number; height: number },
  enabled: boolean,
) {
  const id = device.hardwareProfileId ?? '';
  const tablet = device.deviceFamily === 'tablet';
  const legacyPhone = /iPhone-(?:SE|[4-8](?:-|$))/.test(id);
  const home =
    legacyPhone || /iPad-(?:Air$|Air-2$|mini-[1-5](?:-|$)|[5-9]th|.*\([5-9]th)/i.test(id);
  const known = /iPhone-|iPad-|pixel[_ -]?\d|pixel_tablet/i.test(id);
  const portraitWidth = 400;
  const portraitHeight =
    (400 * Math.max(pixels.width, pixels.height)) / Math.min(pixels.width, pixels.height);
  const inset = !enabled ? 0 : tablet ? 22 : legacyPhone ? 16 : 12;
  const chin = enabled && home ? 70 : inset;
  const top = enabled && home ? 62 : inset;
  const width = portraitWidth + inset * 2;
  const height = portraitHeight + top + chin;
  const buttons: FrameButton[] = !enabled
    ? []
    : device.platform === 'ios'
      ? [
          ...(!tablet ? [{ edge: 'left' as const, offset: height * 0.18, length: 28 }] : []),
          {
            button: 'volumeUp',
            edge: tablet ? 'right' : 'left',
            offset: height * (tablet ? 0.12 : 0.25),
            length: tablet ? 35 : 52,
          },
          {
            button: 'volumeDown',
            edge: tablet ? 'right' : 'left',
            offset: height * (tablet ? 0.19 : 0.34),
            length: tablet ? 35 : 52,
          },
          {
            button: 'lock',
            edge: tablet ? 'top' : 'right',
            offset: tablet ? width * 0.8 : height * 0.29,
            length: tablet ? 42 : 84,
          },
          ...(home
            ? [
                {
                  button: 'home' as const,
                  edge: 'bottom' as const,
                  offset: width / 2 - 22,
                  length: 44,
                },
              ]
            : []),
        ]
      : [
          { button: 'lock', edge: 'right', offset: height * 0.23, length: 48 },
          { button: 'volumeUp', edge: 'right', offset: height * 0.34, length: 45 },
          { button: 'volumeDown', edge: 'right', offset: height * 0.34 + 46, length: 45 },
        ];
  const landscape = pixels.width > pixels.height;
  const screenRadius =
    !enabled || home
      ? 0
      : device.screenCornerRadiusRatio != null
        ? device.screenCornerRadiusRatio * portraitWidth
        : tablet
          ? 12
          : 50;
  return {
    width,
    height,
    screen: { x: inset, y: top, width: portraitWidth, height: portraitHeight },
    radius: !enabled ? 0 : home ? 46 : screenRadius + inset,
    screenRadius,
    buttons,
    landscape,
    known,
    enabled,
    // Side keys protrude outside the body and must remain inside Fit's measured bounds.
    extent: enabled ? 7 : 0,
  };
}

export function supportsHardwareButton(device: SimulatorDevice, button: HardwareButton) {
  return device.capabilities.includes(
    button.startsWith('volume') ? 'volume' : (button as 'home' | 'lock'),
  );
}

/** Fit includes protruding hardware keys; numeric zoom still describes screen pixels only. */
export function deviceFrameFitZoom(
  bounds: { width: number; height: number },
  pixels: { width: number; height: number },
  pixelRatio: number,
  layout: ReturnType<typeof deviceFrameLayout>,
) {
  const width = (layout.landscape ? layout.height : layout.width) + 2 * layout.extent;
  const height = (layout.landscape ? layout.width : layout.height) + 2 * layout.extent;
  return (
    (simulatorFitZoom(bounds, { width, height }, pixelRatio, 0) * layout.screen.width) /
    Math.min(pixels.width, pixels.height)
  );
}
