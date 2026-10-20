import { createPortal, flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { HostEnvironmentContext } from '@hearth/ui/lib/host-environment';
import {
  Tooltip,
  TooltipProvider,
  TooltipTrigger,
  TooltipContent,
} from '@hearth/ui/components/tooltip';

/** Exercises real cross-document pointer events without showing a native window. */
export async function verifyTooltipHosts() {
  const frame = document.createElement('iframe');
  document.body.append(frame);
  const child = frame.contentWindow!;
  const container = document.createElement('div');
  const root = createRoot(document.createElement('div'));
  const wait = () => new Promise((resolve) => setTimeout(resolve, 50));
  const assert = (ok: unknown, message: string) => {
    if (!ok) throw new Error(message);
  };
  let checks = 0;
  for (const host of [window, child, window]) {
    host.document.body.append(container);
    // Keep the same React tree but move its Portal container between documents.
    flushSync(() =>
      root.render(
        createPortal(
          <HostEnvironmentContext.Provider
            value={{
              window: host,
              document: host.document,
              overlayContainer: host.document.body,
              onMove: () => () => {},
            }}
          >
            <TooltipProvider>
              <Tooltip>
                <TooltipTrigger asChild>
                  <button>Hover</button>
                </TooltipTrigger>
                <TooltipContent>Hint</TooltipContent>
              </Tooltip>
            </TooltipProvider>
          </HostEnvironmentContext.Provider>,
          container,
        ),
      ),
    );
    await wait();
    const trigger = container.querySelector('button')!;
    const pointer = (node: Element | Document, type: string, x: number, y: number) =>
      node.dispatchEvent(
        new (host as Window & typeof globalThis).PointerEvent(type, {
          bubbles: true,
          pointerType: 'mouse',
          clientX: x,
          clientY: y,
        }),
      );
    pointer(trigger, 'pointermove', 10, 10);
    await wait();
    assert(
      host.document.querySelector('[data-slot="tooltip-content"]'),
      'Tooltip must open in its host',
    );
    checks++;
    pointer(trigger, 'pointerleave', 20, 20);
    await wait();
    pointer(host.document.body, 'pointermove', 1000, 1000);
    await wait();
    assert(
      !host.document.querySelector('[data-slot="tooltip-content"]'),
      'Leaving hover must close without clicking',
    );
    checks++;
    pointer(trigger, 'pointerdown', 10, 10);
    pointer(host.document, 'pointerup', 10, 10);
    trigger.dispatchEvent(
      new (host as Window & typeof globalThis).FocusEvent('focusin', { bubbles: true }),
    );
    await wait();
    assert(
      host.document.querySelector('[data-slot="tooltip-content"]'),
      'Pointer release must not suppress later keyboard focus',
    );
    checks++;
    host.document.body.dispatchEvent(new (host as Window & typeof globalThis).Event('scroll'));
    await wait();
    assert(
      !host.document.querySelector('[data-slot="tooltip-content"]'),
      'Host scrolling must dismiss the Tooltip',
    );
    checks++;
    trigger.blur();
  }
  root.unmount();
  container.remove();
  frame.remove();
  return checks;
}
Object.assign(window, { verifyTooltipHosts });
