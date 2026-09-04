import type { HearthDesktopApi } from '../preload';
import type { DetailedHTMLProps, HTMLAttributes } from 'react';

declare global {
  interface Window {
    readonly hearth: HearthDesktopApi;
  }

  namespace React.JSX {
    interface IntrinsicElements {
      webview: DetailedHTMLProps<HTMLAttributes<Electron.WebviewTag>, Electron.WebviewTag> & {
        src?: string;
        partition?: string;
        allowpopups?: string;
      };
    }
  }
}

export {};
