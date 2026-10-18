import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useState } from 'react';
import { useReducedMotion } from 'motion/react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Chat01Icon, Settings02Icon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarMenuSubButton,
  SidebarProvider,
} from '@hearth/ui/components/sidebar';
import { SidebarFxLayer } from '../src/renderer/features/shell/sidebar-fx-layer';
import { rasterizeElement } from '../src/renderer/features/shell/sidebar-dissolve';
import { ProviderIcon } from '../src/renderer/features/providers/provider-icons';
import {
  SIDEBAR_AGENT_META_ATTRIBUTE,
  SIDEBAR_AGENT_VISUAL_ATTRIBUTE,
  runSidebarAgentEffect,
  useSidebarFx,
} from '../src/renderer/features/shell/sidebar-fx';
import { SidebarVirtualList } from '../src/renderer/features/shell/sidebar-virtual-list';
import { cn } from '@hearth/ui/lib/utils';
import { useMemo } from 'react';

declare global {
  interface Window {
    fx(
      kind: 'archive' | 'remove',
      key: string,
      options?: { fail?: boolean; latency?: number },
    ): Promise<string>;
    fxTheme(theme: 'light' | 'dark'): void;
    /** Paints the provider-icon strip through the dissolve rasterizer next to the live strip. */
    fxRaster(): Promise<void>;
    /** Samples a row's viewport top every frame while `action` runs. */
    fxTrackHeight(
      selector: string,
      action: () => Promise<unknown>,
      milliseconds: number,
    ): Promise<number[]>;
    fxTrack(key: string, action: () => Promise<unknown>, milliseconds: number): Promise<number[]>;
  }
}

const initial = [
  'Refactor sidebar virtual list',
  'Fix Monaco font-size update',
  'Investigate PTY shutdown race',
  'Add archive bin animation',
  'Review provider updates notice',
  'Explore Pierre Diff retention',
]
  .map((title, index) => ({ key: `chat:${index}`, title, time: `${index + 2}m` }))
  .concat({ key: 'solo:0', title: 'New Chat', time: '1m' });

let setRowsExternal: (update: (rows: typeof initial) => typeof initial) => void = () => {};

function Fixture() {
  const [rows, setRows] = useState(initial);
  setRowsExternal = setRows;
  const leaving = useSidebarFx((state) => state.leaving);
  const layoutAnimating = useSidebarFx((state) => state.layoutAnimating);
  // Mirrors VirtualAgentRows in workspace-sidebar.tsx.
  const reducedMotion = useReducedMotion();
  const reservedSlots = useSidebarFx((state) => state.slots);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const renderRow = (row: (typeof initial)[number]) => (
    <ul>
      <li className="group/agent relative mr-1.5 ml-4">
        <div
          {...{ [SIDEBAR_AGENT_VISUAL_ATTRIBUTE]: row.key }}
          className={cn('relative', leaving.has(row.key) && 'invisible')}
        >
          <SidebarMenuSubButton
            asChild
            isActive={row.key === 'chat:1'}
            className="w-full pl-3 pr-1.5 text-muted-foreground data-active:bg-sidebar-accent data-active:text-sidebar-accent-foreground"
          >
            <button type="button">
              <HugeiconsIcon icon={Chat01Icon} className="size-4" />
              <span className="min-w-0 flex-1 truncate text-left font-normal">{row.title}</span>
              <span
                {...{ [SIDEBAR_AGENT_META_ATTRIBUTE]: '' }}
                className="flex min-w-12 shrink-0 items-center justify-end"
              >
                <span className="text-[calc(var(--ui-font-size)-2px)] tabular-nums text-muted-foreground">
                  {row.time}
                </span>
              </span>
            </button>
          </SidebarMenuSubButton>
        </div>
      </li>
    </ul>
  );
  const scroll = useMemo(() => ({ current: scrollElement }), [scrollElement]);
  return (
    <SidebarProvider>
      <Sidebar className="workspace-sidebar-container select-none" collapsible="offcanvas">
        <SidebarContent ref={setScrollElement} className="pt-10">
          <div className="px-3 pb-1 text-muted-foreground">hearth · main</div>
          <SidebarVirtualList
            rows={rows.filter((row) => !row.key.startsWith('solo:'))}
            scrollRef={scroll}
            getKey={(row) => row.key}
            estimateSize={() => 28}
            gap={2}
            animateLayout={layoutAnimating && !reducedMotion}
            reservedSlots={reservedSlots}
            renderRow={renderRow}
          />
          {/* A Workspace whose only Chat is removed, matching the empty-state transition. */}
          <div id="solo-workspace" className="mx-2 mt-3 rounded-lg border border-dashed px-1 py-1">
            <div className="px-2 pb-1 text-muted-foreground">solo · master</div>
            <SidebarVirtualList
              rows={rows.filter((row) => row.key.startsWith('solo:'))}
              scrollRef={scroll}
              getKey={(row) => row.key}
              estimateSize={() => 28}
              gap={2}
              animateLayout={layoutAnimating && !reducedMotion}
              reservedSlots={reservedSlots}
              renderRow={renderRow}
              empty={
                <div className="flex min-h-8 items-center justify-center text-muted-foreground">
                  No agents
                </div>
              }
            />
          </div>
        </SidebarContent>
        <SidebarFooter>
          <Button className="w-full justify-start font-normal" variant="ghost">
            <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" />
            <span>Settings</span>
          </Button>
        </SidebarFooter>
        <SidebarFxLayer />
      </Sidebar>
      <main className="flex-1 bg-background p-6">
        <div id="provider-strip" className="flex w-40 items-center gap-2 p-1 text-muted-foreground">
          <ProviderIcon kind="claude" displayName="Claude" showTitle={false} className="size-6" />
          <ProviderIcon
            kind="opencode"
            displayName="OpenCode"
            showTitle={false}
            className="size-6"
          />
          <ProviderIcon kind="codex" displayName="Codex" showTitle={false} className="size-6" />
          <HugeiconsIcon icon={Chat01Icon} className="size-6" />
        </div>
        <div id="provider-raster" className="mt-2" />
      </main>
    </SidebarProvider>
  );
}

window.fx = async (kind, key, options = {}) => {
  try {
    await runSidebarAgentEffect(kind, { key, title: key }, async () => {
      await new Promise((resolve) => setTimeout(resolve, options.latency ?? 120));
      if (options.fail) throw new Error('fixture failure');
      setRowsExternal((rows) => rows.filter((row) => row.key !== key));
    });
    return 'ok';
  } catch {
    return 'failed';
  }
};
window.fxRaster = async () => {
  const target = document.getElementById('provider-raster')!;
  const canvas = await rasterizeElement(
    document.getElementById('provider-strip')!,
    window.devicePixelRatio,
  );
  canvas.style.width = `${canvas.width / window.devicePixelRatio}px`;
  target.replaceChildren(canvas);
};
window.fxTrack = (key, action, milliseconds) =>
  new Promise((resolve) => {
    const tops: number[] = [];
    const started = performance.now();
    const sample = () => {
      const row = document.querySelector(`[${SIDEBAR_AGENT_VISUAL_ATTRIBUTE}="${key}"]`);
      if (row) tops.push(Math.round(row.getBoundingClientRect().top * 10) / 10);
      if (performance.now() - started < milliseconds) requestAnimationFrame(sample);
      else resolve([...new Set(tops)]);
    };
    requestAnimationFrame(sample);
    void action();
  });
window.fxTrackHeight = (selector, action, milliseconds) =>
  new Promise((resolve) => {
    const heights: number[] = [];
    const started = performance.now();
    const sample = () => {
      const element = document.querySelector(selector);
      if (element) heights.push(Math.round(element.getBoundingClientRect().height));
      if (performance.now() - started < milliseconds) requestAnimationFrame(sample);
      else resolve(heights);
    };
    requestAnimationFrame(sample);
    void action();
  });
window.fxTheme = (theme) => document.documentElement.classList.toggle('dark', theme === 'dark');
createRoot(document.body.appendChild(document.createElement('div'))).render(<Fixture />);
