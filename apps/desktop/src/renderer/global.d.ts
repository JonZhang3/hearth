import type { HearthDesktopApi } from '../preload';

declare global {
  interface Window {
    readonly hearth: HearthDesktopApi;
  }
}

export {};
