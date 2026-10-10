import type { IconSvgElement } from '@hugeicons/react';

/**
 * Source Control icons that Hugeicons does not provide. They follow the Hugeicons stroke
 * style (24px grid, 1.5 stroke, round caps, 2px commit nodes, soft arrowheads) so they can be
 * rendered with `HugeiconsIcon` next to the stock set.
 */
const stroke = {
  stroke: 'currentColor',
  strokeLinecap: 'round',
  strokeLinejoin: 'round',
  strokeWidth: '1.5',
} as const;
const node = { stroke: 'currentColor', strokeWidth: '1.5' } as const;

/** Rebase: the branch commit is re-attached on top of the current base tip. */
export const GitRebaseIcon: IconSvgElement = [
  ['circle', { cx: '6', cy: '19', r: '2', ...node, key: '0' }],
  ['path', { d: 'M6 17V8', ...stroke, key: '1' }],
  ['circle', { cx: '6', cy: '6', r: '2', ...node, key: '2' }],
  ['path', { d: 'M8 6H16', ...stroke, key: '3' }],
  ['circle', { cx: '18', cy: '6', r: '2', ...node, key: '4' }],
  [
    'path',
    {
      d: 'M18 19V10.5M18 10.5C17.2998 10.5 15.9915 12.4943 15.5 13M18 10.5C18.7002 10.5 20.0085 12.4943 20.5 13',
      ...stroke,
      key: '5',
    },
  ],
];

/** Fast-forward: the branch pointer jumps along existing commits without a merge commit. */
export const GitFastForwardIcon: IconSvgElement = [
  ['circle', { cx: '5', cy: '17', r: '2', ...node, key: '0' }],
  ['path', { d: 'M7 17H10', ...stroke, key: '1' }],
  ['circle', { cx: '12', cy: '17', r: '2', ...node, key: '2' }],
  ['path', { d: 'M14 17H17', ...stroke, key: '3' }],
  ['circle', { cx: '19', cy: '17', r: '2', ...node, key: '4' }],
  [
    'path',
    {
      d: 'M5 12C5 7.5 8 5 12 5C16 5 19 7.5 19 12M19 12C18.2998 12 16.9915 10.0057 16.5 9.5M19 12C19.7002 12 21.0085 10.0057 21.5 9.5',
      ...stroke,
      key: '5',
    },
  ],
];

/** Publish branch: create the branch on the remote (cloud with a plus, distinct from push). */
export const CloudPublishIcon: IconSvgElement = [
  [
    'path',
    {
      d: 'M17.4776 9.01106C17.485 9.01102 17.4925 9.01101 17.5 9.01101C19.9853 9.01101 22 11.0294 22 13.5193C22 15.8398 20.25 17.7508 18 18M17.4776 9.01106C17.4924 8.84606 17.5 8.67896 17.5 8.51009C17.5 5.46695 15.0376 3 12 3C9.12324 3 6.76233 5.21267 6.52042 8.03192M17.4776 9.01106C17.3753 10.1476 16.9286 11.1846 16.2428 12.0165M6.52042 8.03192C3.98398 8.27373 2 10.4139 2 13.0183C2 15.4417 3.71776 17.4632 6 17.9273M6.52042 8.03192C6.67826 8.01687 6.83823 8.00917 7 8.00917C8.12582 8.00917 9.16474 8.38194 10.0005 9.01101',
      ...stroke,
      key: '0',
    },
  ],
  ['path', { d: 'M12 13V21M8 17H16', ...stroke, key: '1' }],
];
