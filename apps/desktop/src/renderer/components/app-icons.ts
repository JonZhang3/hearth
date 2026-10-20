import type { IconSvgElement } from '@hugeicons/react';

/**
 * Hugeicons-style glyphs (24px grid, 1.5 stroke, round caps) for actions the stock set does not
 * express clearly. Render them with `HugeiconsIcon` next to the stock icons.
 */
const stroke = {
  stroke: 'currentColor',
  strokeLinecap: 'round',
  strokeLinejoin: 'round',
  strokeWidth: '1.5',
} as const;
const frame = { x: '2.5', y: '4', width: '19', height: '16', rx: '3.5', ...stroke } as const;
const pane = { rx: '1.25', fill: 'currentColor' } as const;

/** Rotates a device viewport between portrait and landscape. */
export const DeviceRotateIcon: IconSvgElement = [
  [
    'path',
    {
      d: 'M6.5 8H9.5C10.8807 8 12 9.11929 12 10.5V18.5C12 19.8807 10.8807 21 9.5 21H6.5C5.11929 21 4 19.8807 4 18.5V10.5C4 9.11929 5.11929 8 6.5 8Z',
      ...stroke,
      key: '0',
    },
  ],
  ['path', { d: 'M7.5 18H8.5', ...stroke, key: '1' }],
  [
    'path',
    {
      d: 'M14.5 3.5C17.8137 3.5 20.5 6.18629 20.5 9.5V11M20.5 11C19.7998 11 18.4915 9.00571 18 8.5M20.5 11C21.2002 11 22.5085 9.00571 23 8.5',
      ...stroke,
      key: '2',
    },
  ],
];

/** Splits the editor area and places the tab in the highlighted pane. */
export const SplitPaneLeftIcon: IconSvgElement = [
  ['rect', { ...frame, key: '0' }],
  ['path', { d: 'M12 4V20', ...stroke, key: '1' }],
  ['rect', { x: '5', y: '6.5', width: '4.5', height: '11', ...pane, key: '2' }],
];

export const SplitPaneRightIcon: IconSvgElement = [
  ['rect', { ...frame, key: '0' }],
  ['path', { d: 'M12 4V20', ...stroke, key: '1' }],
  ['rect', { x: '14.5', y: '6.5', width: '4.5', height: '11', ...pane, key: '2' }],
];

export const SplitPaneTopIcon: IconSvgElement = [
  ['rect', { ...frame, key: '0' }],
  ['path', { d: 'M2.5 12H21.5', ...stroke, key: '1' }],
  ['rect', { x: '5', y: '6.5', width: '14', height: '3', ...pane, key: '2' }],
];

export const SplitPaneBottomIcon: IconSvgElement = [
  ['rect', { ...frame, key: '0' }],
  ['path', { d: 'M2.5 12H21.5', ...stroke, key: '1' }],
  ['rect', { x: '5', y: '14.5', width: '14', height: '3', ...pane, key: '2' }],
];
