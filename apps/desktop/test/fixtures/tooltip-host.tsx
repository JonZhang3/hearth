import { createPortal, flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { useState } from 'react';
import { HoverCard, HoverCardTrigger, HoverCardContent } from '@hearth/ui/components/hover-card';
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
    host.dispatchEvent(new (host as Window & typeof globalThis).Event('focus'));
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
  return checks + (await verifyRestoredFocus());
}

function FocusHint({ kind, controlled }: { kind: 'tooltip' | 'hover-card'; controlled: boolean }) {
  const [open, setOpen] = useState(false);
  const state = controlled ? { open, onOpenChange: setOpen } : {};
  const trigger = (
    <div>
      <button onClick={() => setOpen(false)}>Select chat</button>
    </div>
  );
  return kind === 'tooltip' ? (
    <TooltipProvider>
      <Tooltip {...state} delayDuration={30}>
        <TooltipTrigger asChild>{trigger}</TooltipTrigger>
        <TooltipContent>Hint</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  ) : (
    <HoverCard {...state} openDelay={30} closeDelay={0}>
      <HoverCardTrigger asChild>{trigger}</HoverCardTrigger>
      <HoverCardContent>Preview</HoverCardContent>
    </HoverCard>
  );
}

/** Synthetic window events verify restoration policy; native application switching remains manual. */
async function verifyRestoredFocus() {
  const frame = document.createElement('iframe');
  document.body.append(frame);
  const child = frame.contentWindow!;
  const container = document.createElement('div');
  const root = createRoot(document.createElement('div'));
  const wait = () => new Promise((resolve) => setTimeout(resolve, 80));
  let checks = 0;
  try {
    for (const kind of ['tooltip', 'hover-card'] as const) {
      for (const controlled of [false, true]) {
        for (const host of [window, child, window]) {
          host.document.body.append(container);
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
                  <FocusHint key={`${kind}-${controlled}`} kind={kind} controlled={controlled} />
                </HostEnvironmentContext.Provider>,
                container,
              ),
            ),
          );
          await wait();
          const realm = host as Window & typeof globalThis;
          host.dispatchEvent(new realm.Event('focus'));
          const button = container.querySelector('button')!;
          const focus = () =>
            button.dispatchEvent(new realm.FocusEvent('focusin', { bubbles: true }));
          const blur = () =>
            button.dispatchEvent(new realm.FocusEvent('focusout', { bubbles: true }));
          const key = () =>
            button.dispatchEvent(new realm.KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
          const windowBlur = () => host.dispatchEvent(new realm.Event('blur'));
          const restore = () => {
            host.dispatchEvent(new realm.Event('focus'));
            focus();
          };
          const expectOpen = async (expected: boolean, label: string) => {
            await wait();
            const actual = !!host.document.querySelector(`[data-slot="${kind}-content"]`);
            if (actual !== expected) throw new Error(`${kind} controlled=${controlled}: ${label}`);
            checks++;
          };
          key();
          focus();
          await expectOpen(true, 'keyboard focus opens');
          // Blurring a different presentation window must not dismiss this window's hint.
          (host === window ? child : window).dispatchEvent(new realm.Event('blur'));
          await expectOpen(true, 'other window blur stays isolated');
          windowBlur();
          await expectOpen(false, 'window blur dismisses an already open hint');
          // Native Chromium sends these even while the application is inactive.
          host.document.body.dispatchEvent(
            new realm.PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }),
          );
          await expectOpen(false, 'background pointer movement must not reopen hints');
          restore();
          await expectOpen(false, 'restoring child-button focus must not reopen');
          host.document.body.dispatchEvent(
            new realm.PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }),
          );
          await expectOpen(false, 'unrelated input must not release a delayed restored-focus open');
          blur();
          key();
          focus();
          await expectOpen(true, 'fresh keyboard navigation still opens');
          if (controlled) {
            button.click();
            await expectOpen(false, 'row selection closes controlled hint');
            windowBlur();
            restore();
            await expectOpen(false, 'selected row stays closed after restoration');
          }
          blur();
          await expectOpen(false, 'element blur still dismisses');
          key();
          focus();
          windowBlur();
          restore();
          await expectOpen(false, 'blur rejects an open timer that was already pending');
          key();
          blur();
          const trigger = button.parentElement!;
          trigger.dispatchEvent(
            new realm.PointerEvent('pointerover', { bubbles: true, pointerType: 'mouse' }),
          );
          trigger.dispatchEvent(
            new realm.PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }),
          );
          await expectOpen(true, 'fresh pointer hover still opens');
          windowBlur();
          await expectOpen(false, 'pointer-open hint closes on window blur');
        }
      }
    }
  } finally {
    root.unmount();
    container.remove();
    frame.remove();
  }
  return checks;
}
Object.assign(window, { verifyTooltipHosts });
