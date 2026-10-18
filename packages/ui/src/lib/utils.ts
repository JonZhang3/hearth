import { clsx, type ClassValue } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

/**
 * Registers the material tokens from `globals.css` so caller overrides such as `shadow-none`
 * or `rounded-md` replace them instead of being treated as unrelated classes.
 */
const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      shadow: [
        'whisper',
        'raised',
        'panel',
        'overlay',
        'primary',
        'primary-hover',
        'primary-press',
        'primary-flat',
        'inset-edge',
        'inset-highlight',
        'thumb',
      ],
      radius: ['card', 'panel'],
    },
  },
});

/** Combines conditional class names while resolving Tailwind conflicts. */
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
