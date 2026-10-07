import { useMemo } from 'react';

import { useAppStore } from '../store/app-store';
import { DEFAULT_UI_FONT_FAMILY, fontFamilyStack } from './typography-state';

/** Caches widths only for one font so changing typography cannot reuse stale measurements. */
export function createTextMeasurer(
  font: string,
  context: Pick<CanvasRenderingContext2D, 'font' | 'measureText'> | null,
): (text: string) => number {
  const widths = new Map<string, number>();
  return (text) => {
    const cached = widths.get(text);
    if (cached !== undefined) return cached;
    if (context) context.font = font;
    const width = context?.measureText(text).width ?? text.length * (parseFloat(font) || 14) * 0.6;
    widths.set(text, width);
    return width;
  };
}

/** Rebuilds virtual-row geometry when the interface font or size changes. */
export function useUiTextMeasurement(): (text: string) => number {
  const size = useAppStore((state) => state.uiFontSize);
  const families = useAppStore((state) => state.uiFontFamilies);
  const font = `${size}px ${fontFamilyStack(families, DEFAULT_UI_FONT_FAMILY)}`;
  return useMemo(
    () => createTextMeasurer(font, document.createElement('canvas').getContext('2d')),
    [font],
  );
}
