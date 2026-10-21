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

// Window glyphs share the Picture-in-Picture family geometry: an open main frame, a small window,
// and a soft arrowhead, so detach/return reads as a pair next to the floating-preview icons.
const mainFrame = {
  d: 'M10 7H7C4.23858 7 2 9.23858 2 12V17C2 19.7614 4.23858 22 7 22H12C14.7614 22 17 19.7614 17 17V14',
  ...stroke,
} as const;
const smallWindow = {
  d: 'M20.5 2H15.5C14.6716 2 14 2.67157 14 3.5V6.5C14 7.32843 14.6716 8 15.5 8H20.5C21.3284 8 22 7.32843 22 6.5V3.5C22 2.67157 21.3284 2 20.5 2Z',
  ...stroke,
} as const;

/** Moves a tab out of the main window into its own window. */
export const WindowDetachIcon: IconSvgElement = [
  ['path', { ...mainFrame, key: '0' }],
  ['path', { ...smallWindow, key: '1' }],
  ['path', { d: 'M6 18L12.3 11.7', ...stroke, key: '2' }],
  [
    'path',
    {
      d: 'M12.519 16.18C12.628 14.925 13.138 12.138 12.5 11.5C11.862 10.862 9.07 11.365 7.815 11.477',
      ...stroke,
      key: '3',
    },
  ],
];

/** Returns a separate window's content to the main window. */
export const WindowAttachIcon: IconSvgElement = [
  ['path', { ...mainFrame, key: '0' }],
  ['path', { ...smallWindow, key: '1' }],
  ['path', { d: 'M13 11L6.7 17.3', ...stroke, key: '2' }],
  [
    'path',
    {
      d: 'M6.481 12.82C6.372 14.075 5.862 16.862 6.5 17.5C7.138 18.138 9.93 17.635 11.185 17.523',
      ...stroke,
      key: '3',
    },
  ],
];
